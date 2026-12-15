package automation

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/mock"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

// Read the stored row independently of the application's string projection.
// In particular, NULL must remain distinguishable from an empty description.
type automationRuleSnapshot struct {
	ID            int             `db:"id"`
	CreatedAt     time.Time       `db:"created_at"`
	UpdatedAt     time.Time       `db:"updated_at"`
	Name          string          `db:"name"`
	Description   sql.NullString  `db:"description"`
	Type          string          `db:"type"`
	Events        []byte          `db:"events"`
	Enabled       bool            `db:"enabled"`
	Weight        int             `db:"weight"`
	ExecutionMode string          `db:"execution_mode"`
	Rules         json.RawMessage `db:"rules"`
}

func snapshotAutomationRule(t *testing.T, db *sqlx.DB, id int) automationRuleSnapshot {
	t.Helper()
	var snapshot automationRuleSnapshot
	if err := db.Get(&snapshot, `SELECT id,created_at,updated_at,name,description,type,events,enabled,weight,execution_mode,rules FROM automation_rules WHERE id=$1`, id); err != nil {
		t.Fatalf("reading independent automation SQL snapshot: %v", err)
	}
	return snapshot
}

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
	legacyBefore := snapshotAutomationRule(t, db, legacyID)
	if legacyBefore.Description.Valid || legacyBefore.Enabled {
		t.Fatal("legacy fixture must have a NULL description and be disabled")
	}
	if _, err := e.ToggleRule(legacyID); err == nil {
		t.Fatal("invalid legacy automation enabled")
	} else if apiErr, ok := err.(envelope.Error); !ok || apiErr.ErrorType != envelope.InputError {
		t.Fatalf("invalid legacy automation failed outside validation: %v", err)
	}
	if !reflect.DeepEqual(legacyBefore, snapshotAutomationRule(t, db, legacyID)) {
		t.Fatal("rejected activation mutated the stored legacy rule")
	}
	if _, err := db.Exec(`UPDATE automation_rules SET enabled=true WHERE id=$1`, legacyID); err != nil {
		t.Fatal(err)
	}
	legacyBefore = snapshotAutomationRule(t, db, legacyID)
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
	if !reflect.DeepEqual(legacyBefore, snapshotAutomationRule(t, db, legacyID)) {
		t.Fatal("invalid legacy definition was automatically changed")
	}

}

func TestSecurityPostgresAutomationNullDescription(t *testing.T) {
	db := testutil.NewDB(t, "automation_null_description")
	defer db.Close()
	lo := logf.New(logf.Opts{})
	e, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []bool{false, true} {
		name := "valid"
		if invalid {
			name = "invalid"
		}
		t.Run(name, func(t *testing.T) {
			rule := validSecurityRule()
			if invalid {
				rule.Type = "SYNTHETIC_UNKNOWN"
			}
			var id int
			if err := db.Get(&id, `INSERT INTO automation_rules(name,type,rules,enabled) VALUES($1,$2,$3,true) RETURNING id`, rule.Name, rule.Type, rule.Rules); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := db.Exec(`DELETE FROM automation_rules WHERE id=$1`, id); err != nil {
					t.Error(err)
				}
				e.ReloadRules()
			})
			before := snapshotAutomationRule(t, db, id)
			if before.Description.Valid {
				t.Fatal("legacy fixture description must be NULL")
			}
			t.Run("get", func(t *testing.T) {
				got, err := e.GetRule(id)
				if err != nil {
					t.Fatal(err)
				}
				if got.ID != id || got.Description != "" || !got.Enabled || got.Type != rule.Type || !reflect.DeepEqual(got.Rules, before.Rules) {
					t.Fatal("single-rule read changed legacy metadata or definition")
				}
			})
			t.Run("list", func(t *testing.T) {
				got, err := e.GetAllRules([]byte(rule.Type))
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != 1 || got[0].ID != id || got[0].Description != "" || !got[0].Enabled || !reflect.DeepEqual(got[0].Rules, before.Rules) {
					t.Fatal("list read changed legacy metadata or definition")
				}
			})
			e.ReloadRules()
			wantCached := 1
			if invalid {
				wantCached = 0
			}
			if len(e.rules) != wantCached {
				t.Fatal("NULL description changed execution eligibility")
			}
			if !reflect.DeepEqual(before, snapshotAutomationRule(t, db, id)) {
				t.Fatal("reading or reloading mutated the stored legacy rule")
			}
			toggled, err := e.ToggleRule(id)
			if err != nil {
				if !reflect.DeepEqual(before, snapshotAutomationRule(t, db, id)) {
					t.Fatal("failed deactivation mutated the stored legacy rule")
				}
				t.Fatalf("deactivating legacy rule with NULL description: %v", err)
			}
			if toggled.Enabled || toggled.Description != "" || toggled.ID != id || toggled.Type != rule.Type || !reflect.DeepEqual(toggled.Rules, before.Rules) {
				t.Fatal("deactivation returned incorrect legacy rule")
			}
			after := snapshotAutomationRule(t, db, id)
			before.Enabled = false
			before.UpdatedAt = after.UpdatedAt // Toggle is allowed to update this timestamp.
			if !reflect.DeepEqual(before, after) || len(e.rules) != 0 {
				t.Fatal("deactivation changed the legacy definition or retained an executable rule")
			}
		})
	}
}
