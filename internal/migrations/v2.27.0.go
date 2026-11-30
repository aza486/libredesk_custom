package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_27_0 captures assignment edges in the assignment transaction. Existing
// assignments are deliberately not backfilled: upgrades must not notify history.
func V2_27_0(db *sqlx.DB, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
 CREATE TABLE assignment_notification_jobs (
 conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
 source_type TEXT NOT NULL CHECK(source_type IN ('user','team')),
 source_id BIGINT NOT NULL,
 event_id BIGINT NOT NULL DEFAULT txid_current(),
 due_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()+INTERVAL '10 seconds',
 processed BOOLEAN NOT NULL DEFAULT false,
 PRIMARY KEY(conversation_id,source_type,source_id)
 );
 CREATE INDEX assignment_notification_jobs_due ON assignment_notification_jobs(due_at) WHERE NOT processed;
 CREATE TABLE assignment_notification_deliveries (
 conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
 event_id BIGINT NOT NULL,
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 PRIMARY KEY(conversation_id,event_id,user_id)
 );
 CREATE FUNCTION capture_assignment_notification() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 IF TG_TABLE_NAME='conversation_assignees' THEN
   IF TG_OP='DELETE' THEN
     DELETE FROM assignment_notification_jobs WHERE conversation_id=OLD.conversation_id AND source_type='user' AND source_id=OLD.user_id;
   ELSE
     INSERT INTO assignment_notification_jobs(conversation_id,source_type,source_id) VALUES(NEW.conversation_id,'user',NEW.user_id) ON CONFLICT DO NOTHING;
   END IF;
 ELSE
   IF TG_OP='UPDATE' THEN
     IF OLD.assigned_team_id IS DISTINCT FROM NEW.assigned_team_id THEN
       DELETE FROM assignment_notification_jobs WHERE conversation_id=NEW.id AND source_type='team';
     END IF;
     IF OLD.assigned_user_id IS DISTINCT FROM NEW.assigned_user_id THEN
       DELETE FROM assignment_notification_jobs WHERE conversation_id=NEW.id AND source_type='user' AND source_id=OLD.assigned_user_id AND NOT EXISTS(SELECT 1 FROM conversation_assignees WHERE conversation_id=NEW.id AND user_id=OLD.assigned_user_id);
     END IF;
   END IF;
   IF TG_OP='INSERT' OR OLD.assigned_team_id IS DISTINCT FROM NEW.assigned_team_id THEN
     IF NEW.assigned_team_id IS NOT NULL THEN
       INSERT INTO assignment_notification_jobs(conversation_id,source_type,source_id) VALUES(NEW.id,'team',NEW.assigned_team_id) ON CONFLICT DO NOTHING;
     END IF;
   END IF;
   IF TG_OP='INSERT' OR OLD.assigned_user_id IS DISTINCT FROM NEW.assigned_user_id THEN
     IF NEW.assigned_user_id IS NOT NULL THEN
       INSERT INTO assignment_notification_jobs(conversation_id,source_type,source_id) VALUES(NEW.id,'user',NEW.assigned_user_id) ON CONFLICT DO NOTHING;
     END IF;
   END IF;
 END IF;
 RETURN NULL;
 END $$;
 CREATE CONSTRAINT TRIGGER capture_assignment_notification AFTER INSERT OR DELETE ON conversation_assignees DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION capture_assignment_notification();
 CREATE CONSTRAINT TRIGGER capture_assignment_notification AFTER INSERT OR UPDATE ON conversations DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION capture_assignment_notification();
 `)
	if err != nil {
		return err
	}
	return tx.Commit()
}
