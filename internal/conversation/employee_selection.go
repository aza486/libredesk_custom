package conversation

import (
	"encoding/json"
	"slices"

	"github.com/abhinavxd/libredesk/internal/authz"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

func (c *Manager) InternalAssignmentEmployees() ([]umodels.UserCompact, error) {
	return c.conversationEmployees(c.db, models.Conversation{CustomAttributes: json.RawMessage(`{"private":true}`)}, "assignment")
}

// ConversationEmployees returns the complete eligible scope, never a search page.
// Assignment retains its routing restrictions. Mentions may grant targeted access
// when the authenticated note author is permitted to share the ticket.
func (c *Manager) ConversationEmployees(uuid, purpose string, actorIDs ...int) ([]umodels.UserCompact, error) {
	conv, err := c.GetConversation(0, uuid, "")
	if err != nil {
		return nil, err
	}
	employees, err := c.conversationEmployees(c.db, conv, purpose)
	if err != nil || purpose != "mention" {
		return employees, err
	}
	if len(actorIDs) != 1 {
		return nil, envelope.NewError(envelope.PermissionError, "Mention author required", nil)
	}
	actor, err := c.userStore.GetAgent(actorIDs[0], "")
	if err != nil {
		return nil, err
	}
	if err := authorizeMentionAuthor(actor, conv); err != nil {
		return nil, err
	}
	if canGrantMentionAccess(actor, conv) {
		return employees, nil
	}
	result := []umodels.UserCompact{}
	for _, employee := range employees {
		recipient, err := c.userStore.GetAgent(employee.ID, "")
		if err != nil {
			return nil, err
		}
		if authz.CanReadConversation(recipient, conv) {
			result = append(result, employee)
		}
	}
	return result, nil
}

func (c *Manager) conversationEmployees(q sqlx.Queryer, conv models.Conversation, purpose string) ([]umodels.UserCompact, error) {
	if purpose != "assignment" && purpose != "mention" {
		return nil, envelope.NewError(envelope.InputError, "Invalid employee selection purpose", nil)
	}
	candidates := []umodels.UserCompact{}
	// The System identity is intentionally excluded just like the employee menu.
	if err := sqlx.Select(q, &candidates, `SELECT id,type,first_name,last_name,avatar_url,enabled FROM users WHERE type='agent' AND enabled AND deleted_at IS NULL AND email <> 'System' ORDER BY first_name,last_name,id`); err != nil {
		return nil, err
	}
	result := make([]umodels.UserCompact, 0, len(candidates))
	for _, candidate := range candidates {
		agent, err := c.userStore.GetAgent(candidate.ID, "")
		if err != nil {
			return nil, err
		}
		if !agent.Enabled || agent.Type != umodels.UserTypeAgent || !slices.Contains(agent.Permissions, "conversations:read") {
			continue
		}
		target := conv
		if purpose == "assignment" {
			// Bulk assignment must keep the existing customer team/routing context.
			if conv.CustomerTicket && !conv.CustomerRedistributed {
				var allowed bool
				if conv.AssignedTeamID.Valid {
					if err := sqlx.Get(q, &allowed, `SELECT EXISTS(SELECT 1 FROM team_members WHERE team_id=$1 AND user_id=$2)`, conv.AssignedTeamID.Int, candidate.ID); err != nil {
						return nil, err
					}
				} else {
					if err := sqlx.Get(q, &allowed, `SELECT `+supportOnlyUserSQL+` FROM users route_user WHERE route_user.id=$1`, candidate.ID); err != nil {
						return nil, err
					}
				}
				if !allowed {
					continue
				}
			}
			target.AssignedUserIDs = append(append([]int64{}, conv.AssignedUserIDs...), int64(candidate.ID))
			attrs := map[string]any{}
			if err := json.Unmarshal(conv.CustomAttributes, &attrs); err != nil {
				return nil, err
			}
			visible, _ := attrs["visible_users"].([]any)
			attrs["visible_users"] = append(visible, candidate.ID)
			target.CustomAttributes, _ = json.Marshal(attrs)
		}
		if purpose == "mention" || authz.CanReadConversation(agent, target) {
			result = append(result, candidate)
		}
	}
	return result, nil
}

func (c *Manager) validateBulkAssignees(tx *sqlx.Tx, conv models.Conversation, ids []int, previous []int) error {
	eligible, err := c.conversationEmployees(tx, conv, "assignment")
	if err != nil {
		return err
	}
	allowed := map[int]bool{}
	for _, u := range eligible {
		allowed[u.ID] = true
	}
	for _, id := range ids {
		// Pre-existing assignments (including legacy AI identities) are retained.
		if !allowed[id] && !slices.Contains(previous, id) {
			return envelope.NewError(envelope.InputError, "Employee is no longer eligible for bulk assignment. Reload the ticket.", nil)
		}
	}
	return nil
}

const assignmentVisibilityKey = "_assignment_visible_users"

// Mention additions are collaborators, not a change of customer responsibility.
const mentionAssigneeKey = "_mention_assignee_users"

func attributeUserIDs(value any) []int {
	ids := []int{}
	switch values := value.(type) {
	case []int:
		return append(ids, values...)
	case []any:
		for _, v := range values {
			switch id := v.(type) {
			case float64:
				ids = append(ids, int(id))
			case int:
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// Record only visibility introduced by bulk selection or a saved mention. Legacy/explicit shares
// remain durable. This is per-user provenance, never an "all" access mode.
func syncAssignmentVisibility(attrs map[string]any, ids []int, bulk bool, additions ...[]int) {
	mentionIDs := slices.DeleteFunc(attributeUserIDs(attrs[mentionAssigneeKey]), func(id int) bool { return !slices.Contains(ids, id) })
	if len(mentionIDs) > 0 {
		attrs[mentionAssigneeKey] = mentionIDs
	} else {
		delete(attrs, mentionAssigneeKey)
	}
	visible := attributeUserIDs(attrs["visible_users"])
	derived := attributeUserIDs(attrs[assignmentVisibilityKey])
	for _, id := range derived {
		if !slices.Contains(ids, id) {
			visible = slices.DeleteFunc(visible, func(v int) bool { return v == id })
		}
	}
	derived = slices.DeleteFunc(derived, func(v int) bool { return !slices.Contains(ids, v) })
	add := ids
	if len(additions) > 0 {
		add = additions[0]
	}
	for _, id := range add {
		if !slices.Contains(visible, id) {
			visible = append(visible, id)
			if bulk {
				derived = append(derived, id)
			}
		}
	}
	if _, exists := attrs["visible_users"]; exists || len(visible) > 0 {
		attrs["visible_users"] = visible
	}
	if len(derived) > 0 {
		attrs[assignmentVisibilityKey] = derived
	} else {
		delete(attrs, assignmentVisibilityKey)
	}
}

// Explicit sharing and team grants supersede assignment-only provenance.
func retainExplicitVisibility(attrs map[string]any, ids []int) {
	derived := attributeUserIDs(attrs[assignmentVisibilityKey])
	derived = slices.DeleteFunc(derived, func(id int) bool { return slices.Contains(ids, id) })
	if len(derived) > 0 {
		attrs[assignmentVisibilityKey] = derived
	} else {
		delete(attrs, assignmentVisibilityKey)
	}
}

func validateActiveAssignees(tx *sqlx.Tx, ids []int) error {
	var valid []int
	if err := tx.Select(&valid, `SELECT id FROM users WHERE id=ANY($1::bigint[]) AND type IN ('agent','ai_assistant') AND enabled AND deleted_at IS NULL ORDER BY id FOR SHARE`, pq.Array(ids)); err != nil {
		return err
	}
	if len(valid) != len(ids) {
		return envelope.NewError(envelope.InputError, "Assignees must be active employees", nil)
	}
	return nil
}
