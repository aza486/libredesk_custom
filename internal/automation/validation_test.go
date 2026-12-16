package automation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/stretchr/testify/mock"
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

// Mirrors CreateOrEditRule + RuleBox after selecting Subject / equals and
// Add private note. The second OR group is an intentional empty UI placeholder.
func uiCompatibleSecurityRule() models.RuleRecord {
	return models.RuleRecord{Name: "Synthetic UI rule", Description: "Synthetic UI description", Type: models.RuleTypeNewConversation, Enabled: false, Rules: json.RawMessage(`[{"groups":[{"rules":[{"field":"subject","field_type":"conversation","operator":"equals","value":"SYNTHETIC_SUBJECT"}],"logical_op":"OR"},{"rules":[],"logical_op":"OR"}],"actions":[{"type":"send_private_note","value":["<p>SYNTHETIC_PRIVATE_NOTE</p>"]}],"group_operator":"OR"}]`)}
}

func TestAutomationUIGroupValidation(t *testing.T) {
	for _, groupOperator := range []string{models.OperatorAnd, models.OperatorOR} {
		t.Run(groupOperator, func(t *testing.T) {
			record := uiCompatibleSecurityRule()
			var rules []models.Rule
			if err := json.Unmarshal(record.Rules, &rules); err != nil {
				t.Fatal(err)
			}
			filled, empty := rules[0].Groups[0], rules[0].Groups[1]
			cases := []struct {
				name   string
				groups []models.RuleGroup
				valid  bool
			}{
				{"first_filled", []models.RuleGroup{filled, empty}, true},
				{"second_filled", []models.RuleGroup{empty, filled}, true},
				{"both_filled", []models.RuleGroup{filled, filled}, true},
				{"single", []models.RuleGroup{filled}, true},
				{"both_empty", []models.RuleGroup{empty, empty}, false},
				{"no_groups", nil, false},
				{"too_many", []models.RuleGroup{filled, empty, empty}, false},
				{"invalid_empty_group_operator", []models.RuleGroup{filled, {LogicalOp: "SYNTHETIC_UNKNOWN"}}, false},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					rules[0].GroupOperator = groupOperator
					rules[0].Groups = tc.groups
					raw, err := json.Marshal(rules)
					if err != nil {
						t.Fatal(err)
					}
					record.Rules = raw
					if (validateRuleRecord(record) == nil) != tc.valid {
						t.Fatal("unexpected UI group validation result")
					}
				})
			}
		})
	}
	for _, replacement := range [][2]string{{`"group_operator":"OR"`, `"group_operator":"SYNTHETIC_UNKNOWN"`}, {`"logical_op":"OR"`, `"logical_op":"SYNTHETIC_UNKNOWN"`}, {`"subject"`, `"SYNTHETIC_UNKNOWN"`}, {`"send_private_note"`, `"SYNTHETIC_UNKNOWN"`}, {`["<p>SYNTHETIC_PRIVATE_NOTE</p>"]`, `[]`}, {`["<p>SYNTHETIC_PRIVATE_NOTE</p>"]`, `[" "]`}} {
		record := uiCompatibleSecurityRule()
		record.Rules = bytes.ReplaceAll(record.Rules, []byte(replacement[0]), []byte(replacement[1]))
		if validateRuleRecord(record) == nil {
			t.Fatal("invalid field, action or operator accepted")
		}
	}
}

func TestAutomationUIGroupEvaluation(t *testing.T) {
	for _, operator := range []string{models.OperatorAnd, models.OperatorOR} {
		for _, layout := range []string{"first_filled", "second_filled", "both_filled", "single", "both_empty", "no_groups"} {
			for _, matches := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/match_%t", operator, layout, matches), func(t *testing.T) {
					record := uiCompatibleSecurityRule()
					var rules []models.Rule
					if err := json.Unmarshal(record.Rules, &rules); err != nil {
						t.Fatal(err)
					}
					filled, empty := rules[0].Groups[0], rules[0].Groups[1]
					switch layout {
					case "first_filled":
						rules[0].Groups = []models.RuleGroup{filled, empty}
					case "second_filled":
						rules[0].Groups = []models.RuleGroup{empty, filled}
					case "both_filled":
						rules[0].Groups = []models.RuleGroup{filled, filled}
					case "single":
						rules[0].Groups = []models.RuleGroup{filled}
					case "both_empty":
						rules[0].Groups = []models.RuleGroup{empty, empty}
					case "no_groups":
						rules[0].Groups = nil
					}
					rules[0].GroupOperator = operator
					store := new(mockConversationStore)
					store.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
					engine := createTestEngine(store)
					subject := "SYNTHETIC_NO_MATCH"
					if matches {
						subject = "SYNTHETIC_SUBJECT"
					}
					engine.evalConversationRules(rules, cmodels.Conversation{ID: 1, UUID: "synthetic-conversation", Subject: null.StringFrom(subject)}, nil)
					want := 0
					if matches && layout != "both_empty" && layout != "no_groups" {
						want = 1
					}
					if store.callCount != want {
						t.Fatalf("action count %d, want %d", store.callCount, want)
					}
					if want == 1 && store.appliedActions[0].Value[0] != "<p>SYNTHETIC_PRIVATE_NOTE</p>" {
						t.Fatal("action value changed")
					}
				})
			}
		}
		if evaluateFinalResult(nil, operator) || evaluateFinalResult([]bool{}, operator) {
			t.Fatal("empty evaluation matched")
		}
	}
}

func TestBestEffortActionFailureContinuesWithoutRetry(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_CUSTOMER_PROMPT_RESPONSE"
	for _, failureAt := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(failureAt), func(t *testing.T) {
			var sink bytes.Buffer
			lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
			store := new(mockConversationStore)
			rule := models.Rule{GroupOperator: models.OperatorAnd, Groups: []models.RuleGroup{{LogicalOp: models.OperatorOR, Rules: []models.RuleDetail{{Field: models.ConversationSubject, Operator: models.RuleOperatorEquals, Value: "synthetic"}}}}, Actions: []models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"1"}}, {Type: models.ActionSetStatus, Value: []string{"2"}}, {Type: models.ActionSendPrivateNote, Value: []string{"synthetic"}}}}
			for idx, action := range rule.Actions {
				var err error
				if idx == failureAt {
					err = errors.New(marker)
				}
				store.On("ApplyAction", action, mock.Anything, mock.Anything).Return(err).Once()
			}
			e := &Engine{conversationStore: store, lo: &lo}
			e.evalConversationRules([]models.Rule{rule}, cmodels.Conversation{ID: 1, UUID: "synthetic", Subject: null.StringFrom("synthetic")}, nil)
			if store.callCount != 3 || e.isSuppressed("synthetic") {
				t.Fatal("best effort actions repeated, lost, or suppression retained")
			}
			if strings.Count(sink.String(), "error applying action") != 1 || strings.Contains(sink.String(), marker) {
				t.Fatal("failure visibility/privacy changed")
			}
			store.AssertExpectations(t)
		})
	}
}
