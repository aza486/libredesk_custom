package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/migrations"
	"github.com/abhinavxd/libredesk/internal/notification/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type assignmentHub struct {
	mu       sync.Mutex
	messages []wsmodels.BroadcastMessage
}

func (h *assignmentHub) BroadcastMessage(m wsmodels.BroadcastMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.messages = append(h.messages, m)
}
func assignmentFixture(t *testing.T, name string) (*sqlx.DB, *Dispatcher, *assignmentHub) {
	t.Helper()
	db := testutil.NewPersonalDB(t, name)
	db.MustExec(`INSERT INTO teams(id,name,conversation_assignment_type) VALUES(201,'Support','Manual'),(202,'Other','Manual');
 INSERT INTO team_members(team_id,user_id) VALUES(201,101),(201,102),(201,103),(201,104);
 INSERT INTO conversations(id,contact_id,inbox_id,status_id,subject) VALUES(201,105,102,101,'Assignment subject');`)
	lo := logf.New(logf.Opts{})
	m, err := NewUserNotificationManager(UserNotificationOpts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	hub := &assignmentHub{}
	return db, NewDispatcher(DispatcherOpts{InApp: m, WSHub: hub, Lo: &lo}), hub
}
func processAssignments(t *testing.T, d *Dispatcher) {
	t.Helper()
	if _, err := d.processAssignment(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func dueAssignments(db *sqlx.DB) {
	db.MustExec(`UPDATE assignment_notification_jobs SET due_at=clock_timestamp()-interval '1 second' WHERE NOT processed`)
}
func notificationCount(t *testing.T, db *sqlx.DB, want int) {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM user_notifications`); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Fatalf("notifications=%d want %d", n, want)
	}
}

func TestAssignmentDurableDelayAndRestart(t *testing.T) {
	db, d, hub := assignmentFixture(t, "assignment_delay")
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	processAssignments(t, d)
	notificationCount(t, db, 0)
	var remaining float64
	if err := db.Get(&remaining, `SELECT extract(epoch FROM due_at-clock_timestamp()) FROM assignment_notification_jobs`); err != nil {
		t.Fatal(err)
	}
	if remaining < 9 || remaining > 10 {
		t.Fatalf("deadline=%f", remaining)
	}
	// The replacement dispatcher has no memory of the original assignment.
	restarted := NewDispatcher(DispatcherOpts{InApp: d.inApp, WSHub: hub, Lo: d.lo})
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		worked, err := restarted.processAssignment(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if worked {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	notificationCount(t, db, 1)
	processAssignments(t, restarted)
	notificationCount(t, db, 1)
	if len(hub.messages) != 1 {
		t.Fatalf("websocket events=%d", len(hub.messages))
	}
	var event struct {
		Type string                  `json:"type"`
		Data models.UserNotification `json:"data"`
	}
	if err := json.Unmarshal(hub.messages[0].Data, &event); err != nil {
		t.Fatal(err)
	}
	if !event.Data.ConversationUUID.Valid || event.Data.IsRead {
		t.Fatal("missing link or unread state")
	}
	stats, err := d.inApp.GetStats(101)
	if err != nil || stats.UnreadCount != 1 {
		t.Fatalf("stats %+v %v", stats, err)
	}
}

func TestAssignmentCancellationAndNewGeneration(t *testing.T) {
	for _, scenario := range []string{"undo", "remove", "replace", "team-remove", "team-replace", "readd"} {
		t.Run(scenario, func(t *testing.T) {
			db, d, _ := assignmentFixture(t, "assignment_cancel_"+strings.ReplaceAll(scenario, "-", "_"))
			if strings.HasPrefix(scenario, "team") {
				db.MustExec(`UPDATE conversations SET assigned_team_id=201 WHERE id=201`)
				dueAssignments(db)
				if scenario == "team-remove" {
					db.MustExec(`UPDATE conversations SET assigned_team_id=NULL WHERE id=201`)
				} else {
					db.MustExec(`UPDATE conversations SET assigned_team_id=202 WHERE id=201`)
				}
			} else {
				db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
				dueAssignments(db)
				db.MustExec(`DELETE FROM conversation_assignees WHERE conversation_id=201 AND user_id=101`)
				if scenario == "readd" {
					db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
				}
				if scenario == "replace" {
					db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,102)`)
				}
			}
			processAssignments(t, d)
			notificationCount(t, db, 0)
			if scenario == "readd" {
				dueAssignments(db)
				processAssignments(t, d)
				notificationCount(t, db, 1)
			}
		})
	}
}

func TestAssignmentMultiTeamDeduplicationAndConcurrentWorkers(t *testing.T) {
	db, d, _ := assignmentFixture(t, "assignment_multi_team")
	tx := db.MustBegin()
	tx.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101),(201,102)`)
	tx.MustExec(`UPDATE conversations SET assigned_user_id=101,assigned_team_id=201 WHERE id=201`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`UPDATE users SET enabled=false WHERE id=103; UPDATE users SET deleted_at=now() WHERE id=104`)
	dueAssignments(db)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := d.processAssignment(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	notificationCount(t, db, 2)
	// Retaining A while adding B never queues A again (including the primary projection).
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101),(201,104) ON CONFLICT DO NOTHING; UPDATE users SET deleted_at=NULL WHERE id=104`)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 3)
	var ids []int
	if err := db.Select(&ids, `SELECT user_id FROM conversation_assignees WHERE conversation_id=201 ORDER BY user_id`); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 3 {
		t.Fatalf("assignees lost: %v", ids)
	}
}

func TestAssignmentCurrentAuthorizationAndRetry(t *testing.T) {
	db, d, _ := assignmentFixture(t, "assignment_acl")
	// Simulates a failing live authorizer: never consume jobs on ACL lookup errors.
	d.inApp.SetConversationAuthorizer(func(int, []string) ([]string, error) { return nil, errors.New("ACL unavailable") })
	db.MustExec(`UPDATE conversations SET assigned_team_id=201 WHERE id=201`)
	dueAssignments(db)
	if _, err := d.processAssignment(context.Background()); err == nil {
		t.Fatal("authorization failure swallowed")
	}
	notificationCount(t, db, 0)
	d.inApp.SetConversationAuthorizer(func(id int, uuids []string) ([]string, error) {
		if id == 102 {
			return uuids, nil
		}
		return []string{}, nil
	})
	processAssignments(t, d)
	notificationCount(t, db, 1)
	// Fetch and badges also re-check live permissions after revocation.
	d.inApp.SetConversationAuthorizer(func(int, []string) ([]string, error) { return []string{}, nil })
	rows, err := d.inApp.GetAll(102, 20, 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("revoked rows: %v %v", rows, err)
	}
	stats, err := d.inApp.GetStats(102)
	if err != nil || stats.TotalCount != 0 {
		t.Fatalf("revoked stats: %+v %v", stats, err)
	}
}

type assignmentMailSpy struct{ count int }

func (s *assignmentMailSpy) Send(Message) error { s.count++; return nil }
func (s *assignmentMailSpy) Name() string       { return ProviderEmail }
func TestAssignmentsAndNoteMentionsNeverEmailOtherTypesStillEmail(t *testing.T) {
	db, d, _ := assignmentFixture(t, "assignment_no_email")
	spy := &assignmentMailSpy{}
	d.outbound = NewService(map[string]Notifier{ProviderEmail: spy}, 1, 10, d.lo)
	d.emailEnabled = true
	n := Notification{RecipientIDs: []int{101}, Type: models.NotificationTypeAssignment, Title: "Assignment", Email: &EmailNotification{Recipients: []string{"test@example.test"}}, ConversationID: null.IntFrom(201)}
	d.Send(n)
	d.SendWithEmails(n, []EmailNotification{*n.Email})
	if len(d.outbound.messageChannel) != 0 {
		t.Fatal("assignment email queued")
	}
	var messageID int
	if err := db.Get(&messageID, `INSERT INTO conversation_messages(conversation_id,type,status,sender_id,sender_type,private,content,text_content,content_type) VALUES(201,'outgoing','sent',102,'agent',true,'Private note','Private note','html') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	n.Type = models.NotificationTypeMention
	n.MessageID = null.IntFrom(messageID)
	d.Send(n)
	d.SendWithEmails(n, []EmailNotification{*n.Email})
	if len(d.outbound.messageChannel) != 0 {
		t.Fatal("saved-note mention email queued")
	}
	rows, err := d.inApp.GetAll(101, 20, 0)
	if err != nil || len(rows) != 2 || !rows[0].MessageUUID.Valid || rows[0].ConversationUUID.String == "" {
		t.Fatal("in-app mentions or ticket links missing", rows, err)
	}
	stats, err := d.inApp.GetStats(101)
	if err != nil || stats.UnreadCount != 2 {
		t.Fatal("mention counter changed", stats, err)
	}
	if err := d.inApp.MarkAsRead(rows[0].ID, 101); err != nil {
		t.Fatal(err)
	}
	stats, err = d.inApp.GetStats(101)
	if err != nil || stats.UnreadCount != 1 {
		t.Fatal("mention read status changed", stats, err)
	}
	// Automation notifications reuse the mention enum without a saved-note ID.
	n.MessageID = null.Int{}
	d.Send(n)
	n.Type = models.NotificationTypeSLAWarning
	d.SendWithEmails(n, []EmailNotification{*n.Email})
	if len(d.outbound.messageChannel) != 2 {
		t.Fatal("independent automation/SLA email suppressed")
	}
	for len(d.outbound.messageChannel) > 0 {
		if err := d.outbound.SendSync(<-d.outbound.messageChannel); err != nil {
			t.Fatal(err)
		}
	}
	if spy.count != 2 {
		t.Fatal("other email delivery changed")
	}
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	dueAssignments(db)
	processAssignments(t, d)
	if len(d.outbound.messageChannel) != 0 {
		t.Fatal("delayed assignment email queued")
	}
}

func TestAssignmentRollbackMembershipAndPersonalInbox(t *testing.T) {
	db, d, _ := assignmentFixture(t, "assignment_membership")
	tx := db.MustBegin()
	tx.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.Get(&count, `SELECT count(*) FROM assignment_notification_jobs`); err != nil || count != 0 {
		t.Fatalf("rollback left jobs: %d %v", count, err)
	}
	db.MustExec(`UPDATE conversations SET assigned_team_id=201,inbox_id=101,custom_attributes='{"access_mode":"personal","visible_users":[101,102]}' WHERE id=201;
 DELETE FROM team_members WHERE team_id=201 AND user_id=102;`)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 1)
	var title string
	if err := db.Get(&title, `SELECT title FROM user_notifications WHERE user_id=101`); err != nil || !strings.Contains(title, "team Support") {
		t.Fatalf("team title %q %v", title, err)
	}
	db.MustExec(`UPDATE conversations SET assigned_team_id=NULL WHERE id=201`)
	db.MustExec(`UPDATE conversations SET assigned_team_id=201 WHERE id=201`)
	processAssignments(t, d)
	notificationCount(t, db, 1)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 2)
}

func TestAssignmentWritesAndWorkerSerialize(t *testing.T) {
	db, d, _ := assignmentFixture(t, "assignment_writer_lock")
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	dueAssignments(db)
	tx := db.MustBegin()
	tx.MustExec(`SELECT id FROM conversations WHERE id=201 FOR UPDATE`)
	tx.MustExec(`DELETE FROM conversation_assignees WHERE conversation_id=201`)
	// A second process must skip the in-flight assignment edit entirely.
	worked, err := d.processAssignment(context.Background())
	if err != nil || worked {
		t.Fatalf("worker entered locked assignment: %v %v", worked, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	processAssignments(t, d)
	notificationCount(t, db, 0)
	// Removing and readding even within one transaction starts a new deadline.
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 1)
	tx = db.MustBegin()
	tx.MustExec(`SELECT id FROM conversations WHERE id=201 FOR UPDATE`)
	tx.MustExec(`DELETE FROM conversation_assignees WHERE conversation_id=201`)
	tx.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	processAssignments(t, d)
	notificationCount(t, db, 1)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 2)
}

func TestAssignmentSeparateRequestsCoalescePendingTeamAndUser(t *testing.T) {
	db, d, _ := assignmentFixture(t, "assignment_overlap")
	// The existing create-ticket flow sets team, then user in separate commits.
	db.MustExec(`UPDATE conversations SET assigned_team_id=201 WHERE id=201`)
	dueAssignments(db)
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	processAssignments(t, d)
	notificationCount(t, db, 4)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 4)
	// A later, independent personal re-assignment still has its own deadline.
	db.MustExec(`DELETE FROM conversation_assignees WHERE conversation_id=201 AND user_id=101`)
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101)`)
	processAssignments(t, d)
	notificationCount(t, db, 4)
	dueAssignments(db)
	processAssignments(t, d)
	notificationCount(t, db, 5)
}

func TestAssignmentMigrationDoesNotNotifyHistoricalAssignments(t *testing.T) {
	db := testutil.NewDB(t, "assignment_migration")
	if err := migrations.V2_9_0(db, nil, nil); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO users(id,type,email,first_name) VALUES(101,'agent','old@example.test','Old'),(102,'agent','new@example.test','New'),(105,'contact','contact@example.test','Contact');
 INSERT INTO inboxes(id,name,channel) VALUES(102,'Public','email');
 INSERT INTO conversations(id,contact_id,inbox_id,status_id,assigned_user_id) SELECT 201,105,102,min(id),101 FROM conversation_statuses;
 INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,101);`)
	if err := migrations.V2_27_0(db, nil, nil); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`UPDATE conversations SET subject='Unrelated update' WHERE id=201`)
	var count int
	if err := db.Get(&count, `SELECT count(*) FROM assignment_notification_jobs`); err != nil || count != 0 {
		t.Fatalf("historical notifications queued: %d %v", count, err)
	}
	db.MustExec(`INSERT INTO conversation_assignees(conversation_id,user_id) VALUES(201,102)`)
	if err := db.Get(&count, `SELECT count(*) FROM assignment_notification_jobs`); err != nil || count != 1 {
		t.Fatalf("new edge not queued: %d %v", count, err)
	}
}
