package user

import (
	"errors"
	"reflect"
	"testing"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

// Practical SQL/locking/CTE check for the existing disposable PostgreSQL CI
// harness. Not executed on Raptor; no new DSN, role, migration or skip rule.
func TestAgentRolesPostgresContract(t *testing.T) {
	db := testutil.NewDB(t, "agent_role_security")
	db.MustExec(`INSERT INTO roles(name,permissions) VALUES ('SYNTHETIC_ROLE_ONE','{}'),('SYNTHETIC_ROLE_TWO','{}')`)
	lo := logf.New(logf.Opts{})
	m, err := New(testutil.NewI18n(t), Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	created, err := m.CreateAgent("Original", "", "synthetic-roles@example.test", []string{"SYNTHETIC_ROLE_ONE"})
	if err != nil {
		t.Fatal("valid create failed")
	}
	multiple, err := m.CreateAgent("Multiple", "", "synthetic-multiple@example.test", []string{"SYNTHETIC_ROLE_ONE", "SYNTHETIC_ROLE_TWO"})
	if err != nil || len(multiple.Roles) != 2 {
		t.Fatal("valid multiple-role create failed")
	}
	for _, roles := range [][]string{nil, {}, {"SYNTHETIC_MISSING_ROLE"}, {"SYNTHETIC_ROLE_ONE", "SYNTHETIC_MISSING_ROLE"}} {
		var before, after int
		if err := db.Get(&before, `SELECT count(*) FROM users`); err != nil {
			t.Fatal(err)
		}
		_, err := m.CreateAgent("Rejected", "", "synthetic-rejected@example.test", roles)
		var apiErr envelope.Error
		if !errors.As(err, &apiErr) || apiErr.Code != 400 {
			t.Fatal("invalid create roles accepted")
		}
		if err := db.Get(&after, `SELECT count(*) FROM users`); err != nil || after != before {
			t.Fatal("rejected create left an orphan user")
		}
		if err := m.UpdateAgent(created.ID, "Rejected", "", "synthetic-changed@example.test", roles, false, "", ""); !errors.As(err, &apiErr) || apiErr.Code != 400 {
			t.Fatal("invalid update roles accepted")
		}
		stored, err := m.GetAgent(created.ID, "")
		if err != nil || stored.FirstName != "Original" || !reflect.DeepEqual([]string(stored.Roles), []string{"SYNTHETIC_ROLE_ONE"}) {
			t.Fatal("rejected update changed fields or roles")
		}
	}
	for _, roles := range [][]string{{"SYNTHETIC_ROLE_ONE", "SYNTHETIC_ROLE_TWO"}, {"SYNTHETIC_ROLE_TWO"}} {
		if err := m.UpdateAgent(created.ID, "Updated", "", "synthetic-roles@example.test", roles, true, "", ""); err != nil {
			t.Fatal("valid role update failed")
		}
		stored, err := m.GetAgent(created.ID, "")
		if err != nil || len(stored.Roles) != len(roles) {
			t.Fatal("valid update lost roles")
		}
		for _, role := range roles {
			found := false
			for _, actual := range stored.Roles {
				found = found || actual == role
			}
			if !found {
				t.Fatal("valid updated role missing")
			}
		}
	}
}
