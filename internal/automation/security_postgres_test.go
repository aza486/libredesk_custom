package automation

import (
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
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
	if _, err := e.UpdateRule(98765432, validSecurityRule()); err == nil {
		t.Fatal("missing update accepted")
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

}
