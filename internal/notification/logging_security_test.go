package notifier

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zerodha/logf"
)

type syntheticFailingNotifier struct {
	received Message
	failure  error
}

func (n *syntheticFailingNotifier) Name() string         { return ProviderEmail }
func (n *syntheticFailingNotifier) Send(m Message) error { n.received = m; return n.failure }

func TestNotificationWorkerDiagnosticsExcludeContent(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_PASSWORD_EMAIL_URL_HEADER_CUSTOMER_PROMPT_BODY"
	for _, failure := range []error{nil, errors.New(marker)} {
		var sink bytes.Buffer
		lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
		provider := &syntheticFailingNotifier{failure: failure}
		service := NewService(map[string]Notifier{ProviderEmail: provider}, 1, 1, &lo)
		message := Message{Provider: ProviderEmail, Subject: marker, Content: marker, RecipientEmails: []string{marker + "@example.test"}}
		if err := service.Send(message); err != nil {
			t.Fatal("synthetic enqueue failed")
		}
		close(service.messageChannel)
		service.worker(context.Background())
		if provider.received.Content != marker {
			t.Fatal("legitimate delivery content changed")
		}
		if strings.Contains(sink.String(), marker) {
			t.Fatal("notification data leaked")
		}
		if strings.Contains(sink.String(), "error sending message") != (failure != nil) {
			t.Fatal("delivery diagnosis lost")
		}
		dispatcher := &Dispatcher{outbound: &Service{closed: true}, lo: &lo}
		dispatcher.sendEmail(1, marker+"@example.test", marker, marker, "synthetic")
		if strings.Contains(sink.String(), marker) {
			t.Fatal("dispatcher data leaked")
		}
	}
}
