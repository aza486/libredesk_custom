package oidc

import (
	"database/sql"
	"embed"
	"fmt"
	"strings"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/oidc/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

var (
	//go:embed queries.sql
	efs         embed.FS
	redirectURL = "/api/v1/oidc/%d/finish"
)

// Manager handles oidc-related operations.
type Manager struct {
	q             queries
	lo            *logf.Logger
	i18n          *i18n.I18n
	setting       settingsStore
	encryptionKey string
}

// Opts contains options for initializing the Manager.
type Opts struct {
	DB            *sqlx.DB
	Lo            *logf.Logger
	I18n          *i18n.I18n
	EncryptionKey string
}

// queries contains prepared SQL queries.
type queries struct {
	GetAllOIDC *sqlx.Stmt `query:"get-all-oidc"`
	GetOIDC    *sqlx.Stmt `query:"get-oidc"`
	InsertOIDC *sqlx.Stmt `query:"insert-oidc"`
	UpdateOIDC *sqlx.Stmt `query:"update-oidc"`
	DeleteOIDC *sqlx.Stmt `query:"delete-oidc"`
}

type settingsStore interface {
	GetAppRootURL() (string, error)
}

// New creates and returns a new instance of the oidc Manager.
func New(opts Opts, setting settingsStore) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}
	return &Manager{
		q:             q,
		lo:            opts.Lo,
		i18n:          opts.I18n,
		setting:       setting,
		encryptionKey: opts.EncryptionKey,
	}, nil
}

// Get returns an oidc by id.
func (o *Manager) Get(id int) (models.OIDC, error) {
	var oidc models.OIDC
	if err := o.q.GetOIDC.Get(&oidc, id); err != nil {
		if err == sql.ErrNoRows {
			return oidc, envelope.NewError(envelope.NotFoundError, o.i18n.T("validation.notFoundOidcProvider"), nil)
		}

		o.lo.Error("error fetching oidc", "category", dbutil.ErrorCategory(err))
		return oidc, envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := o.decryptOIDC(&oidc); err != nil {
		return models.OIDC{}, err
	}

	oidc.SetProviderLogo()
	rootURL, err := o.setting.GetAppRootURL()
	if err != nil {
		return models.OIDC{}, err
	}
	oidc.RedirectURI = fmt.Sprintf(rootURL+redirectURL, oidc.ID)
	return oidc, nil
}

// GetAll retrieves all oidc.
func (o *Manager) GetAll() ([]models.OIDC, error) {
	var oidc = make([]models.OIDC, 0)
	if err := o.q.GetAllOIDC.Select(&oidc); err != nil {
		o.lo.Error("error fetching oidc", "category", dbutil.ErrorCategory(err))
		return oidc, envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Get root URL of the app.
	rootURL, err := o.setting.GetAppRootURL()
	if err != nil {
		return nil, err
	}

	if err := o.decryptOIDCSlice(oidc); err != nil {
		return nil, err
	}

	// Set logo and redirect URL for each record
	for i := range oidc {
		oidc[i].RedirectURI = fmt.Sprintf(rootURL+redirectURL, oidc[i].ID)
		oidc[i].SetProviderLogo()
	}
	return oidc, nil
}

// Create adds a new oidc.
func (o *Manager) Create(oidc models.OIDC) (models.OIDC, error) {
	if err := o.validateCredentials(oidc); err != nil {
		return models.OIDC{}, err
	}

	// Encrypt sensitive fields before saving
	encryptedClientID, encryptedClientSecret, err := o.encryptOIDC(oidc.ClientID, oidc.ClientSecret)
	if err != nil {
		return models.OIDC{}, envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	probe := models.OIDC{ClientID: encryptedClientID, ClientSecret: encryptedClientSecret}
	if err := o.decryptOIDC(&probe); err != nil {
		return models.OIDC{}, err
	}
	var createdOIDC models.OIDC
	if err := o.q.InsertOIDC.Get(&createdOIDC, oidc.Name, oidc.Provider, oidc.ProviderURL, encryptedClientID, encryptedClientSecret, oidc.LogoURL); err != nil {
		o.lo.Error("error inserting oidc", "category", dbutil.ErrorCategory(err))
		return models.OIDC{}, envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := o.decryptOIDC(&createdOIDC); err != nil {
		return models.OIDC{}, err
	}

	return createdOIDC, nil
}

// Update updates a oidc by id.
func (o *Manager) Update(id int, oidc models.OIDC) (models.OIDC, error) {
	current, err := o.Get(id)
	if err != nil {
		return models.OIDC{}, err
	}

	// A masked secret keeps the stored one.
	if strings.Contains(oidc.ClientSecret, stringutil.PasswordDummy) {
		oidc.ClientSecret = current.ClientSecret
	}
	if err := o.validateCredentials(oidc); err != nil {
		return models.OIDC{}, err
	}

	// Encrypt sensitive fields before updating
	encryptedClientID, encryptedClientSecret, err := o.encryptOIDC(oidc.ClientID, oidc.ClientSecret)
	if err != nil {
		return models.OIDC{}, envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	probe := models.OIDC{ClientID: encryptedClientID, ClientSecret: encryptedClientSecret}
	if err := o.decryptOIDC(&probe); err != nil {
		return models.OIDC{}, err
	}
	var updatedOIDC models.OIDC
	if err := o.q.UpdateOIDC.Get(&updatedOIDC, id, oidc.Name, oidc.Provider, oidc.ProviderURL, encryptedClientID, encryptedClientSecret, oidc.Enabled, oidc.LogoURL); err != nil {
		o.lo.Error("error updating oidc", "category", dbutil.ErrorCategory(err))
		return models.OIDC{}, envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := o.decryptOIDC(&updatedOIDC); err != nil {
		return models.OIDC{}, err
	}

	return updatedOIDC, nil
}

// Delete deletes a oidc by its id.
func (o *Manager) Delete(id int) error {
	if _, err := o.q.DeleteOIDC.Exec(id); err != nil {
		o.lo.Error("error deleting oidc", "category", dbutil.ErrorCategory(err))
		return envelope.NewError(envelope.GeneralError, o.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// validateCredentials rejects a blank client id or secret; either one fails every token exchange, locking out OIDC-only agents with nothing to show the admin went wrong.
func (o *Manager) validateCredentials(oidc models.OIDC) error {
	if strings.TrimSpace(oidc.Name) == "" {
		return envelope.NewError(envelope.InputError, "Provider name is required", nil)
	}
	if strings.TrimSpace(oidc.ClientID) == "" {
		return envelope.NewError(envelope.InputError, o.i18n.Ts("globals.messages.empty", "name", "`client_id`"), nil)
	}
	if strings.TrimSpace(oidc.ClientSecret) == "" {
		return envelope.NewError(envelope.InputError, o.i18n.Ts("globals.messages.empty", "name", "`client_secret`"), nil)
	}
	return nil
}

// encryptOIDC encrypts sensitive OIDC fields (ClientID and ClientSecret).
// Returns the encrypted values and any error encountered.
func (o *Manager) encryptOIDC(clientID, clientSecret string) (encClientID, encClientSecret string, err error) {
	encClientID, err = crypto.Encrypt(clientID, o.encryptionKey)
	if err != nil {
		o.lo.Error("error encrypting client_id", "category", dbutil.ErrorCategory(err))
		return "", "", err
	}

	encClientSecret, err = crypto.Encrypt(clientSecret, o.encryptionKey)
	if err != nil {
		o.lo.Error("error encrypting client_secret", "category", dbutil.ErrorCategory(err))
		return "", "", err
	}

	return encClientID, encClientSecret, nil
}

// Decryption is all-or-nothing; failed credentials are never sent to a provider.
func (o *Manager) decryptOIDC(record *models.OIDC) error {
	id, err := crypto.Decrypt(record.ClientID, o.encryptionKey)
	if err != nil {
		return envelope.NewError(envelope.GeneralError, "OIDC credential decryption failed", nil)
	}
	secret, err := crypto.Decrypt(record.ClientSecret, o.encryptionKey)
	if err != nil {
		return envelope.NewError(envelope.GeneralError, "OIDC credential decryption failed", nil)
	}
	record.ClientID = id
	record.ClientSecret = secret
	return nil
}
func (o *Manager) decryptOIDCSlice(records []models.OIDC) error {
	for i := range records {
		if err := o.decryptOIDC(&records[i]); err != nil {
			return err
		}
	}
	return nil
}
