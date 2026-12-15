package email

import (
	"errors"

	"github.com/abhinavxd/libredesk/internal/crypto"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
)

var errMailCredentials = errors.New("mail authentication configuration is unavailable")

// Called after config decryption, before any connection. Deliberately configured
// unauthenticated SMTP remains valid; encrypted remnants must never be passwords.
func validateSMTPAuth(cfg imodels.SMTPConfig, oauth *imodels.OAuthConfig) error {
	if oauth != nil && oauth.AccessToken != "" {
		if crypto.IsEncrypted(oauth.AccessToken) || cfg.Username == "" {
			return errMailCredentials
		}
		return nil
	}
	switch cfg.AuthProtocol {
	case "", "none":
		return nil
	case "plain", "login", "cram":
		if cfg.Username == "" || cfg.Password == "" || crypto.IsEncrypted(cfg.Password) {
			return errMailCredentials
		}
		return nil
	default:
		return errMailCredentials
	}
}

func validateIMAPAuth(authType string, oauth *imodels.OAuthConfig, cfg imodels.IMAPConfig) error {
	if cfg.Username == "" {
		return errMailCredentials
	}
	if authType == imodels.AuthTypeOAuth2 {
		if oauth == nil || oauth.AccessToken == "" || crypto.IsEncrypted(oauth.AccessToken) {
			return errMailCredentials
		}
		return nil
	}
	if cfg.Password == "" || crypto.IsEncrypted(cfg.Password) {
		return errMailCredentials
	}
	return nil
}
