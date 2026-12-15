package setting

import (
	"bytes"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/zerodha/logf"
	"strings"
	"testing"
)

func TestSettingCredentialFailureDoesNotReturnCiphertext(t *testing.T) {
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	m := &Manager{lo: &lo, encryptionKey: strings.Repeat("S", 32), encryptedFields: map[string]bool{"notification.email.password": true}}
	raw := []byte(`{"notification.email.password":"enc:SYNTHETIC_PASSWORD"}`)
	out, err := m.decryptSettings(raw)
	if err == nil || out != nil {
		t.Fatal("broken credential returned in settings")
	}
	if strings.Contains(sink.String()+err.Error(), "SYNTHETIC_PASSWORD") {
		t.Fatal("credential leaked")
	}
	enc, err := crypto.Encrypt("SYNTHETIC_PASSWORD", m.encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	out, err = m.decryptSettings([]byte(`{"notification.email.password":"` + enc + `"}`))
	if err != nil || !strings.Contains(string(out), "SYNTHETIC_PASSWORD") {
		t.Fatal("legitimate success data changed")
	}
}
