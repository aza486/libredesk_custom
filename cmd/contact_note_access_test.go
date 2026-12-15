package main

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/abhinavxd/libredesk/internal/authz"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

// Runs in the existing disposable PostgreSQL harness. No application server or
// external transport: exercise the route's actual perm -> personalContactAccess
// -> handler chain with synthetic API-key identities and database snapshots.
func TestContactNoteAccessDenialDoesNotPersist(t *testing.T) {
	db := testutil.NewPersonalDB(t, "contact_note_denial")
	defer db.Close()
	lang := testutil.NewI18n(t)
	lo := logf.New(logf.Opts{})
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	enforcer, err := authz.NewEnforcer(&lo, lang)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{user: users, authz: enforcer, i18n: lang, lo: &lo}
	db.MustExec(`INSERT INTO roles(name,permissions) VALUES('Synthetic note writer',ARRAY['contact_notes:write']);
 INSERT INTO user_roles(user_id,role_id) SELECT u.id,r.id FROM users u CROSS JOIN roles r WHERE u.id IN(101,102) AND r.name='Synthetic note writer';
 INSERT INTO conversations(contact_id,inbox_id,status_id,custom_attributes) VALUES(105,101,101,'{"access_mode":"personal","owner_user_id":101,"visible_users":[101]}');`)
	credentials := map[int]string{}
	for _, actor := range []int{101, 102} {
		key, secret, err := users.GenerateAPIKey(actor)
		if err != nil {
			t.Fatal("synthetic key creation failed")
		}
		credentials[actor] = "Basic " + base64.StdEncoding.EncodeToString([]byte(key+":"+secret))
	}
	snapshot := func() string {
		t.Helper()
		var raw string
		if err := db.Get(&raw, `SELECT COALESCE(jsonb_agg(to_jsonb(n) ORDER BY id),'[]'::jsonb)::text FROM contact_notes n`); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var missingID int
	if err := db.Get(&missingID, `SELECT max(id)+1 FROM users`); err != nil {
		t.Fatal(err)
	}
	request := func(actor, contact int, want int) []byte {
		t.Helper()
		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod("POST")
		ctx.Request.Header.SetContentType("application/json")
		ctx.Request.Header.Set("Authorization", credentials[actor])
		ctx.SetUserValue("id", strconv.Itoa(contact))
		ctx.Request.SetBodyString(`{"note":"SYNTHETIC_CONTACT_NOTE"}`)
		reachedHandler := false
		handler := perm(personalContactAccess(func(r *fastglue.Request) error { reachedHandler = true; return handleCreateContactNote(r) }), "contact_notes:write")
		if err := handler(&fastglue.Request{RequestCtx: ctx, Context: app}); err != nil {
			t.Fatal(err)
		}
		if ctx.Response.StatusCode() != want || reachedHandler != (want == 200) {
			t.Fatal("contact-note access boundary changed")
		}
		if want == 403 {
			var body struct {
				ErrorType string `json:"error_type"`
			}
			if json.Unmarshal(ctx.Response.Body(), &body) != nil || body.ErrorType != "PermissionException" {
				t.Fatal("wrong denial envelope")
			}
		}
		return append([]byte(nil), ctx.Response.Body()...)
	}
	before := snapshot()
	missing := request(102, missingID, 403)
	if snapshot() != before {
		t.Fatal("missing-contact denial mutated notes")
	}
	hidden := request(102, 105, 403)
	if snapshot() != before {
		t.Fatal("private-contact denial mutated notes")
	}
	if string(missing) != string(hidden) {
		t.Fatal("denial reveals contact existence")
	}
	request(101, 105, 200)
	var count int
	if err := db.Get(&count, `SELECT count(*) FROM contact_notes WHERE contact_id=105 AND user_id=101 AND note='SYNTHETIC_CONTACT_NOTE'`); err != nil || count != 1 {
		t.Fatal("authorized note not persisted")
	}
}
