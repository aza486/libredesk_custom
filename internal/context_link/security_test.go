package contextlink

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/context_link/models"
	"github.com/zerodha/logf"
)

func TestCorruptContextLinkBatchFailsClosed(t *testing.T) {
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink})
	m := &Manager{lo: &lo, encryptionKey: strings.Repeat("S", 32)}
	links := []models.ContextLink{{Secret: "enc:SYNTHETIC_PRIVATE_SECRET"}}
	err := m.decryptLinks(links)
	if err == nil || strings.Contains(err.Error()+sink.String(), "SYNTHETIC_PRIVATE_SECRET") {
		t.Fatal("corrupt context link exposed or accepted")
	}
}

func TestCorruptContextLinkUpdateFailsBeforeDatabaseWrite(t *testing.T) {
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink})
	m := &Manager{lo: &lo, encryptionKey: strings.Repeat("S", 32)}
	// Deliberately no prepared query: invalid ciphertext must fail before SQL.
	result, err := m.Update(1, models.ContextLink{Secret: "enc:SYNTHETIC_PRIVATE_SECRET"})
	if err == nil || result.ID != 0 || strings.Contains(err.Error()+sink.String(), "SYNTHETIC_PRIVATE_SECRET") {
		t.Fatal("invalid credential persisted or disclosed")
	}
}
