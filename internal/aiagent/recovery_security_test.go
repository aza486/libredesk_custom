package aiagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestWorkerPanicDiagnosticsAndLifecycle(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_PASSWORD_EMAIL_DSN_URL_QUERY_HEADER_CONTENT_PROMPT_BODY"
	for _, value := range []any{marker, fmt.Errorf("%s: %w", marker, errors.New(marker)), map[string]any{"body": marker}} {
		t.Run(fmt.Sprintf("%T", value), func(t *testing.T) {
			var sink bytes.Buffer
			lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
			db, calls := testutil.FaultDB(t, panicOnClassification{value})
			convo, err := conversation.New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, conversation.Opts{DB: db, Lo: &lo})
			if err != nil {
				t.Fatal(err)
			}
			stmt, err := db.Preparex("SELECT synthetic")
			if err != nil {
				t.Fatal(err)
			}
			defer stmt.Close()
			m := &Manager{lo: &lo, convo: convo, queue: make(chan int, 2), miningQueue: make(chan int, 2)}
			m.q.CountFAQByConversation = stmt
			m.handleWithRecover(context.Background(), 1)
			m.mineWithRecover(context.Background(), 1)
			m.handoffByConvID(1, "Synthetic reason")
			// The actual worker loops still process the next item after recovery.
			m.queue <- 1
			m.queue <- 2
			close(m.queue)
			m.worker(context.Background())
			m.miningQueue <- 1
			m.miningQueue <- 2
			close(m.miningQueue)
			m.miningWorker(context.Background())
			empty := &Manager{queue: make(chan int), miningQueue: make(chan int)}
			empty.Run(context.Background(), 1)
			empty.Close()
			empty.Close()
			if calls.Load() != 7 || strings.Count(sink.String(), "panic_recovered") != 7 {
				t.Fatal("recovery/worker lifecycle did not execute")
			}
			if strings.Contains(sink.String(), marker) {
				t.Fatal("panic value leaked")
			}
		})
	}
}

// Panic after database/sql has released the query connection, not inside a driver lock.
type panicOnClassification struct{ value any }

func (panicOnClassification) Error() string { return "synthetic failure" }
func (p panicOnClassification) As(any) bool { panic(p.value) }
