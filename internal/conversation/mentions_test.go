package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/authz"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/lib/pq"
)

func mention(t *testing.T, m *Manager, uuid string, actor int, inputs ...models.MentionInput) models.Message {
	t.Helper()
	msg, err := m.SendPrivateNote(nil, actor, uuid, "<p>Private collaboration</p>", inputs)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}
func directMention(id int) models.MentionInput {
	return models.MentionInput{Type: models.MentionTypeAgent, ID: id}
}
func assertCount(t *testing.T, m *Manager, want int, query string, args ...any) {
	t.Helper()
	var count int
	if err := m.db.Get(&count, query, args...); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("count=%d want=%d for %s", count, want, query)
	}
}
func assertMentionRoute(t *testing.T, before, after models.Conversation) {
	t.Helper()
	if before.AssignedTeamID != after.AssignedTeamID || before.InboxID != after.InboxID || before.StatusID != after.StatusID || before.CustomerTicket != after.CustomerTicket || before.CustomerRedistributed != after.CustomerRedistributed || !reflect.DeepEqual(before.Tags, after.Tags) {
		t.Fatalf("mention changed routing: before team=%v customer=%v redistributed=%v; after team=%v customer=%v redistributed=%v", before.AssignedTeamID, before.CustomerTicket, before.CustomerRedistributed, after.AssignedTeamID, after.CustomerTicket, after.CustomerRedistributed)
	}
}
func TestMentionAssignmentVisibilityAcrossTicketContexts(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_contexts")
	actor, _ := m.userStore.GetAgent(104, "")
	for _, tc := range []struct {
		name, attrs string
		inbox, team int
		customer    bool
	}{
		{"ordinary", `{}`, 102, 0, false},
		{"internal", `{"private":true,"internal":true,"creator_id":104,"visible_users":[104,301]}`, 102, 0, false},
		{"personal", `{"access_mode":"personal","owner_user_id":101,"visible_users":[101,301],"visibility_managers":[101]}`, 101, 0, false},
		{"support", `{"customer_visibility":true,"visible_users":[103,301]}`, 102, 201, true},
		{"support without physical team", `{"customer_visibility":true,"visible_users":[103,301]}`, 102, 0, true},
		{"redistributed", `{"customer_visibility":true,"visible_users":[103,301]}`, 102, 202, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uuid := selectionTicket(t, m, tc.attrs, tc.inbox, tc.customer)
			m.db.MustExec(`UPDATE conversations SET assigned_team_id=NULLIF($2,0) WHERE uuid=$1`, uuid, tc.team)
			m.db.MustExec(`INSERT INTO conversation_tags(conversation_id,tag_id) SELECT id,14 FROM conversations WHERE uuid=$1`, uuid)
			before, _ := m.GetConversation(0, uuid, "")
			reader, _ := m.userStore.GetAgent(300, "")
			if authz.CanReadConversation(reader, before) {
				t.Fatal("fixture recipient already reads")
			}
			options, err := m.ConversationEmployees(uuid, "mention", 104)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, u := range options {
				if u.ID == 300 {
					found = true
				}
			}
			if !found {
				t.Fatal("candidate without access excluded")
			}
			assertCount(t, m, 0, `SELECT count(*) FROM conversation_assignees WHERE conversation_id=$1`, before.ID)
			afterMenu, _ := m.GetConversation(0, uuid, "")
			if string(before.CustomAttributes) != string(afterMenu.CustomAttributes) {
				t.Fatal("menu grants visibility")
			}
			// Saving a note with a removed mention has no recipient-side effects.
			mention(t, m, uuid, 104)
			assertCount(t, m, 0, `SELECT count(*) FROM conversation_assignees WHERE conversation_id=$1`, before.ID)
			msg := mention(t, m, uuid, 104, directMention(300), directMention(300), directMention(301))
			after := assertAssignmentIDs(t, m, uuid, []int{300, 301})
			assertMentionRoute(t, before, after)
			if !authz.CanReadConversation(reader, after) {
				t.Fatal("mentioned recipient cannot read")
			}
			attrs := map[string]any{}
			json.Unmarshal(after.CustomAttributes, &attrs)
			if !slices.Contains(attributeUserIDs(attrs[assignmentVisibilityKey]), 300) {
				t.Fatal("missing grant provenance")
			}
			if tc.name != "ordinary" && slices.Contains(attributeUserIDs(attrs[assignmentVisibilityKey]), 301) {
				t.Fatal("explicit share reclassified")
			}
			assertCount(t, m, 2, `SELECT count(*) FROM conversation_mentions WHERE message_id=$1`, msg.ID)
			assertCount(t, m, 2, `SELECT count(*) FROM user_notifications WHERE message_id=$1 AND notification_type='mention'`, msg.ID)
			assertCount(t, m, 2, `SELECT count(*) FROM assignment_notification_jobs WHERE conversation_id=$1 AND source_type='user' AND NOT processed`, before.ID)
			if err := m.SetConversationUserAssignees(uuid, []int{301}, actor, []int{300, 301}); err != nil {
				t.Fatal(err)
			}
			revoked := assertAssignmentIDs(t, m, uuid, []int{301})
			assertMentionRoute(t, before, revoked)
			if authz.CanReadConversation(reader, revoked) {
				t.Fatal("assignment-only grant survives removal")
			}
			// A retry against the saved note must not reassign the removed employee.
			if err := m.InsertMentions(msg.ConversationID, msg.ID, 104, []models.MentionInput{directMention(300), directMention(301)}); err != nil {
				t.Fatal(err)
			}
			assertAssignmentIDs(t, m, uuid, []int{301})
			assertCount(t, m, 2, `SELECT count(*) FROM user_notifications WHERE message_id=$1`, msg.ID)
			assertCount(t, m, 0, `SELECT count(*) FROM assignment_notification_jobs WHERE conversation_id=$1 AND source_type='user' AND source_id=300`, before.ID)
			if err := m.SetConversationUserAssignees(uuid, nil, actor, []int{301}); err != nil {
				t.Fatal(err)
			}
			shared, _ := m.userStore.GetAgent(301, "")
			final, _ := m.GetConversation(0, uuid, "")
			if tc.name != "ordinary" && !authz.CanReadConversation(shared, final) {
				t.Fatal("independent explicit share revoked")
			}
		})
	}
}

func TestAllMentions26AndCustomerRouting(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_all_26")
	// Exactly 26 active, permitted human employees, including the support author.
	m.db.MustExec(`UPDATE users SET enabled=false WHERE type='agent' AND id NOT IN (101,103) AND id NOT BETWEEN 300 AND 323`)
	for _, team := range []int{0, 201, 202} {
		uuid := selectionTicket(t, m, `{"customer_visibility":true,"visible_users":[103]}`, 102, true)
		m.db.MustExec(`UPDATE conversations SET assigned_team_id=NULLIF($2,0) WHERE uuid=$1`, uuid, team)
		before, _ := m.GetConversation(0, uuid, "")
		options, err := m.ConversationEmployees(uuid, "mention", 103)
		if err != nil || len(options) != 26 {
			t.Fatalf("complete scope=%d err=%v", len(options), err)
		}
		msg := mention(t, m, uuid, 103, models.MentionInput{Type: models.MentionTypeAll}, directMention(300), models.MentionInput{Type: models.MentionTypeTeam, ID: 201})
		after, _ := m.GetConversation(0, uuid, "")
		if len(after.AssignedUserIDs) != 26 {
			t.Fatal("all truncated", after.AssignedUserIDs)
		}
		assertMentionRoute(t, before, after)
		assertCount(t, m, 26, `SELECT count(*) FROM conversation_mentions WHERE message_id=$1`, msg.ID)
		assertCount(t, m, 25, `SELECT count(*) FROM user_notifications WHERE message_id=$1 AND notification_type='mention'`, msg.ID)
		for _, u := range options {
			reader, _ := m.userStore.GetAgent(u.ID, "")
			if !authz.CanReadConversation(reader, after) {
				t.Fatalf("recipient %d lacks access", u.ID)
			}
		}
	}
}

func TestMentionRollbackAuthorizationAndSavedMessageRetry(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_rollback")
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104,300]}`, 102, false)
	// A reader may write a note, but cannot share without assignment or manager rights.
	m.db.MustExec(`INSERT INTO roles(name,permissions) VALUES('Note only',ARRAY['conversations:read','messages:write']); DELETE FROM user_roles WHERE user_id=300; INSERT INTO user_roles(user_id,role_id) SELECT 300,id FROM roles WHERE name='Note only'`)
	if _, err := m.SendPrivateNote(nil, 300, uuid, "<p>not allowed</p>", []models.MentionInput{directMention(301)}); err == nil {
		t.Fatal("reader globally bypassed sharing")
	}
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_messages WHERE type='outgoing'`)
	if _, err := m.SendPrivateNote(nil, 301, uuid, "<p>not allowed</p>", []models.MentionInput{directMention(302)}); err == nil {
		t.Fatal("unreadable note accepted")
	}
	// Failure after the message and mentions have been inserted rolls everything back.
	m.db.MustExec(`CREATE FUNCTION fail_mention_grant() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.custom_attributes ? '_mention_assignee_users' THEN RAISE EXCEPTION 'injected grant failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_mention_grant BEFORE UPDATE ON conversations FOR EACH ROW EXECUTE FUNCTION fail_mention_grant()`)
	if _, err := m.SendPrivateNote(nil, 104, uuid, "<p>rollback</p>", []models.MentionInput{directMention(301)}); err == nil {
		t.Fatal("grant failure ignored")
	}
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_messages WHERE type='outgoing'`)
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_mentions`)
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_assignees`)
	assertCount(t, m, 0, `SELECT count(*) FROM assignment_notification_jobs`)
	assertCount(t, m, 0, `SELECT count(*) FROM user_notifications`)
	m.db.MustExec(`DROP TRIGGER fail_mention_grant ON conversations`)
	msg := mention(t, m, uuid, 104, directMention(301))
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.InsertMentions(msg.ConversationID, msg.ID, 104, []models.MentionInput{directMention(301)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	assertCount(t, m, 1, `SELECT count(*) FROM conversation_mentions`)
	assertCount(t, m, 1, `SELECT count(*) FROM user_notifications WHERE notification_type='mention'`)
	// Another author cannot apply mentions to this saved note.
	if err := m.InsertMentions(msg.ConversationID, msg.ID, 300, []models.MentionInput{directMention(302)}); err == nil {
		t.Fatal("foreign note accepted")
	}
}

func TestMentionConcurrentAdditionsPreserveAssignments(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_concurrent")
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	actor, _ := m.userStore.GetAgent(104, "")
	if err := m.SetConversationUserAssignees(uuid, []int{101}, actor); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, id := range []int{300, 301} {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := m.SendPrivateNote(nil, 104, uuid, fmt.Sprint(id), []models.MentionInput{directMention(id)}); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	conv, _ := m.GetConversation(0, uuid, "")
	if !slices.Contains(conv.AssignedUserIDs, int64(101)) || !slices.Contains(conv.AssignedUserIDs, int64(300)) || !slices.Contains(conv.AssignedUserIDs, int64(301)) || len(conv.AssignedUserIDs) != 3 {
		t.Fatal("parallel mentions lost assignments", conv.AssignedUserIDs)
	}
	assertCount(t, m, 2, `SELECT count(*) FROM conversation_mentions`)
}

func TestMentionNotificationDelayCancellationAndDeduplication(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_notifications")
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	actor, _ := m.userStore.GetAgent(104, "")
	msg := mention(t, m, uuid, 104, directMention(300), directMention(301))
	var delay float64
	if err := m.db.Get(&delay, `SELECT min(extract(epoch FROM due_at-clock_timestamp())) FROM assignment_notification_jobs`); err != nil {
		t.Fatal(err)
	}
	if delay < 8 || delay > 10 {
		t.Fatal("delay changed", delay)
	}
	assertCount(t, m, 2, `SELECT count(*) FROM user_notifications WHERE notification_type='mention' AND message_id=$1`, msg.ID)
	if err := m.SetConversationUserAssignees(uuid, []int{301}, actor, []int{300, 301}); err != nil {
		t.Fatal(err)
	}
	assertCount(t, m, 0, `SELECT count(*) FROM assignment_notification_jobs WHERE source_type='user' AND source_id=300`)
	// An independent ordinary assignment still uses the delayed notification worker.
	if err := m.SetConversationUserAssignees(uuid, []int{301, 302}, actor, []int{301}); err != nil {
		t.Fatal(err)
	}
	m.db.MustExec(`UPDATE assignment_notification_jobs SET due_at=clock_timestamp()-interval '1 second'`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.dispatcher.RunAssignmentNotifications(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		m.db.Get(&n, `SELECT count(*) FROM assignment_notification_jobs WHERE NOT processed`)
		if n == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	assertCount(t, m, 0, `SELECT count(*) FROM assignment_notification_jobs WHERE NOT processed`)
	assertCount(t, m, 0, `SELECT count(*) FROM user_notifications WHERE notification_type='assignment' AND user_id IN (300,301)`)
	assertCount(t, m, 1, `SELECT count(*) FROM user_notifications WHERE notification_type='assignment' AND user_id=302`)
	// Delivered mentions survive cancellation of the pending assignment job.
	assertCount(t, m, 2, `SELECT count(*) FROM user_notifications WHERE notification_type='mention' AND message_id=$1`, msg.ID)
}

func TestMentionIndependentOwnerTeamAndExplicitSharesSurviveRemoval(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_independent")
	actor, _ := m.userStore.GetAgent(104, "")
	uuid := selectionTicket(t, m, `{"access_mode":"personal","visible_users":[101,301],"owner_user_id":101}`, 101, false)
	mention(t, m, uuid, 104, directMention(101), directMention(301))
	if err := m.SetConversationUserAssignees(uuid, nil, actor); err != nil {
		t.Fatal(err)
	}
	conv, _ := m.GetConversation(0, uuid, "")
	for _, id := range []int{101, 301} {
		u, _ := m.userStore.GetAgent(id, "")
		if !authz.CanReadConversation(u, conv) {
			t.Fatal("independent owner/share removed", id)
		}
	}
	m.db.MustExec(`INSERT INTO roles(name,permissions) VALUES('Team reader',ARRAY['conversations:read_team_all']); INSERT INTO user_roles(user_id,role_id) SELECT 101,id FROM roles WHERE name='Team reader'`)
	uuid = selectionTicket(t, m, `{"customer_visibility":true,"visible_users":[103]}`, 102, true)
	m.db.MustExec(`UPDATE conversations SET assigned_team_id=202 WHERE uuid=$1`, uuid)
	mention(t, m, uuid, 104, directMention(101))
	if err := m.SetConversationUserAssignees(uuid, nil, actor); err != nil {
		t.Fatal(err)
	}
	conv, _ = m.GetConversation(0, uuid, "")
	reader, _ := m.userStore.GetAgent(101, "")
	if !authz.CanReadConversation(reader, conv) {
		t.Fatal("independent team access removed")
	}
	// An explicit grant added after the mention supersedes assignment provenance.
	uuid = selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	mention(t, m, uuid, 104, directMention(300))
	if err := m.AddVisibleUser(uuid, 300); err != nil {
		t.Fatal(err)
	}
	if err := m.SetConversationUserAssignees(uuid, nil, actor); err != nil {
		t.Fatal(err)
	}
	conv, _ = m.GetConversation(0, uuid, "")
	reader, _ = m.userStore.GetAgent(300, "")
	if !authz.CanReadConversation(reader, conv) {
		t.Fatal("later explicit share removed")
	}
}

// Keep invalid identities out of direct/team/API mentions as well as menus.
func TestMentionInactiveAndIneligibleRecipientsExcluded(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_invalid")
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	ids := []int{300, 400, 401, 402, 403, 105}
	inputs := []models.MentionInput{}
	for _, id := range ids {
		inputs = append(inputs, directMention(id))
	}
	msg := mention(t, m, uuid, 104, inputs...)
	assertAssignmentIDs(t, m, uuid, []int{300})
	assertCount(t, m, 1, `SELECT count(*) FROM conversation_mentions WHERE message_id=$1`, msg.ID)
	// Team mention expands individually and never changes the assigned team.
	m.db.MustExec(`INSERT INTO team_members(team_id,user_id) SELECT 203,unnest($1::bigint[]) ON CONFLICT DO NOTHING`, pq.Array([]int{300, 301, 400}))
	mention(t, m, uuid, 104, models.MentionInput{Type: models.MentionTypeTeam, ID: 203})
	conv, _ := m.GetConversation(0, uuid, "")
	if conv.AssignedTeamID.Valid || !slices.Contains(conv.AssignedUserIDs, int64(301)) {
		t.Fatal("team mention did not expand independently")
	}
}

func TestMentionAndSidebarConcurrentAssignment(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_sidebar_race")
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	actor, _ := m.userStore.GetAgent(104, "")
	if err := m.SetConversationUserAssignees(uuid, []int{101}, actor); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() {
		<-start
		_, err := m.SendPrivateNote(nil, 104, uuid, "<p>@Employee</p>", []models.MentionInput{directMention(300)})
		results <- err
	}()
	go func() {
		<-start
		results <- m.SetBulkConversationUserAssignees(uuid, []int{101, 301}, actor, []int{101})
	}()
	close(start)
	failures := 0
	for range 2 {
		if err := <-results; err != nil {
			failures++
		}
	}
	if failures > 1 {
		t.Fatal("both concurrent edits failed")
	}
	conv, _ := m.GetConversation(0, uuid, "")
	if !slices.Contains(conv.AssignedUserIDs, int64(101)) || !slices.Contains(conv.AssignedUserIDs, int64(300)) {
		t.Fatal("sidebar overwrote concurrent mention", conv.AssignedUserIDs)
	}
}

func TestMentionAssignmentRemovalRevokesOpenedSubscription(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_ws_revoke")
	actor, _ := m.userStore.GetAgent(104, "")
	for _, customer := range []bool{false, true} {
		uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, customer)
		mention(t, m, uuid, 104, directMention(300))
		client := &ws.Client{ID: 300, Hub: m.wsHub, Send: make(chan wsmodels.WSMessage, 100)}
		m.wsHub.AddClient(client)
		m.wsHub.SubscribeListReplace(client, []string{uuid})
		if err := m.SetConversationUserAssignees(uuid, nil, actor); err != nil {
			t.Fatal(err)
		}
		revoked := false
		for len(client.Send) > 0 {
			event := <-client.Send
			var message struct {
				Data map[string]any `json:"data"`
			}
			json.Unmarshal(event.Data, &message)
			if message.Data["access_revoked"] == true {
				if len(message.Data) != 2 || message.Data["uuid"] != uuid {
					t.Fatal("revocation leaked payload")
				}
				revoked = true
			}
		}
		if !revoked {
			t.Fatal("opened mention recipient not revoked")
		}
		m.BroadcastConversationUpdate(uuid, map[string]any{"subject": "private data"})
		if len(client.Send) > 0 {
			t.Fatal("revoked subscriber retained")
		}
		m.wsHub.RemoveClient(client)
	}
}

type failedMentionRecipientStore struct{ userStore }

func (s failedMentionRecipientStore) GetAgent(id int, email string) (umodels.User, error) {
	if id == 300 {
		return umodels.User{}, envelope.NewError(envelope.GeneralError, "injected employee lookup failure", nil)
	}
	return s.userStore.GetAgent(id, email)
}
func TestMentionRecipientLookupFailureRollsBackNote(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_lookup_failure")
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	m.userStore = failedMentionRecipientStore{m.userStore}
	if _, err := m.SendPrivateNote(nil, 104, uuid, "<p>@Employee</p>", []models.MentionInput{directMention(300)}); err == nil {
		t.Fatal("failed recipient lookup silently saved note")
	}
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_messages WHERE type='outgoing'`)
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_mentions`)
	assertCount(t, m, 0, `SELECT count(*) FROM conversation_assignees`)
}
