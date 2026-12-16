package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestCSRFDenialDoesNotLogTokenValues(t *testing.T) {
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
	app := &App{lo: &lo, i18n: testutil.NewI18n(t)}
	for _, tokens := range [][2]string{{"SYNTHETIC_COOKIE_SECRET", "SYNTHETIC_HEADER_SECRET"}, {"", "SYNTHETIC_HEADER_SECRET"}, {"SYNTHETIC_COOKIE_SECRET", ""}} {
		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod("POST")
		ctx.Request.Header.SetCookie("csrf_token", tokens[0])
		ctx.Request.Header.Set("X-CSRFTOKEN", tokens[1])
		_, err := authenticateUser(&fastglue.Request{Context: app, RequestCtx: ctx}, app)
		api, ok := err.(envelope.Error)
		if !ok || api.ErrorType != envelope.PermissionError || api.Code != 403 {
			t.Fatal("CSRF fail-closed contract changed")
		}
		if strings.Contains(sink.String()+err.Error(), "SYNTHETIC_") {
			t.Fatal("CSRF token leaked")
		}
	}
}
