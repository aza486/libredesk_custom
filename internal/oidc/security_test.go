package oidc

import (
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/oidc/models"
	"strings"
	"testing"
)

func TestOIDCCredentialDecryptionIsAtomic(t *testing.T) {
	m := &Manager{encryptionKey: strings.Repeat("S", 32)}
	good, err := crypto.Encrypt("SYNTHETIC_CLIENT_ID", m.encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	record := models.OIDC{ClientID: good, ClientSecret: "enc:SYNTHETIC_BROKEN_SECRET"}
	before := record
	if err := m.decryptOIDC(&record); err == nil || record != before {
		t.Fatal("partial or successful credential decryption on corruption")
	}
	records := []models.OIDC{before}
	if m.decryptOIDCSlice(records) == nil {
		t.Fatal("corrupt provider batch accepted")
	}
	record = models.OIDC{ClientID: good, ClientSecret: good}
	if err := m.decryptOIDC(&record); err != nil || record.ClientID != "SYNTHETIC_CLIENT_ID" {
		t.Fatal("valid decryption changed")
	}
}
