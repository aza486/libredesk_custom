package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

func TestOIDCBlankNameRejectedBeforeDiscoveryAndPersistence(t *testing.T) {
	// Nil auth and OIDC managers intentionally make any discovery/write a failure.
	// Only local name validation may run for these malformed requests.
	app := &App{i18n: testutil.NewI18n(t)}
	for _, handler := range []fastglue.FastRequestHandler{handleCreateOIDC, handleUpdateOIDC} {
		for _, name := range []string{"", " \t "} {
			payload, err := json.Marshal(map[string]string{"name": name, "provider_url": "https://synthetic.invalid/SYNTHETIC_PRIVATE_URL"})
			if err != nil {
				t.Fatal(err)
			}
			ctx := &fasthttp.RequestCtx{}
			ctx.Request.Header.SetMethod("POST")
			ctx.Request.Header.SetContentType("application/json")
			ctx.Request.SetBody(payload)
			ctx.SetUserValue("id", "1")
			if err := handler(&fastglue.Request{Context: app, RequestCtx: ctx}); err != nil {
				t.Fatal("unexpected validation error")
			}
			var body struct {
				ErrorType string `json:"error_type"`
			}
			if ctx.Response.StatusCode() != 400 || json.Unmarshal(ctx.Response.Body(), &body) != nil || body.ErrorType != "InputException" {
				t.Fatal("wrong OIDC name validation envelope")
			}
			if strings.Contains(string(ctx.Response.Body()), "SYNTHETIC_PRIVATE_URL") {
				t.Fatal("provider URL leaked")
			}
		}
	}
}
