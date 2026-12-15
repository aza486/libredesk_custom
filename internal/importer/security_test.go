package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zerodha/logf"
)

type lockedSink struct {
	sync.Mutex
	data bytes.Buffer
}

func (s *lockedSink) Write(p []byte) (int, error) { s.Lock(); defer s.Unlock(); return s.data.Write(p) }
func (s *lockedSink) String() string              { s.Lock(); defer s.Unlock(); return s.data.String() }

func TestImportFailureAndPanicArePrivateInLogsAndStatus(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_KEY_PASSWORD_EMAIL_DSN_URL_HEADER_CUSTOMER_PROMPT_BODY"
	for _, mode := range []string{"error", "panic", "success"} {
		t.Run(mode, func(t *testing.T) {
			sink := &lockedSink{}
			lo := logf.New(logf.Opts{Writer: sink, Level: logf.DebugLevel})
			i := New(Opts{Lo: &lo})
			defer i.Close()
			done := make(chan struct{})
			if err := i.Submit("synthetic", func() error {
				defer close(done)
				if mode == "panic" {
					panic(fmt.Errorf("%s: %w", marker, errors.New(marker)))
				}
				if mode == "error" {
					return errors.New(marker)
				}
				i.UpdateCounts("synthetic", 1, 1, 0)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			<-done
			deadline := time.After(time.Second)
			for {
				status, err := i.GetStatus("synthetic")
				if err != nil {
					t.Fatal(err)
				}
				if !status.Running {
					raw, err := json.Marshal(status)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(raw)+sink.String(), marker) {
						t.Fatal("private marker leaked")
					}
					if mode != "success" && (status.Errors == 0 || len(status.Logs) != 1 || status.Success != 0) {
						t.Fatal("failure was not recorded")
					}
					if mode == "success" && (status.Errors != 0 || status.Success != 1) {
						t.Fatal("success contract changed")
					}
					// Returned status must not alias concurrently written diagnostics.
					status.Logs = append(status.Logs, "SYNTHETIC_CLIENT_EDIT")
					again, _ := i.GetStatus("synthetic")
					for _, line := range again.Logs {
						if line == "SYNTHETIC_CLIENT_EDIT" {
							t.Fatal("status aliases job")
						}
					}
					break
				}
				select {
				case <-deadline:
					t.Fatal("job did not finish")
				default:
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
}
