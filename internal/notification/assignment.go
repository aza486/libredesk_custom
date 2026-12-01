package notifier

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/abhinavxd/libredesk/internal/notification/models"
	"github.com/volatiletech/null/v9"
)

// RunAssignmentNotifications resumes persisted work after restart. The ticker
// only wakes the worker; PostgreSQL owns deadlines and delivery deduplication.
func (d *Dispatcher) RunAssignmentNotifications(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		for i := 0; i < 100; i++ {
			worked, err := d.processAssignment(ctx)
			if err != nil {
				d.lo.Error("processing assignment notification", "error", err)
				break
			}
			if !worked {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// processAssignment serializes with assignment writers using the same
// conversation row lock, then locks pending jobs. Creation and delivery receipts
// commit together. Multiple workers/containers cannot create duplicate rows.
func (d *Dispatcher) processAssignment(ctx context.Context) (bool, error) {
	m := d.inApp
	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var conv struct {
		ID        int         `db:"id"`
		UUID      string      `db:"uuid"`
		Reference string      `db:"reference_number"`
		Subject   null.String `db:"subject"`
	}
	err = tx.GetContext(ctx, &conv, `SELECT c.id,c.uuid::text,c.reference_number,c.subject FROM conversations c
 WHERE EXISTS(SELECT 1 FROM assignment_notification_jobs j WHERE j.conversation_id=c.id AND NOT j.processed AND j.due_at<=clock_timestamp())
 ORDER BY c.id LIMIT 1 FOR UPDATE OF c SKIP LOCKED`)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var jobs []struct {
		Source string `db:"source_type"`
		ID     int    `db:"source_id"`
		Event  int64  `db:"event_id"`
	}
	if err := tx.SelectContext(ctx, &jobs, `SELECT source_type,source_id,event_id FROM assignment_notification_jobs WHERE conversation_id=$1 AND NOT processed AND due_at<=clock_timestamp() ORDER BY source_type DESC,source_id FOR UPDATE`, conv.ID); err != nil {
		return false, err
	}
	notifications := []models.UserNotification{}
	// A user personally assigned and present in a team receives one notification
	// per assignment transaction, including when processing spans worker batches.
	for _, job := range jobs {
		recipients := []int{}
		title := m.i18n.Ts("notification.conversationAssigned", "referenceNumber", conv.Reference)
		if job.Source == "user" {
			err = tx.SelectContext(ctx, &recipients, `SELECT u.id FROM users u JOIN conversations c ON c.id=$1 WHERE u.id=$2 AND u.type='agent' AND u.enabled AND u.deleted_at IS NULL AND (c.assigned_user_id=u.id OR EXISTS(SELECT 1 FROM conversation_assignees ca WHERE ca.conversation_id=c.id AND ca.user_id=u.id)) FOR SHARE OF u`, conv.ID, job.ID)
		} else {
			var name string
			err = tx.GetContext(ctx, &name, `SELECT t.name FROM teams t JOIN conversations c ON c.assigned_team_id=t.id WHERE c.id=$1 AND t.id=$2`, conv.ID, job.ID)
			if errors.Is(err, sql.ErrNoRows) {
				err = nil
			} else if err == nil {
				title = m.i18n.Ts("notification.teamAssigned", "team", name, "referenceNumber", conv.Reference)
				err = tx.SelectContext(ctx, &recipients, `SELECT u.id FROM team_members tm JOIN users u ON u.id=tm.user_id WHERE tm.team_id=$1 AND u.type='agent' AND u.enabled AND u.deleted_at IS NULL ORDER BY u.id FOR SHARE OF tm,u`, job.ID)
			}
		}
		if err != nil {
			return false, err
		}
		for _, userID := range recipients {
			allowed, err := m.CanReceiveConversation(userID, conv.ID)
			if err != nil {
				return false, err
			}
			if !allowed {
				continue
			}
			result, err := tx.ExecContext(ctx, `INSERT INTO assignment_notification_deliveries(conversation_id,event_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, conv.ID, job.Event, userID)
			if err != nil {
				return false, err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return false, err
			}
			if count == 0 {
				continue
			}
			// Ticket creation and interactive team/user selection can use separate
			// transactions. Coalesce overlapping pending sources for this recipient as
			// well, including a source whose own deadline has not expired yet. The
			// notification being created always belongs to an already due, valid source.
			if _, err := tx.ExecContext(ctx, `INSERT INTO assignment_notification_deliveries(conversation_id,event_id,user_id)
 SELECT DISTINCT j.conversation_id,j.event_id,$2::bigint FROM assignment_notification_jobs j
 JOIN conversations c ON c.id=j.conversation_id
 WHERE j.conversation_id=$1 AND NOT j.processed AND (
 (j.source_type='user' AND j.source_id=$2 AND (c.assigned_user_id=$2 OR EXISTS(SELECT 1 FROM conversation_assignees ca WHERE ca.conversation_id=c.id AND ca.user_id=$2)))
 OR (j.source_type='team' AND j.source_id=c.assigned_team_id AND EXISTS(SELECT 1 FROM team_members tm WHERE tm.team_id=j.source_id AND tm.user_id=$2)))
 ON CONFLICT DO NOTHING`, conv.ID, userID); err != nil {
				return false, err
			}
			// A delivered mention already announces this assignment. Keep the durable
			// job/deadline/cancellation and receipts, but avoid a second notification.
			var mentioned bool
			if err := tx.GetContext(ctx, &mentioned, `SELECT EXISTS(
 SELECT 1 FROM conversation_assignees ca
 JOIN conversation_mentions cm ON cm.conversation_id=ca.conversation_id AND cm.mentioned_user_id=ca.user_id
 JOIN user_notifications n ON n.message_id=cm.message_id AND n.user_id=ca.user_id AND n.notification_type='mention'
 WHERE ca.conversation_id=$1 AND ca.user_id=$2 AND cm.created_at>=ca.created_at AND n.created_at>=ca.created_at)`, conv.ID, userID); err != nil {
				return false, err
			}
			if mentioned {
				continue
			}
			var n models.UserNotification
			if err := tx.GetContext(ctx, &n, `INSERT INTO user_notifications(user_id,notification_type,title,body,conversation_id,meta) VALUES($1,'assignment',$2,$3,$4,'{}') RETURNING id,created_at,updated_at,user_id,notification_type,title,body,is_read,conversation_id,message_id,actor_id,meta`, userID, title, conv.Subject, conv.ID); err != nil {
				return false, err
			}
			n.ConversationUUID = null.StringFrom(conv.UUID)
			notifications = append(notifications, n)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE assignment_notification_jobs SET processed=true WHERE conversation_id=$1 AND source_type=$2 AND source_id=$3`, conv.ID, job.Source, job.ID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	for _, n := range notifications {
		// Recheck after releasing the lock before exposing the preview over WS.
		if d.canReceive(n.UserID, Notification{ConversationID: null.IntFrom(conv.ID)}) {
			d.broadcastNotification([]int{n.UserID}, n)
		}
	}
	return true, nil
}
