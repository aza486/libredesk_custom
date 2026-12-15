package automation

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/stretchr/testify/mock"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

// Executed by the existing isolated PostgreSQL CI harness, never needs a new service.
func TestSecurityPostgresAutomationWrites(t *testing.T) {
	db := testutil.NewDB(t, "automation_security")
	defer db.Close()
	lo := logf.New(logf.Opts{})
	e, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := db.Get(&n, `SELECT count(*) FROM automation_rules`); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	for _, change := range []func(*json.RawMessage){func(r *json.RawMessage) { *r = json.RawMessage(`[{"actions":[{"type":"SYNTHETIC_UNKNOWN"}]}]`) }} {
		r := validSecurityRule()
		change(&r.Rules)
		if _, err := e.CreateRule(r); err == nil {
			t.Fatal("invalid create accepted")
		}
		if count() != before {
			t.Fatal("invalid create mutated database")
		}
	}
	for _, name := range []string{"", " "} {
		r := validSecurityRule()
		r.Name = name
		if _, err := e.CreateRule(r); err == nil {
			t.Fatal("blank name accepted")
		}
		if count() != before {
			t.Fatal("invalid name persisted")
		}
	}
	for _, typ := range []string{"", "SYNTHETIC_UNKNOWN"} {
		r := validSecurityRule()
		r.Type = typ
		if _, err := e.CreateRule(r); err == nil {
			t.Fatal("invalid type accepted")
		}
		if count() != before {
			t.Fatal("invalid type persisted")
		}
	}
	created, err := e.CreateRule(validSecurityRule())
	if err != nil {
		t.Fatal(err)
	}
	if created.Enabled {
		t.Fatal("disabled rule enabled")
	}
	var enabled bool
	if err := db.Get(&enabled, `SELECT enabled FROM automation_rules WHERE id=$1`, created.ID); err != nil || enabled {
		t.Fatal("disabled state not persisted")
	}
	before = count()
	if _, err := e.UpdateRule(98765432, uiCompatibleSecurityRule()); err == nil {
		t.Fatal("missing update accepted")
	} else if apiErr, ok := err.(envelope.Error); !ok || apiErr.Code != 404 {
		t.Fatal("missing update did not return 404")
	}
	if count() != before {
		t.Fatal("update created a rule")
	}
	invalid := validSecurityRule()
	invalid.Type = "SYNTHETIC_UNKNOWN"
	if _, err := e.UpdateRule(created.ID, invalid); err == nil {
		t.Fatal("invalid update accepted")
	}
	saved, err := e.GetRule(created.ID)
	if err != nil || saved.Name != created.Name || saved.Enabled || saved.Type != created.Type {
		t.Fatal("rejected update changed stored rule")
	}
	if len(e.rules) != 0 {
		t.Fatal("disabled or rejected rule entered executable rule set")
	}
	// All weights roll back when any referenced rule is missing.
	if err := e.UpdateRuleWeights(map[int]int{created.ID: 77, 98765432: 88}); err == nil {
		t.Fatal("missing batch member accepted")
	}
	unchanged, err := e.GetRule(created.ID)
	if err != nil || unchanged.Weight != created.Weight {
		t.Fatal("weight batch partially persisted")
	}
	// Legacy invalid definitions remain stored, but cannot be enabled/executed.
	legacy := validSecurityRule()
	legacy.Type = "SYNTHETIC_UNKNOWN"
	var legacyID int
	if err := db.Get(&legacyID, `INSERT INTO automation_rules(name,type,rules,enabled) VALUES($1,$2,$3,false) RETURNING id`, legacy.Name, legacy.Type, legacy.Rules); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ToggleRule(legacyID); err == nil {
		t.Fatal("invalid legacy automation enabled")
	}
	if _, err := db.Exec(`UPDATE automation_rules SET enabled=true WHERE id=$1`, legacyID); err != nil {
		t.Fatal(err)
	}
	e.ReloadRules()
	if len(e.rules) != 0 {
		t.Fatal("invalid stored rule entered execution cache")
	}

	// A regular two-group UI definition survives persistence, reload and update.
	ui := uiCompatibleSecurityRule()
	persisted, err := e.CreateRule(ui)
	if err != nil {
		t.Fatal(err)
	}
	assertDefinition := func(record models.RuleRecord) {
		t.Helper()
		var want, got any
		if json.Unmarshal(ui.Rules, &want) != nil || json.Unmarshal(record.Rules, &got) != nil || !reflect.DeepEqual(want, got) {
			t.Fatal("stored UI conditions/actions changed")
		}
		if record.Enabled || record.Name != ui.Name || record.Description != ui.Description || record.Type != ui.Type {
			t.Fatal("stored UI metadata or explicit disabled state changed")
		}
	}
	assertDefinition(persisted)
	e.ReloadRules()
	if len(e.rules) != 0 {
		t.Fatal("disabled UI rule entered cache")
	}
	stored, err := e.GetRule(persisted.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertDefinition(stored)
	ui.Name = "Synthetic renamed UI rule"
	updated, err := e.UpdateRule(persisted.ID, ui)
	if err != nil {
		t.Fatal(err)
	}
	assertDefinition(updated)
	e.ReloadRules()
	stored, err = e.GetRule(persisted.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertDefinition(stored)
	if stored.Name != ui.Name || len(e.rules) != 0 {
		t.Fatal("UI update/reload contract changed")
	}
	if _, err = e.ToggleRule(persisted.ID); err != nil {
		t.Fatal(err)
	}
	e.ReloadRules()
	if len(e.rules) != 1 {
		t.Fatal("valid stored UI rule not cached, or invalid legacy rule cached")
	}
	var definition []models.Rule
	if json.Unmarshal(ui.Rules, &definition) != nil || !reflect.DeepEqual(e.rules[0].Groups, definition[0].Groups) || !reflect.DeepEqual(e.rules[0].Actions, definition[0].Actions) {
		t.Fatal("cache changed conditions/actions")
	}
	store := new(mockConversationStore)
	store.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	e.SetConversationStore(store)
	e.evalConversationRules(e.rules, cmodels.Conversation{ID: 1, UUID: "synthetic-ui", Subject: null.StringFrom("SYNTHETIC_SUBJECT")}, nil)
	if store.callCount != 1 || store.appliedActions[0].Type != models.ActionSendPrivateNote {
		t.Fatal("reloaded UI rule did not execute")
	}
	legacySaved, err := e.GetRule(legacyID)
	if err != nil || !legacySaved.Enabled || legacySaved.Type != legacy.Type {
		t.Fatal("invalid legacy definition was automatically changed")
	}

}
