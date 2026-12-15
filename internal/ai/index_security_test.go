package ai

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

type privateIndexSource struct{ fingerprintWritten bool }

func (*privateIndexSource) sourceType() string            { return models.SourceTag }
func (*privateIndexSource) list() ([]embedItem, error)    { return nil, nil }
func (*privateIndexSource) get(int) (embedItem, error)    { return embedItem{}, nil }
func (*privateIndexSource) exists(int) (bool, error)      { return true, nil }
func (s *privateIndexSource) setFingerprint(int, string)  { s.fingerprintWritten = true }
func (*privateIndexSource) deleteOrphans() ([]int, error) { return nil, nil }

func TestIndexFailuresKeepIdentityButNotPrivateDiagnostics(t *testing.T) {
	const marker = "SYNTHETIC_DSN_PASSWORD_TAG_DOCUMENT_PROMPT_RESPONSE"
	cause := &pq.Error{Code: "23505", Message: marker, Detail: marker, InternalQuery: marker}
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	db, calls := testutil.FaultDB(t, cause)
	stmt, err := db.Preparex("SELECT synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	m := &Manager{lo: &lo}
	m.q.GetAllEmbeddings = stmt
	m.q.DeleteEmbeddingsBySource = stmt
	m.q.GetTags = stmt
	if err := m.loadIndex(); !errors.Is(err, cause) {
		t.Fatal("internal error identity changed")
	}
	source := &privateIndexSource{}
	m.reindexItemWith(context.Background(), source, embedItem{ID: 1, Title: marker, Content: marker, Eligible: false}, "https://"+marker+".invalid/", marker, 3, 0)
	m.reconcileTags(context.Background())
	if source.fingerprintWritten || calls.Load() != 3 {
		t.Fatal("failed index operation reported success")
	}
	if strings.Contains(sink.String(), marker) {
		t.Fatal("index content or driver details leaked")
	}
}
