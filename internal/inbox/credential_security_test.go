package inbox

import (
	"bytes"
	"encoding/json"
	"github.com/abhinavxd/libredesk/internal/crypto"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
	"strings"
	"testing"
)

func TestCredentialDecryptionNeverBecomesUnauthenticated(t *testing.T) {
	const marker = "SYNTHETIC_PASSWORD_EMAIL_DSN_URL_HEADER_CUSTOMER_PROMPT_RESPONSE"
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	m := &Manager{encryptionKey: strings.Repeat("S", 32), lo: &lo}
	for _, raw := range []string{`{"smtp":[{"auth_protocol":"plain","password":"enc:` + marker + `"}]}`, `{"imap":[{"password":"enc:` + marker + `"}]}`, `{"oauth":{"access_token":"enc:` + marker + `"}}`} {
		result, err := m.decryptInboxConfig(json.RawMessage(raw))
		if err == nil || result != nil {
			t.Fatal("broken credential became usable config")
		}
		if strings.Contains(err.Error()+sink.String(), marker) {
			t.Fatal("credential marker leaked")
		}
	}
	encrypted, err := crypto.Encrypt(marker, m.encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"smtp":[{"password":"` + encrypted + `"}]}`)
	out, err := m.decryptInboxConfig(raw)
	if err != nil || !strings.Contains(string(out), marker) {
		t.Fatal("legitimate decryption changed")
	}
	out, err = m.decryptInboxConfig(json.RawMessage(`{"smtp":[{"auth_protocol":"none","password":""}]}`))
	if err != nil || len(out) == 0 {
		t.Fatal("intentional unauthenticated config changed")
	}
}

func TestInboxAuthenticationSecretCannotRemainCiphertext(t *testing.T) {
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink})
	m := &Manager{lo: &lo, encryptionKey: strings.Repeat("S", 32)}
	record := imodels.Inbox{Secret: null.StringFrom("enc:SYNTHETIC_CORRUPT_SECRET")}
	if err := m.decryptInboxSecret(&record); err == nil {
		t.Fatal("corrupt authentication secret accepted")
	}
	if strings.Contains(sink.String(), "SYNTHETIC_") {
		t.Fatal("secret leaked")
	}
}
