package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/authz"
	"github.com/abhinavxd/libredesk/internal/conversation"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestInboxAIProcessingHTTPAndOAuthState(t *testing.T) {
	db := testutil.NewPersonalDB(t, "inbox_ai_http")
	lang := testutil.NewI18n(t)
	lo := logf.New(logf.Opts{})
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	inboxes, err := inbox.New(&lo, db, lang, "")
	if err != nil {
		t.Fatal(err)
	}
	enforcer, err := authz.NewEnforcer(&lo, lang)
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { client.Close() })
	app := &App{ctx: context.Background(), user: users, inbox: inboxes, conversation: &conversation.Manager{}, authz: enforcer, i18n: lang, lo: &lo, redis: client}
	app.consts.Store(&constants{AppBaseURL: "https://libredesk.example.test"})
	db.MustExec(`INSERT INTO roles(name,permissions) VALUES('AI inbox administrator',ARRAY['inboxes:manage']);
 INSERT INTO user_roles(user_id,role_id) SELECT 104,id FROM roles WHERE name='AI inbox administrator';`)
	request := func(uid int, method string, handler fastglue.FastRequestHandler, payload map[string]any) *fasthttp.RequestCtx {
		t.Helper()
		key, secret, err := users.GenerateAPIKey(uid)
		if err != nil {
			t.Fatal(err)
		}
		ctx := &fasthttp.RequestCtx{}
		ctx.SetUserValue("id", "101")
		ctx.SetUserValue("provider", "google")
		ctx.Request.Header.SetMethod(method)
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(key+":"+secret)))
		raw, _ := json.Marshal(payload)
		ctx.Request.SetBody(raw)
		if err := handler(&fastglue.Request{RequestCtx: ctx, Context: app}); err != nil {
			t.Fatal(err)
		}
		return ctx
	}
	body := map[string]any{"name": "Private", "channel": "email", "from": "test@example.test", "access_mode": "personal", "owner_user_ids": []int{101, 102}, "enabled": false, "ai_processing_enabled": false,
		"config": map[string]any{"imap": []map[string]any{{"host": "imap.example.test", "port": 993, "mailbox": "INBOX", "tls_type": "tls"}}, "smtp": []map[string]any{{"host": "smtp.example.test", "port": 587, "auth_protocol": "none"}}}}
	for _, uid := range []int{101, 102} {
		if ctx := request(uid, "PUT", perm(handleUpdateInbox, "inboxes:manage"), body); ctx.Response.StatusCode() != 403 {
			t.Fatal("owner bypassed management permission")
		}
	}
	assertSetting := func(ctx *fasthttp.RequestCtx, expected bool) {
		t.Helper()
		if ctx.Response.StatusCode() != 200 {
			t.Fatalf("HTTP %d: %s", ctx.Response.StatusCode(), ctx.Response.Body())
		}
		var envelope struct {
			Data struct {
				Enabled *bool `json:"ai_processing_enabled"`
			} `json:"data"`
		}
		if err := json.Unmarshal(ctx.Response.Body(), &envelope); err != nil || envelope.Data.Enabled == nil || *envelope.Data.Enabled != expected {
			t.Fatal("incorrect API setting", err, string(ctx.Response.Body()))
		}
	}
	assertSetting(request(104, "PUT", perm(handleUpdateInbox, "inboxes:manage"), body), false)
	assertSetting(request(104, "GET", perm(handleGetInbox, "inboxes:manage"), nil), false)
	delete(body, "ai_processing_enabled")
	assertSetting(request(104, "PUT", perm(handleUpdateInbox, "inboxes:manage"), body), false)
	body["ai_processing_enabled"] = true
	assertSetting(request(104, "PUT", perm(handleUpdateInbox, "inboxes:manage"), body), true)
	// The real OAuth authorization handler must retain FALSE through Redis's string representation.
	for _, enabled := range []bool{false, true} {
		payload := map[string]any{"client_id": "synthetic-client", "client_secret": "synthetic-secret", "access_mode": "personal", "owner_user_ids": []int{101, 102}, "ai_processing_enabled": enabled}
		ctx := request(104, "POST", perm(handleOAuthAuthorize, "inboxes:manage"), payload)
		if ctx.Response.StatusCode() != 200 {
			t.Fatalf("OAuth %d: %s", ctx.Response.StatusCode(), ctx.Response.Body())
		}
		found := false
		for _, key := range mr.Keys() {
			val := mr.HGet(key, "ai_processing_enabled")
			if (enabled && val == "true") || (!enabled && val == "false") {
				found = true
			}
		}
		if !found {
			t.Fatal("OAuth state lost explicit bool")
		}
	}
}
