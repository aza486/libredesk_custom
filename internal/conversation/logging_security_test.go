package conversation

import (
	"bytes"
	"strings"
	"testing"

	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/zerodha/logf"
)

func TestActionDiagnosticsExcludeUntrustedTypeAndValues(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_PASSWORD_EMAIL_URL_HEADER_CUSTOMER_PROMPT_BODY"
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	manager := &Manager{lo: &lo}
	for _, values := range [][]string{nil, {marker}} {
		err := manager.ApplyAction(amodels.RuleAction{Type: marker, Value: values}, models.Conversation{}, umodels.User{ID: 1})
		if err == nil {
			t.Fatal("invalid action reported success")
		}
		if strings.Contains(sink.String(), marker) || strings.Contains(err.Error(), marker) {
			t.Fatal("action data leaked")
		}
	}
}
