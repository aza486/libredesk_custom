package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/abhinavxd/libredesk/internal/authz"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
)

func authorizeMentionAuthor(actor umodels.User, conv models.Conversation) error {
	if !actor.Enabled || actor.Type != umodels.UserTypeAgent || !slices.Contains(actor.Permissions, "messages:write") || !slices.Contains(actor.Permissions, "conversations:read") || !authz.CanReadConversation(actor, conv) {
		return envelope.NewError(envelope.PermissionError, "Permission denied", nil)
	}
	return nil
}

// A note author may share through the existing assignment capability or their
// established visibility-management role. Read access alone is insufficient.
func canGrantMentionAccess(actor umodels.User, conv models.Conversation) bool {
	if actor.HasAdminRole() || slices.Contains(actor.Permissions, "conversations:update_user_assignee") {
		return true
	}
	attrs := map[string]any{}
	_ = json.Unmarshal(conv.CustomAttributes, &attrs)
	if authz.CanManageCustomerVisibility(attrs, actor.ID) {
		return true
	}
	if conv.InboxAccessMode == "personal" {
		return conv.InboxOwnerUserID.Int == actor.ID || slices.Contains(conv.InboxOwnerUserIDs, int64(actor.ID))
	}
	return authz.IsCustomerConversation(conv) && slices.Contains(actor.Roles, "Kundensupport")
}

func (c *Manager) lockMentionContext(tx *sqlx.Tx, uuid string, actorID int) (models.Conversation, umodels.User, error) {
	var id int
	if err := tx.Get(&id, `SELECT id FROM conversations WHERE uuid=$1 FOR UPDATE`, uuid); err != nil {
		return models.Conversation{}, umodels.User{}, err
	}
	var conv models.Conversation
	if err := tx.Stmtx(c.q.GetConversation).Get(&conv, 0, uuid, ""); err != nil {
		return conv, umodels.User{}, err
	}
	routes, err := loadCustomerRoutes(tx, []string{uuid})
	if err != nil {
		return conv, umodels.User{}, err
	}
	conv.CustomerTicket = routes[uuid].Customer
	conv.CustomerRedistributed = routes[uuid].Redistributed
	if err := tx.Select(&conv.InboxOwnerUserIDs, `SELECT user_id FROM personal_inbox_owners WHERE inbox_id=$1`, conv.InboxID); err != nil {
		return conv, umodels.User{}, err
	}
	actor, err := c.userStore.GetAgent(actorID, "")
	if err != nil {
		return conv, actor, err
	}
	return conv, actor, authorizeMentionAuthor(actor, conv)
}

// Direct, team and API-all mentions expand to the same active human snapshot.
// Recipient read access is deliberately not a prerequisite for targeted sharing.
func (c *Manager) resolveMentionRecipients(conv models.Conversation, mentions []models.MentionInput) ([]models.MentionInput, error) {
	candidates := map[int]bool{}
	for _, mention := range mentions {
		switch mention.Type {
		case models.MentionTypeAll:
			employees, err := c.conversationEmployees(c.db, conv, "mention")
			if err != nil {
				return nil, err
			}
			for _, employee := range employees {
				candidates[employee.ID] = true
			}
		case models.MentionTypeAgent:
			if mention.ID > 0 {
				candidates[mention.ID] = true
			}
		case models.MentionTypeTeam:
			members, err := c.teamStore.GetMembers(mention.ID)
			if err != nil {
				return nil, err
			}
			for _, member := range members {
				candidates[member.ID] = true
			}
		default:
			return nil, envelope.NewError(envelope.InputError, "Invalid mention type", nil)
		}
	}
	ids := make([]int, 0, len(candidates))
	for id := range candidates {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	result := []models.MentionInput{}
	for _, id := range ids {
		agent, err := c.userStore.GetAgent(id, "")
		if err != nil {
			var missing envelope.Error
			if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &missing) && missing.ErrorType == envelope.NotFoundError) {
				continue
			}
			return nil, err
		}
		if agent.Enabled && agent.Type == umodels.UserTypeAgent && agent.Email.String != "System" && slices.Contains(agent.Permissions, "conversations:read") {
			result = append(result, models.MentionInput{Type: models.MentionTypeAgent, ID: id})
		}
	}
	return result, nil
}

// The caller locks the conversation before the message, exactly as assignment
// writers do. The saved note, recipients, additive assignments and grants commit
// together; repeated application to a saved message cannot regrant revoked access.
func (c *Manager) insertMentionsTx(tx *sqlx.Tx, message *models.Message, actorID int, mentions []models.MentionInput) ([]models.MentionInput, error) {
	conv, actor, err := c.lockMentionContext(tx, message.ConversationUUID, actorID)
	if err != nil {
		return nil, err
	}
	if !message.Private || message.SenderID != actorID {
		return nil, envelope.NewError(envelope.PermissionError, "Mentions require the author's private note", nil)
	}
	recipients, err := c.resolveMentionRecipients(conv, mentions)
	if err != nil {
		return nil, err
	}
	ids := []int{}
	for _, recipient := range recipients {
		ids = append(ids, recipient.ID)
	}
	if err := validateActiveAssignees(tx, ids); err != nil {
		return nil, err
	}
	added := []models.MentionInput{}
	assignments := []int{}
	for _, id := range conv.AssignedUserIDs {
		assignments = append(assignments, int(id))
	}
	if len(assignments) == 0 && conv.AssignedUserID.Valid {
		assignments = append(assignments, conv.AssignedUserID.Int)
	}
	attrs := map[string]any{}
	if err := json.Unmarshal(conv.CustomAttributes, &attrs); err != nil {
		return nil, err
	}
	collaborators := attributeUserIDs(attrs[mentionAssigneeKey])
	for _, recipient := range recipients {
		var exists bool
		if err := tx.Get(&exists, `SELECT EXISTS(SELECT 1 FROM conversation_mentions WHERE message_id=$1 AND mentioned_user_id=$2)`, message.ID, recipient.ID); err != nil {
			return nil, err
		}
		if exists {
			continue
		}
		user, err := c.userStore.GetAgent(recipient.ID, "")
		if err != nil {
			return nil, err
		}
		if !canGrantMentionAccess(actor, conv) && !authz.CanReadConversation(user, conv) {
			return nil, envelope.NewError(envelope.PermissionError, "Not permitted to share this ticket", nil)
		}
		if _, err := tx.Exec(`INSERT INTO conversation_mentions(conversation_id,message_id,mentioned_user_id,mentioned_by_user_id) VALUES($1,$2,$3,$4)`, conv.ID, message.ID, recipient.ID, actorID); err != nil {
			return nil, err
		}
		added = append(added, recipient)
		if !slices.Contains(assignments, recipient.ID) {
			assignments = append(assignments, recipient.ID)
			collaborators = append(collaborators, recipient.ID)
		}
	}
	if len(added) == 0 {
		return added, nil
	}
	attrs[mentionAssigneeKey] = collaborators
	// Only recipients of this saved note gain visibility. Never turn old explicit
	// visibility or another assignment's visibility into a revocable mention grant.
	grants := []int{}
	for _, recipient := range added {
		grants = append(grants, recipient.ID)
	}
	syncAssignmentVisibility(attrs, assignments, true, grants)
	raw, err := json.Marshal(attrs)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE conversations SET custom_attributes=$2,updated_at=now() WHERE id=$1`, conv.ID, raw); err != nil {
		return nil, err
	}
	if err := replaceUserAssignees(tx, conv.ID, assignments, actorID); err != nil {
		return nil, err
	}
	return added, nil
}

func (c *Manager) InsertMentions(conversationID, messageID, actorID int, mentions []models.MentionInput) error {
	uuid, err := c.GetConversationUUID(conversationID)
	if err != nil {
		return err
	}
	tx, err := c.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, _, err := c.lockMentionContext(tx, uuid, actorID); err != nil {
		return err
	}
	var message models.Message
	if err := tx.Get(&message, `SELECT id,uuid,content,text_content,sender_id,private FROM conversation_messages WHERE id=$1 AND conversation_id=$2 AND sender_id=$3 AND private AND meta->>'deleted_at' IS NULL FOR UPDATE`, messageID, conversationID, actorID); err != nil {
		return err
	}
	message.ConversationID = conversationID
	message.ConversationUUID = uuid
	added, err := c.insertMentionsTx(tx, &message, actorID, mentions)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(added) > 0 {
		c.afterMentionsCommitted(message, added, actorID)
	}
	return nil
}

func (c *Manager) afterMentionsCommitted(message models.Message, recipients []models.MentionInput, actorID int) {
	if conv, err := c.GetConversation(0, message.ConversationUUID, ""); err == nil {
		c.BroadcastConversationUpdate(conv.UUID, map[string]any{"assigned_user_id": conv.AssignedUserID, "assigned_user_ids": conv.AssignedUserIDs, "custom_attributes": conv.CustomAttributes})
	}
	c.NotifyMention(message.ConversationUUID, message, recipients, actorID)
}
