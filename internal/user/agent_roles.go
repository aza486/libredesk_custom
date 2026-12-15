package user

import (
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Validate the whole requested set before either agent query can change rows.
// Row locks keep role names stable until the agent transaction is committed;
// the existing SQL joins must never silently discard an unknown subset.
func (u *Manager) validateAgentRoles(tx *sqlx.Tx, roles []string) error {
	var names []string
	if err := tx.Select(&names, `SELECT name FROM roles WHERE name = ANY($1::text[]) FOR SHARE`, pq.Array(roles)); err != nil {
		u.lo.Error("agent role validation failed", "operation", "read_roles")
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	found := make(map[string]bool, len(names))
	for _, name := range names {
		found[name] = true
	}
	for _, name := range roles {
		if !found[name] {
			return envelope.NewError(envelope.InputError, u.i18n.T("validation.invalidRole"), nil)
		}
	}
	return nil
}
