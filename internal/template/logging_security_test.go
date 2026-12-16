package template

import (
	"bytes"
	"database/sql"
	"errors"
	htmltemplate "html/template"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestRenderErrorsExcludePrivateContent(t *testing.T) {
	const marker = "SYNTHETIC_PASSWORD_EMAIL_URL_PROMPT_BODY"
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	db, _ := testutil.FaultDB(t, sql.ErrNoRows)
	stmt, err := db.Preparex("SELECT synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	m := &Manager{lo: &lo, funcMap: htmltemplate.FuncMap{"fail": func() (string, error) { return "", errors.New(marker) }}}
	m.q.GetDefaultTemplate = stmt
	for _, content := range []string{"{{" + marker, "{{fail}}"} {
		_, err := m.RenderEmailWithTemplate(nil, content)
		if err == nil || strings.Contains(err.Error()+sink.String(), marker) {
			t.Fatal("render diagnostic leak or false success")
		}
	}
	if got, err := m.RenderEmailWithTemplate(nil, "synthetic success"); err != nil || got != "synthetic success" {
		t.Fatal("valid render changed")
	}
	m.tpls = htmltemplate.Must(htmltemplate.New("base").Funcs(m.funcMap).Parse("{{fail}}"))
	if _, err := m.RenderInMemoryTemplate("base", nil); err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("in-memory render error leak")
	}
}
