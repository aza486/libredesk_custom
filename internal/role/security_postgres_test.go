package role

import (
	"reflect"
	"testing"

	"github.com/abhinavxd/libredesk/internal/role/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestSecurityPostgresRoleWritesAreAtomic(t *testing.T) {
	db := testutil.NewDB(t, "role_security")
	defer db.Close()
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() []models.Role {
		rows, err := m.GetAll()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := snapshot()
	for _, r := range []models.Role{{Name: "", Permissions: []string{"conversations:read"}}, {Name: "Synthetic", Permissions: []string{"conversations:read", "SYNTHETIC_UNKNOWN"}}, {Name: "Synthetic", Permissions: []string{"SYNTHETIC_UNKNOWN"}}} {
		if _, err := m.Create(r); err == nil {
			t.Fatal("invalid role accepted")
		}
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("rejected request changed database")
		}
	}
	a, err := m.Create(models.Role{Name: "Synthetic A", Permissions: []string{"conversations:read"}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create(models.Role{Name: "Synthetic B", Permissions: []string{"messages:read"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []models.Role{{Name: a.Name, Permissions: []string{"messages:read", "SYNTHETIC_UNKNOWN"}}, {Name: b.Name, Permissions: []string{"messages:read"}}} {
		if _, err := m.Update(a.ID, r); err == nil {
			t.Fatal("invalid update accepted")
		}
		saved, err := m.Get(a.ID)
		if err != nil || !reflect.DeepEqual(saved, a) {
			t.Fatal("rejected update changed role or permissions")
		}
	}
}
