package conversation

import (
	"encoding/json"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

func initializePersonalVisibility(attrs map[string]any, ownerIDs []int) {
	primaryOwnerID := ownerIDs[0]
	attrs["access_mode"] = "personal"
	attrs["owner_user_id"] = primaryOwnerID
	delete(attrs, "creator_id")
	attrs["customer_visibility"] = false
	attrs["visibility_managers"] = append([]int(nil), ownerIDs...)
	attrs["visible_users"] = append([]int(nil), ownerIDs...)
}

func isPersonalConversation(raw json.RawMessage) bool {
	var attrs struct {
		AccessMode string `json:"access_mode"`
	}
	_ = json.Unmarshal(raw, &attrs)
	return attrs.AccessMode == "personal"
}

// Shared by initial personal assignment and the existing multi-assignment service.
// The caller owns the transaction and visibility updates.
func replaceUserAssignees(tx *sqlx.Tx, conversationID int, ids []int, actorID int) error {
	// ANY(NULL) is unknown and would retain every previous assignee.
	if ids == nil {
		ids = []int{}
	}
	if _, err := tx.Exec(`DELETE FROM conversation_assignees WHERE conversation_id=$1 AND NOT (user_id=ANY($2::bigint[]))`, conversationID, pq.Array(ids)); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO conversation_assignees (conversation_id, user_id, assigned_by_user_id)
 SELECT $1, unnest($2::bigint[]), $3 ON CONFLICT (conversation_id, user_id) DO NOTHING`, conversationID, pq.Array(ids), actorID); err != nil {
		return err
	}
	var primary any
	if len(ids) > 0 {
		primary = ids[0]
	}
	_, err := tx.Exec(`UPDATE conversations SET assigned_user_id=$2 WHERE id=$1`, conversationID, primary)
	return err
}

func (m *Manager) canThreadIntoInbox(conversationID, inboxID int) (bool, error) {
	var allowed bool
	err := m.db.Get(&allowed, `SELECT c.inbox_id=$2 OR (COALESCE(c.custom_attributes->>'access_mode','public') <> 'personal' AND i.access_mode <> 'personal') FROM conversations c CROSS JOIN inboxes i WHERE c.id=$1 AND i.id=$2`, conversationID, inboxID)
	return allowed, err
}

// GetPersonalConversationsList restricts the mailbox route to its current owner,
// including administrators. The list query repeats this check to avoid a TOCTOU leak.
func (c *Manager) GetPersonalConversationsList(viewerID, inboxID int, highPriority bool, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	var owned bool
	if err := c.db.Get(&owned, `SELECT EXISTS(SELECT 1 FROM inboxes i JOIN personal_inbox_owners pio ON pio.inbox_id=i.id WHERE i.id=$1 AND i.access_mode='personal' AND pio.user_id=$2 AND i.deleted_at IS NULL)`, inboxID, viewerID); err != nil {
		return nil, err
	}
	if !owned {
		return nil, envelope.NewError(envelope.NotFoundError, c.i18n.T("globals.messages.notFound"), nil)
	}
	listType := models.PersonalConversations
	if highPriority {
		listType = models.PersonalHighPriorityConversations
	}
	return c.GetConversations(viewerID, viewerID, nil, []string{listType}, order, orderBy, filters, page, pageSize, inboxID)
}

// ValidateVisibleUserRemoval is also called before the handler's assignment guard,
// so an owner receives the same actionable error while assigned or unassigned.
func (c *Manager) ValidateVisibleUserRemoval(conversation *models.Conversation, userID int) error {
	var attrs struct {
		AccessMode  string `json:"access_mode"`
		OwnerUserID int    `json:"owner_user_id"`
	}
	_ = json.Unmarshal(conversation.CustomAttributes, &attrs)
	isOwner := conversation.InboxOwnerUserID.Int == userID || attrs.OwnerUserID == userID
	for _, ownerID := range conversation.InboxOwnerUserIDs {
		if int(ownerID) == userID {
			isOwner = true
			break
		}
	}
	if (conversation.InboxAccessMode == "personal" || attrs.AccessMode == "personal") &&
		isOwner {
		return envelope.NewError(envelope.InputError, c.i18n.T("conversation.personalOwnerVisibilityProtected"), nil)
	}
	return nil
}

// Optional compare-and-set for interactive full-set edits. Integrations retain
// the established explicit replacement contract when no baseline is supplied.
func checkExpectedAssignees(current []int, expected [][]int) error {
	if len(expected) == 0 {
		return nil
	}
	want := map[int]bool{}
	for _, id := range expected[0] {
		want[id] = true
	}
	if len(want) != len(current) {
		return envelope.NewError(envelope.ConflictError, "Assignment changed. Reload the ticket and try again.", nil)
	}
	for _, id := range current {
		if !want[id] {
			return envelope.NewError(envelope.ConflictError, "Assignment changed. Reload the ticket and try again.", nil)
		}
	}
	return nil
}
