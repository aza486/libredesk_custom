package conversation

import (
	"context"
	"testing"
	texttemplate "text/template"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/template"
)

type mentionMailProbe struct{ sent chan string }

func (p mentionMailProbe) Name() string                  { return notifier.ProviderEmail }
func (p mentionMailProbe) Send(m notifier.Message) error { p.sent <- m.Subject; return nil }

func TestDirectTeamAndAllMentionsQueueNoEmail(t *testing.T) {
	m := employeeSelectionFixture(t, "mention_email_disabled")
	// A valid legacy template and enabled mail service ensure a missing template
	// or disabled configuration cannot produce a false positive for this test.
	m.db.MustExec(`INSERT INTO templates(type,name,body,is_default) VALUES('email_outgoing','Test outgoing','{{ template "content" . }}',true);
 INSERT INTO templates(type,name,body,subject) VALUES('email_notification','Mentioned in conversation','<p>{{ .Recipient.FirstName }}</p>','Legacy mention')`)
	var err error
	m.template, err = template.New(m.lo, m.db, nil, nil, texttemplate.FuncMap{"RootURL": func() string { return "https://desk.example.test" }}, m.i18n)
	if err != nil {
		t.Fatal(err)
	}
	notifications, err := notifier.NewUserNotificationManager(notifier.UserNotificationOpts{DB: m.db, Lo: m.lo, I18n: m.i18n})
	if err != nil {
		t.Fatal(err)
	}
	notifications.SetConversationAuthorizer(m.FilterAuthorizedListUUIDs)
	probe := mentionMailProbe{sent: make(chan string, 256)}
	outbound := notifier.NewService(map[string]notifier.Notifier{notifier.ProviderEmail: probe}, 1, 256, m.lo)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); outbound.Run(ctx) }()
	defer func() { cancel(); <-done }()
	m.dispatcher = notifier.NewDispatcher(notifier.DispatcherOpts{InApp: notifications, Outbound: outbound, EmailEnabled: true, WSHub: m.wsHub, Lo: m.lo})
	uuid := selectionTicket(t, m, `{"private":true,"creator_id":104,"visible_users":[104]}`, 102, false)
	m.db.MustExec(`INSERT INTO team_members(team_id,user_id) VALUES(203,300),(203,301)`)
	mention(t, m, uuid, 104, directMention(300))
	mention(t, m, uuid, 104, models.MentionInput{Type: models.MentionTypeTeam, ID: 203})
	mention(t, m, uuid, 104, models.MentionInput{Type: models.MentionTypeAll})
	conv, err := m.GetConversation(0, uuid, "")
	if err != nil || len(conv.AssignedUserIDs) < 26 {
		t.Fatal("mention assignments lost", conv.AssignedUserIDs, err)
	}
	assertCount(t, m, 3, `SELECT count(*) FROM user_notifications WHERE user_id=300 AND notification_type='mention'`)
	// The single worker preserves queue order. Seeing the barrier proves that
	// every earlier mail job (if any) would already have reached the probe.
	if err := outbound.Send(notifier.Message{Provider: notifier.ProviderEmail, Subject: "barrier"}); err != nil {
		t.Fatal(err)
	}
	select {
	case subject := <-probe.sent:
		if subject != "barrier" {
			t.Fatal("mention email queued", subject)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mail probe did not process barrier")
	}
}
