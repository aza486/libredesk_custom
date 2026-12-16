package media

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

type privateFailingStore struct {
	Store
	failure error
}

func (s privateFailingStore) Put(name, contentType string, content io.ReadSeeker) (string, error) {
	return name, s.failure
}
func (privateFailingStore) Name() string { return "SYNTHETIC_PRIVATE_STORE" }
func TestStorageDiagnosticsExcludePrivateErrorsAndFilename(t *testing.T) {
	const marker = "SYNTHETIC_PASSWORD_EMAIL_URL_BODY"
	for _, failure := range []error{nil, errors.New(marker)} {
		var sink bytes.Buffer
		lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
		m := &Manager{lo: &lo, i18n: testutil.NewI18n(t), store: privateFailingStore{failure: failure}}
		_, _, err := m.Upload(marker, "text/plain", strings.NewReader("synthetic content"))
		if (err != nil) != (failure != nil) {
			t.Fatal("storage result contract changed")
		}
		if strings.Contains(sink.String(), marker) || strings.Contains(sink.String(), "SYNTHETIC_PRIVATE_STORE") {
			t.Fatal("storage data leaked")
		}
	}
}

func TestMediaDatabaseFailuresArePrivateAtReturnAndLogSinks(t *testing.T) {
	const marker = "SYNTHETIC_DSN_EMAIL_HEADER_QUERY_BODY"
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink})
	db, _ := testutil.FaultDB(t, errors.New(marker))
	stmt, err := db.Preparex("SELECT synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	m := &Manager{lo: &lo}
	m.queries.GetByModel = stmt
	m.queries.GetByContentIDs = stmt
	m.queries.ContentIDExists = stmt
	m.queries.LinkHelpArticleMedia = stmt
	_, first := m.GetByModel(1, marker)
	_, second := m.GetByContentIDs([]string{marker}, marker)
	_, _, third := m.ContentIDExists(marker, marker)
	fourth := m.LinkHelpArticleMedia(1, marker)
	for _, failure := range []error{first, second, third, fourth} {
		if failure == nil || strings.Contains(failure.Error()+sink.String(), marker) {
			t.Fatal("media failure leaked or reported success")
		}
	}
}
