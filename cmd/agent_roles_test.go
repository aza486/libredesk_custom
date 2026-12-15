package main

import (
	"testing"

	authmodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

func TestAgentRequestsRejectEmptyRolesBeforeMutation(t *testing.T) {
	for _, method := range []string{"POST", "PUT"} {
		for _, roles := range []string{"", `,"roles":null`, `,"roles":[]`} {
			t.Run(method+roles, func(t *testing.T) {
				// No user manager: an attempt to load or mutate an agent would fail
				// this regression. These full-replacement endpoints require roles;
				// the separate self-profile update contract is unchanged.
				app := newValidatorTestApp(t)
				ctx := &fasthttp.RequestCtx{}
				ctx.Request.Header.SetMethod(method)
				ctx.Request.Header.SetContentType("application/json")
				ctx.Request.SetBodyString(`{"email":"synthetic@example.test","first_name":"Synthetic"` + roles + `}`)
				ctx.SetUserValue("id", "101")
				ctx.SetUserValue("user", authmodels.User{})
				r := &fastglue.Request{RequestCtx: ctx, Context: app}
				var err error
				if method == "POST" {
					err = handleCreateAgent(r)
				} else {
					err = handleUpdateAgent(r)
				}
				if err != nil || ctx.Response.StatusCode() != fasthttp.StatusBadRequest {
					t.Fatal("invalid roles did not stop before agent access")
				}
			})
		}
	}
}
