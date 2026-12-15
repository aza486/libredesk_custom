package automation

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
)

// Validate the whole record before the single atomic SQL write. Existing stored
// rules are not rewritten or enabled by validation.
func validateRuleRecord(record models.RuleRecord) error {
	invalid := func() error { return envelope.NewError(envelope.InputError, "Invalid automation rule", nil) }
	if strings.TrimSpace(record.Name) == "" || len([]rune(record.Name)) > 140 {
		return invalid()
	}
	if !slices.Contains([]string{models.RuleTypeNewConversation, models.RuleTypeConversationUpdate, models.RuleTypeTimeTrigger}, record.Type) {
		return invalid()
	}
	for _, event := range record.Events {
		if !slices.Contains([]string{models.EventConversationUserAssigned, models.EventConversationTeamAssigned, models.EventConversationStatusChange, models.EventConversationPriorityChange, models.EventConversationMessageOutgoing, models.EventConversationMessageIncoming}, event) {
			return invalid()
		}
	}
	var rules []models.Rule
	if json.Unmarshal(record.Rules, &rules) != nil || len(rules) == 0 {
		return invalid()
	}
	for _, rule := range rules {
		if !validLogicalOperator(rule.GroupOperator) || len(rule.Groups) == 0 || len(rule.Groups) > 2 || len(rule.Actions) == 0 {
			return invalid()
		}
		hasCondition := false
		for _, group := range rule.Groups {
			if !validLogicalOperator(group.LogicalOp) {
				return invalid()
			}
			for _, detail := range group.Rules {
				hasCondition = true
				if !slices.Contains([]string{models.RuleOperatorContains, models.RuleOperatorNotContains, models.RuleOperatorEquals, models.RuleOperatorNotEqual, models.RuleOperatorSet, models.RuleOperatorNotSet, models.RuleOperatorGreaterThan, models.RuleOperatorLessThan, models.RuleOperatorStartsWith}, detail.Operator) {
					return invalid()
				}
				switch detail.FieldType {
				case "", models.FieldTypeConversationField:
					if !slices.Contains([]string{models.ConversationSubject, models.ConversationContent, models.ConversationStatus, models.ConversationPriority, models.ConversationAssignedUser, models.ConversationAssignedTeam, models.ConversationHoursSinceCreated, models.ConversationHoursSinceFirstReply, models.ConversationHoursSinceLastReply, models.ConversationHoursSinceResolved, models.ConversationInbox, models.ContactEmail, models.ConversationPreviousStatus, models.ConversationPreviousPriority, models.ConversationPreviousAssignedUser, models.ConversationPreviousAssignedTeam}, detail.Field) {
						return invalid()
					}
				case models.FieldTypeContactCustomAttribute:
					if strings.TrimSpace(detail.Field) == "" {
						return invalid()
					}
				default:
					return invalid()
				}
			}
		}
		if !hasCondition {
			return invalid()
		}
		for _, action := range rule.Actions {
			if action.Type != models.ActionSendCSAT && action.Type != models.ActionNotify && len(action.Value) == 0 {
				return invalid()
			}
			if action.Type != models.ActionSendCSAT && action.Type != models.ActionNotify {
				for _, value := range action.Value {
					if strings.TrimSpace(value) == "" {
						return invalid()
					}
				}
			}
			if action.Type == models.ActionTriggerWebhook && len(action.Value) < 2 {
				return invalid()
			}
			switch action.Type {
			case models.ActionAssignTeam, models.ActionAssignUser, models.ActionSetStatus, models.ActionSetPriority, models.ActionSendPrivateNote, models.ActionReply, models.ActionSetSLA, models.ActionAddTags, models.ActionSetTags, models.ActionRemoveTags, models.ActionSendCSAT, models.ActionSnooze, models.ActionTriggerWebhook:
				// Value semantics and ACLs remain enforced by the existing ApplyAction path.
			case models.ActionNotify:
				if strings.TrimSpace(action.Subject) == "" || strings.TrimSpace(action.Message) == "" || len(action.Recipients) == 0 || len(action.Recipients) > models.MaxNotifyRecipients {
					return invalid()
				}
				for _, recipient := range action.Recipients {
					if recipient == models.NotifyRecipientAssignee || recipient == models.NotifyRecipientAssignedTeam {
						continue
					}
					parts := strings.Split(recipient, ":")
					if len(parts) != 2 || (parts[0] != models.NotifyRecipientTeam && parts[0] != models.NotifyRecipientUser) {
						return invalid()
					}
					id, err := strconv.Atoi(parts[1])
					if err != nil || id <= 0 {
						return invalid()
					}
				}
			default:
				return invalid()
			}
		}
	}
	return nil
}

func validLogicalOperator(value string) bool {
	return value == models.OperatorAnd || value == models.OperatorOR
}
