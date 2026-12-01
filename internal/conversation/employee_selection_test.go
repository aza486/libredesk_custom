package conversation

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/authz"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
)

func employeeSelectionFixture(t *testing.T, name string) *Manager {
	t.Helper()
	m := routingFixture(t, name)
	m.db.MustExec(`INSERT INTO roles(name,permissions) VALUES('Bulk readers',ARRAY['conversations:read','conversations:read_assigned','conversations:update_user_assignee','conversations:write','messages:write']);
 INSERT INTO users(id,type,email,first_name,last_name) SELECT n,'agent','employee'||n||'@example.test','Employee',n::text FROM generate_series(300,329) n;
 INSERT INTO user_roles(user_id,role_id) SELECT u.id,r.id FROM users u CROSS JOIN roles r WHERE r.name='Bulk readers' AND u.type='agent';
 INSERT INTO users(id,type,email,first_name,last_name,enabled,deleted_at) VALUES(400,'agent','disabled@example.test','Disabled','',false,NULL),(401,'agent','deleted@example.test','Deleted','',true,now()),(402,'agent','unprivileged@example.test','No permissions','',true,NULL),(403,'ai_assistant',NULL,'AI','',true,NULL);
 INSERT INTO user_roles(user_id,role_id) SELECT 104,id FROM roles WHERE name='Admin';`)
	users, err := user.New(m.i18n, user.Opts{DB: m.db, Lo: m.lo})
	if err != nil {
		t.Fatal(err)
	}
	m.userStore = users
	notifications, err := notifier.NewUserNotificationManager(notifier.UserNotificationOpts{DB: m.db, Lo: m.lo, I18n: m.i18n})
	if err != nil {
		t.Fatal(err)
	}
	notifications.SetConversationAuthorizer(m.FilterAuthorizedListUUIDs)
	m.dispatcher = notifier.NewDispatcher(notifier.DispatcherOpts{InApp: notifications, Lo: m.lo, WSHub: m.wsHub})
	return m
}
func selectionTicket(t *testing.T, m *Manager, attrs string, inbox int, customer bool) string {
	t.Helper()
	var uuid string
	if err := m.db.Get(&uuid, `INSERT INTO conversations(contact_id,inbox_id,status_id,subject,custom_attributes) VALUES(105,$1,101,'Batch test',$2) RETURNING uuid`, inbox, attrs); err != nil {
		t.Fatal(err)
	}
	if customer {
		m.db.MustExec(`INSERT INTO conversation_tags(conversation_id,tag_id) SELECT id,13 FROM conversations WHERE uuid=$1`, uuid)
	}
	return uuid
}
func selectionIDs(t *testing.T, m *Manager, uuid, purpose string) []int {
	t.Helper()
	employees, err := m.ConversationEmployees(uuid, purpose, 104)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int{}
	for _, u := range employees {
		ids = append(ids, u.ID)
	}
	slices.Sort(ids)
	return ids
}
func assertAssignmentIDs(t *testing.T, m *Manager, uuid string, want []int) models.Conversation {
	t.Helper()
	conv, err := m.GetConversation(0, uuid, "")
	if err != nil {
		t.Fatal(err)
	}
	got := []int{}
	for _, id := range conv.AssignedUserIDs {
		got = append(got, int(id))
	}
	ordered := append([]int{}, want...)
	slices.Sort(ordered)
	slices.Sort(got)
	if !slices.Equal(got, ordered) {
		t.Fatalf("assignees=%v want %v", got, ordered)
	}
	if len(want) > 0 && conv.AssignedUserID.Int != want[0] {
		t.Fatal("legacy primary projection lost")
	}
	return conv
}
func TestBulkAssignmentScopesUndoRevocation(t *testing.T) {
	m := employeeSelectionFixture(t, "bulk_scope_undo")
	actor, _ := m.userStore.GetAgent(104, "")
	for _, tc := range []struct {
		name, attrs string
		inbox       int
		customer    bool
	}{
		{"ordinary", `{}`, 102, false},
		{"internal", `{"private":true,"internal":true,"creator_id":104,"visible_users":[104,301]}`, 102, false},
		{"personal", `{"access_mode":"personal","owner_user_id":101,"visible_users":[101,301],"visibility_managers":[101]}`, 101, false},
		{"customer redistributed", `{"customer_visibility":true,"visible_users":[103,301],"visibility_managers":[103]}`, 102, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uuid := selectionTicket(t, m, tc.attrs, tc.inbox, tc.customer)
			// Ordinary existing assignments and explicit shares must survive undo.
			if err := m.SetConversationUserAssignees(uuid, []int{101}, actor); err != nil {
				t.Fatal(err)
			}
			all := selectionIDs(t, m, uuid, "assignment")
			// Customer without a team starts externally routed through user 101.
			if len(all) < 30 {
				t.Fatalf("batch truncated: %d", len(all))
			}
			for _, bad := range []int{105, 400, 401, 402, 403} {
				if slices.Contains(all, bad) {
					t.Fatalf("ineligible %d", bad)
				}
			}
			if err := m.SetBulkConversationUserAssignees(uuid, append(all, 300), actor, []int{101}); err != nil {
				t.Fatal(err)
			}
			conv := assertAssignmentIDs(t, m, uuid, all)
			reader, _ := m.userStore.GetAgent(300, "")
			if !authz.CanReadConversation(reader, conv) {
				t.Fatal("new assignee cannot read")
			}
			// A duplicate request against its original baseline cannot overwrite new state.
			if err := m.SetBulkConversationUserAssignees(uuid, all, actor, []int{101}); err == nil {
				t.Fatal("stale baseline accepted")
			}
			if err := m.SetBulkConversationUserAssignees(uuid, all, actor, all); err != nil {
				t.Fatal("idempotent retry", err)
			}
			less := slices.DeleteFunc(append([]int{}, all...), func(id int) bool { return id == 300 })
			if err := m.SetConversationUserAssignees(uuid, less, actor, all); err != nil {
				t.Fatal(err)
			}
			conv = assertAssignmentIDs(t, m, uuid, less)
			if authz.CanReadConversation(reader, conv) {
				t.Fatal("assignment-only access retained")
			}
			// Pre-existing independent explicit share remains valid.
			shared, _ := m.userStore.GetAgent(301, "")
			if tc.name != "ordinary" && !authz.CanReadConversation(shared, conv) {
				t.Fatal("explicit share removed")
			}
			if err := m.SetConversationUserAssignees(uuid, []int{101}, actor, less); err != nil {
				t.Fatal(err)
			}
			conv = assertAssignmentIDs(t, m, uuid, []int{101})
			if tc.name != "ordinary" && !authz.CanReadConversation(shared, conv) {
				t.Fatal("undo removed an independent explicit share")
			}
			var attrs map[string]any
			json.Unmarshal(conv.CustomAttributes, &attrs)
			if len(attributeUserIDs(attrs[assignmentVisibilityKey])) != 0 {
				t.Fatal("undo left derived grants")
			}
			var jobs int
			m.db.Get(&jobs, `SELECT count(*) FROM assignment_notification_jobs WHERE conversation_id=$1 AND source_type='user' AND source_id<>101`, conv.ID)
			if jobs != 0 {
				t.Fatal("undo left pending notifications", jobs)
			}
			if conv.InboxID != tc.inbox || conv.AssignedTeamID.Valid {
				t.Fatal("routing changed")
			}
		})
	}
}
func TestBulkCustomerSupportScopePreservesRoutingAndServiceTags(t *testing.T) {
	m := employeeSelectionFixture(t, "bulk_support_scope")
	actor, _ := m.userStore.GetAgent(104, "")
	uuid := selectionTicket(t, m, `{"customer_visibility":true,"visible_users":[103]}`, 102, true)
	m.db.MustExec(`INSERT INTO team_members(team_id,user_id) SELECT 201,n FROM generate_series(300,329)n`)
	m.db.MustExec(`INSERT INTO conversation_tags(conversation_id,tag_id) SELECT id,14 FROM conversations WHERE uuid=$1`, uuid)
	for _, team := range []int{0, 201, 202} {
		m.db.MustExec(`UPDATE conversations SET assigned_team_id=NULLIF($2,0) WHERE uuid=$1`, uuid, team)
		before, _ := m.GetConversation(0, uuid, "")
		ids := selectionIDs(t, m, uuid, "assignment")
		if team == 0 || team == 201 {
			if slices.Contains(ids, 101) || (team == 0 && slices.Contains(ids, 106)) {
				t.Fatal("batch would leave support", ids)
			}
		}
		baseline := []int{}
		for _, id := range before.AssignedUserIDs {
			baseline = append(baseline, int(id))
		}
		if err := m.SetBulkConversationUserAssignees(uuid, ids, actor, baseline); err != nil {
			t.Fatal(err)
		}
		after := assertAssignmentIDs(t, m, uuid, ids)
		if before.AssignedTeamID != after.AssignedTeamID || before.CustomerRedistributed != after.CustomerRedistributed || before.InboxID != after.InboxID || string(before.Tags.JSON) != string(after.Tags.JSON) {
			t.Fatal("batch altered customer/service routing")
		}
	}
	// A stale selection cannot silently clear the support team.
	if err := m.UpdateConversationTeamAssignee(uuid, 201, actor); err != nil {
		t.Fatal(err)
	}
	conv, _ := m.GetConversation(0, uuid, "")
	previous := []int{}
	for _, id := range conv.AssignedUserIDs {
		previous = append(previous, int(id))
	}
	if err := m.SetBulkConversationUserAssignees(uuid, append(previous, 107), actor, previous); err == nil {
		t.Fatal("invalid routing transition accepted")
	}
}
func TestBulkConcurrentCompareAndSetAndNewEmployees(t *testing.T) {
	m := employeeSelectionFixture(t, "bulk_concurrent")
	actor, _ := m.userStore.GetAgent(104, "")
	uuid := selectionTicket(t, m, `{}`, 102, false)
	all := selectionIDs(t, m, uuid, "assignment")
	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for _, ids := range [][]int{all, {300}} {
		wg.Add(1)
		go func(ids []int) {
			defer wg.Done()
			errors <- m.SetBulkConversationUserAssignees(uuid, ids, actor, []int{})
		}(ids)
	}
	wg.Wait()
	close(errors)
	success := 0
	for err := range errors {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("parallel edits overwrote each other", success)
	}
	conv, _ := m.GetConversation(0, uuid, "")
	m.db.MustExec(`INSERT INTO users(id,type,email,first_name,last_name) VALUES(500,'agent','new@example.test','New','Employee'); INSERT INTO user_roles(user_id,role_id) SELECT 500,id FROM roles WHERE name='Bulk readers'`)
	next, _ := m.GetConversation(0, uuid, "")
	if !slices.Equal(conv.AssignedUserIDs, next.AssignedUserIDs) || slices.Contains(next.AssignedUserIDs, int64(500)) {
		t.Fatal("new employee automatically assigned")
	}
	// Revalidate identities instead of trusting a stale menu snapshot.
	m.db.MustExec(`UPDATE users SET enabled=false WHERE id=329`)
	baseline := []int{}
	for _, id := range conv.AssignedUserIDs {
		baseline = append(baseline, int(id))
	}
	if err := m.SetBulkConversationUserAssignees(uuid, all, actor, baseline); err == nil {
		t.Fatal("disabled employee accepted")
	}
}
func TestBulkAssignmentOpenedTicketRevocation(t *testing.T) {
	m := employeeSelectionFixture(t, "bulk_open_revocation")
	actor, _ := m.userStore.GetAgent(104, "")
	for _, tc := range []struct {
		attrs    string
		customer bool
	}{
		{`{}`, false},
		{`{"private":true,"internal":true,"creator_id":104,"visible_users":[104]}`, false},
		{`{"access_mode":"personal","visible_users":[101]}`, false},
		{`{"customer_visibility":true,"visible_users":[103]}`, true},
	} {
		uuid := selectionTicket(t, m, tc.attrs, 102, tc.customer)
		if tc.customer {
			m.db.MustExec(`UPDATE conversations SET assigned_team_id=202 WHERE uuid=$1`, uuid)
		}
		if err := m.SetBulkConversationUserAssignees(uuid, []int{300, 301}, actor, []int{}); err != nil {
			t.Fatal(err)
		}
		client := &ws.Client{ID: 300, Hub: m.wsHub, Send: make(chan wsmodels.WSMessage, 100)}
		m.wsHub.AddClient(client)
		m.wsHub.SubscribeListReplace(client, []string{uuid})
		if err := m.SetConversationUserAssignees(uuid, []int{301}, actor, []int{300, 301}); err != nil {
			t.Fatal(err)
		}
		found := false
		for len(client.Send) > 0 {
			event := <-client.Send
			var message struct {
				Data map[string]any `json:"data"`
			}
			json.Unmarshal(event.Data, &message)
			if message.Data["access_revoked"] == true {
				if len(message.Data) != 2 {
					t.Fatal("revocation exposed ticket data")
				}
				found = true
			}
		}
		if !found {
			t.Fatal("open ticket not revoked")
		}
		m.BroadcastConversationUpdate(uuid, map[string]any{"subject": "secret"})
		if len(client.Send) > 0 {
			t.Fatal("revoked subscription retained")
		}
		m.wsHub.RemoveClient(client)
	}
}
func TestBulkAssignmentPartialCancellationNotifiesOnlyRemaining(t *testing.T) {
	m := employeeSelectionFixture(t, "bulk_notification_cancel")
	actor, _ := m.userStore.GetAgent(104, "")
	uuid := selectionTicket(t, m, `{}`, 102, false)
	all := []int{}
	for id := 300; id < 330; id++ {
		all = append(all, id)
	}
	if err := m.SetBulkConversationUserAssignees(uuid, all, actor, []int{}); err != nil {
		t.Fatal(err)
	}
	// Ordinary removal uses the same trigger cancellation, not a client timer.
	if err := m.SetConversationUserAssignees(uuid, all[1:], actor, all); err != nil {
		t.Fatal(err)
	}
	var delay float64
	m.db.Get(&delay, `SELECT min(extract(epoch FROM due_at-clock_timestamp())) FROM assignment_notification_jobs`)
	if delay < 8 || delay > 10 {
		t.Fatal("persistent deadline changed", delay)
	}
	m.db.MustExec(`UPDATE assignment_notification_jobs SET due_at=clock_timestamp()-interval '1 second'`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.dispatcher.RunAssignmentNotifications(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	var count int
	for time.Now().Before(deadline) {
		m.db.Get(&count, `SELECT count(*) FROM user_notifications WHERE notification_type='assignment'`)
		if count == 29 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if count != 29 {
		t.Fatal("remaining notifications", count)
	}
	m.db.Get(&count, `SELECT count(*) FROM user_notifications WHERE user_id=300`)
	if count != 0 {
		t.Fatal("removed employee notified")
	}
}

// Queue a classifier between the customer's probe transaction and the ordinary
// assignment transaction. Both writers use the same existing conversation lock.
func TestBulkClassificationRaceRejectsChangedContext(t *testing.T) {
	m := employeeSelectionFixture(t, "bulk_classification_race")
	actor, _ := m.userStore.GetAgent(104, "")
	uuid := selectionTicket(t, m, `{}`, 102, false)
	blocker := m.db.MustBegin()
	defer blocker.Rollback()
	if _, err := blocker.Exec(`SELECT id FROM conversations WHERE uuid=$1 FOR UPDATE`, uuid); err != nil {
		t.Fatal(err)
	}
	assigned := make(chan error, 1)
	go func() { assigned <- m.SetBulkConversationUserAssignees(uuid, []int{300}, actor, []int{}) }()
	waitQueued := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var n int
			if err := m.db.Get(&n, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND pid<>pg_backend_pid()`); err != nil {
				t.Fatal(err)
			}
			if n >= want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("writers did not enter the expected lock queue")
	}
	waitQueued(1)
	classifier := m.db.MustBegin()
	defer classifier.Rollback()
	classified := make(chan error, 1)
	go func() {
		if _, err := classifier.Exec(`SELECT id FROM conversations WHERE uuid=$1 FOR UPDATE`, uuid); err != nil {
			classified <- err
			return
		}
		if _, err := classifier.Exec(`INSERT INTO conversation_tags(conversation_id,tag_id) SELECT id,13 FROM conversations WHERE uuid=$1`, uuid); err != nil {
			classified <- err
			return
		}
		classified <- classifier.Commit()
	}()
	waitQueued(2)
	if err := blocker.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-classified:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("classification blocked")
	}
	select {
	case err := <-assigned:
		envErr, ok := err.(envelope.Error)
		if !ok || envErr.ErrorType != envelope.ConflictError {
			t.Fatalf("expected classification conflict, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("assignment blocked")
	}
	conv := assertAssignmentIDs(t, m, uuid, nil)
	if !conv.CustomerTicket || conv.CustomerRedistributed {
		t.Fatal("bulk edit altered customer routing")
	}
}
