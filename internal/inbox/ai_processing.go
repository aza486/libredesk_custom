package inbox

import (
	"github.com/abhinavxd/libredesk/internal/envelope"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
)

// The setting belongs to the inbox, independently of its owners and email auth type.
func validateAIProcessing(in imodels.Inbox) error {
	if in.AIProcessingEnabled.Valid && !in.AIProcessingEnabled.Bool &&
		(in.Channel != ChannelEmail || in.AccessMode != "personal") {
		return envelope.NewError(envelope.InputError, "ai_processing_enabled can only be disabled for personal email inboxes", nil)
	}
	return nil
}
