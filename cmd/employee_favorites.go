package main

import (
	"strconv"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/zerodha/fastglue"
)

func handleEmployeeFavorites(r *fastglue.Request) error {
	app := r.Context.(*App)
	owner := r.RequestCtx.UserValue("user").(amodels.User).ID
	var change *bool
	employee := 0
	if string(r.RequestCtx.Method()) != "GET" {
		var err error
		employee, err = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
		if err != nil || employee <= 0 {
			return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "Invalid employee", nil))
		}
		add := string(r.RequestCtx.Method()) == "PUT"
		change = &add
	}
	ids, err := app.user.EmployeeFavorites(owner, employee, change)
	if err != nil {
		if _, ok := err.(envelope.Error); !ok {
			app.lo.Error("employee favorites database operation failed", "error", err)
			err = envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(ids)
}
