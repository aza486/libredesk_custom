package conversation

import (
	"bytes"
	"strings"
	"testing"

	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/lib/pq"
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

func TestMessageDriverDiagnosticsExcludePrivateDetails(t *testing.T) {
	const marker = "SYNTHETIC_EMAIL_PASSWORD_DSN_URL_RESPONSE"
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	db, calls := testutil.FaultDB(t, &pq.Error{Code: "23505", Message: marker, Detail: marker})
	stmt, err := db.Preparex("SELECT synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t)}
	m.q.GetMessage = stmt
	_, err = m.GetMessage(marker)
	if err == nil || calls.Load() != 1 || strings.Contains(sink.String()+err.Error(), marker) {
		t.Fatal("message driver details leaked or false success")
	}
}
