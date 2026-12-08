package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_29_0 adds the optional automatic AI intake setting to existing and new inboxes.
func V2_29_0(db *sqlx.DB, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
	_, err := db.Exec(`ALTER TABLE inboxes ADD COLUMN IF NOT EXISTS ai_processing_enabled BOOLEAN NOT NULL DEFAULT TRUE`)
	return err
}
