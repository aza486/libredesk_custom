package webhook

import (
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/webhook/models"
)

// encryptSecret encrypts webhook secret if present.
func (m *Manager) encryptSecret(secret string) (string, error) {
	encrypted, err := crypto.Encrypt(secret, m.encryptionKey)
	if err != nil {
		m.lo.Error("error encrypting webhook secret", "category", dbutil.ErrorCategory(err))
		return "", err
	}
	return encrypted, nil
}

// decryptWebhook decrypts webhook secret in-place.
func (m *Manager) decryptWebhook(webhook *models.Webhook) error {
	decrypted, err := crypto.Decrypt(webhook.Secret, m.encryptionKey)
	if err != nil {
		m.lo.Error("error decrypting webhook secret", "webhook_id", webhook.ID, "category", dbutil.ErrorCategory(err))
		return err
	}

	webhook.Secret = decrypted
	return nil
}

// decryptWebhooks decrypts secrets for a slice of webhooks.
func (m *Manager) decryptWebhooks(webhooks []models.Webhook) error {
	for i := range webhooks {
		if err := m.decryptWebhook(&webhooks[i]); err != nil {
			m.lo.Error("error decrypting webhook secret", "webhook_id", webhooks[i].ID, "category", dbutil.ErrorCategory(err))
			return envelope.NewError(envelope.GeneralError, "Webhook secret decryption failed", nil)
		}
	}
	return nil
}
