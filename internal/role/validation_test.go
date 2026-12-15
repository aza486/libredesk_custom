package role

import (
	"github.com/abhinavxd/libredesk/internal/role/models"
	"testing"
)

func TestRoleValidationRejectsWholePermissionSetBeforeWrite(t *testing.T) {
	m := &Manager{}
	for _, permissions := range [][]string{{"SYNTHETIC_UNKNOWN"}, {"conversations:read", "SYNTHETIC_UNKNOWN"}} {
		if _, err := m.filterValidPermissions(permissions); err == nil {
			t.Fatal("partial permission set accepted")
		}
		if _, err := m.Create(models.Role{Name: "Synthetic", Permissions: permissions}); err == nil {
			t.Fatal("invalid create accepted")
		}
		if _, err := m.Update(42, models.Role{Name: "Synthetic", Permissions: permissions}); err == nil {
			t.Fatal("invalid update accepted")
		}
	}
	if _, err := m.Create(models.Role{Name: " ", Permissions: []string{"conversations:read"}}); err == nil {
		t.Fatal("blank name accepted")
	}
	if _, err := m.filterValidPermissions([]string{"conversations:read", "messages:read"}); err != nil {
		t.Fatal("valid permissions rejected")
	}
}
