package user

import (
	"github.com/abhinavxd/libredesk/internal/envelope"
)

// EmployeeFavorites always validates the live owner, including for existing sessions.
// Individual idempotent operations avoid overwriting another device's full list.
func (u *Manager) EmployeeFavorites(owner, employee int, add *bool) ([]int, error) {
	tx, err := u.db.Beginx()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Lock both participants in ID order to avoid reciprocal-favorite deadlocks.
	target := 0
	if add != nil && *add {
		target = employee
	}
	active := []int{}
	if err = tx.Select(&active, `SELECT id FROM users WHERE (id=$1 OR id=$2) AND type='agent' AND enabled AND deleted_at IS NULL ORDER BY id FOR UPDATE`, owner, target); err != nil {
		return nil, err
	}
	ownerOK, targetOK := false, false
	for _, id := range active {
		if id == owner {
			ownerOK = true
		}
		if id == target {
			targetOK = true
		}
	}
	if !ownerOK {
		return nil, envelope.NewError(envelope.PermissionError, "Permission denied", nil)
	}
	if target != 0 && !targetOK {
		return nil, envelope.NewError(envelope.InputError, "Employee unavailable", nil)
	}

	if add != nil {
		if *add {
			_, err = tx.Exec(`INSERT INTO employee_favorites(owner_id,employee_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, owner, employee)
		} else {
			_, err = tx.Exec(`DELETE FROM employee_favorites WHERE owner_id=$1 AND employee_id=$2`, owner, employee)
		}
		if err != nil {
			return nil, err
		}
	}
	ids := []int{}
	if err = tx.Select(&ids, `SELECT f.employee_id FROM employee_favorites f JOIN users u ON u.id=f.employee_id WHERE f.owner_id=$1 AND u.type='agent' AND u.enabled AND u.deleted_at IS NULL ORDER BY f.employee_id`, owner); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}
