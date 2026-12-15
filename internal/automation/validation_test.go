package automation

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

func validSecurityRule() models.RuleRecord {
	return models.RuleRecord{Name: "Synthetic rule", Type: models.RuleTypeNewConversation, Enabled: false, Rules: json.RawMessage(`[{"group_operator":"OR","groups":[{"logical_op":"AND","rules":[{"field":"subject","operator":"contains","value":"SYNTHETIC_CUSTOMER_PROMPT"}]}],"actions":[{"type":"set_priority","value":["1"]}]}]`)}
}

func TestAutomationWholeRecordValidation(t *testing.T) {
	cases := map[string]func(*models.RuleRecord){"name": func(r *models.RuleRecord) { r.Name = " " }, "type_missing": func(r *models.RuleRecord) { r.Type = "" }, "type_unknown": func(r *models.RuleRecord) { r.Type = "SYNTHETIC_UNKNOWN" }, "events": func(r *models.RuleRecord) { r.Events = []string{"SYNTHETIC_UNKNOWN"} }, "json": func(r *models.RuleRecord) { r.Rules = []byte(`{`) }, "empty": func(r *models.RuleRecord) { r.Rules = []byte(`[]`) }, "null": func(r *models.RuleRecord) { r.Rules = []byte(`null`) }, "unknown_action": func(r *models.RuleRecord) {
		r.Rules = bytes.ReplaceAll(r.Rules, []byte("set_priority"), []byte("SYNTHETIC_UNKNOWN"))
	}, "unknown_condition": func(r *models.RuleRecord) {
		r.Rules = bytes.ReplaceAll(r.Rules, []byte("subject"), []byte("SYNTHETIC_UNKNOWN"))
	}, "unknown_operator": func(r *models.RuleRecord) {
		r.Rules = bytes.ReplaceAll(r.Rules, []byte("contains"), []byte("SYNTHETIC_UNKNOWN"))
	}}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := validSecurityRule()
			change(&r)
			e := &Engine{}
			if _, err := e.CreateRule(r); err == nil {
				t.Fatal("invalid create accepted")
			}
			if _, err := e.UpdateRule(42, r); err == nil {
				t.Fatal("invalid update accepted")
			}
		})
	}
	for _, typ := range []string{models.RuleTypeNewConversation, models.RuleTypeConversationUpdate, models.RuleTypeTimeTrigger} {
		r := validSecurityRule()
		r.Type = typ
		if err := validateRuleRecord(r); err != nil {
			t.Fatalf("valid rule rejected: %s", typ)
		}
	}
}

func TestAutomationEvaluationLogsExcludeContent(t *testing.T) {
	const marker = "SYNTHETIC_CUSTOMER_PROMPT"
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	e := &Engine{lo: &lo}
	if !e.evaluateRule(models.RuleDetail{Field: models.ConversationSubject, Operator: models.RuleOperatorContains, Value: marker}, cmodels.Conversation{Subject: null.StringFrom(marker)}, nil) {
		t.Fatal("legitimate match changed")
	}
	if strings.Contains(sink.String(), marker) {
		t.Fatal("rule or conversation content leaked")
	}
}
