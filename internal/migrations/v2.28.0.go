package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_28_0 adds account-scoped employee favorites. Legacy browser data has no owner.
func V2_28_0(db *sqlx.DB, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
	_, err := db.Exec(`CREATE TABLE employee_favorites (
 owner_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 employee_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 PRIMARY KEY(owner_id,employee_id)
 );
 CREATE INDEX employee_favorites_employee ON employee_favorites(employee_id);
 CREATE FUNCTION remove_inactive_employee_favorites() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 IF NEW.deleted_at IS NOT NULL OR NOT NEW.enabled OR NEW.type <> 'agent' THEN
 DELETE FROM employee_favorites WHERE owner_id=NEW.id OR employee_id=NEW.id;
 END IF;
 RETURN NEW;
 END $$;
 CREATE TRIGGER remove_inactive_employee_favorites AFTER UPDATE OF deleted_at,enabled,type ON users
 FOR EACH ROW EXECUTE FUNCTION remove_inactive_employee_favorites();`)
	return err
}
