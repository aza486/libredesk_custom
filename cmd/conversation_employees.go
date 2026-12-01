package main

import (
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/zerodha/fastglue"
	"slices"
)

func handleConversationEmployees(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := r.RequestCtx.UserValue("uuid").(string)
	viewer := r.RequestCtx.UserValue("user").(amodels.User)
	user, err := app.user.GetAgent(viewer.ID, "")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if _, err := enforceConversationAccess(app, uuid, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	purpose := string(r.RequestCtx.QueryArgs().Peek("purpose"))
	if purpose == "assignment" && !slices.Contains(user.Permissions, "conversations:update_user_assignee") {
		return sendErrorEnvelope(r, envelope.NewError(envelope.PermissionError, "Permission denied", nil))
	}
	employees, err := app.conversation.ConversationEmployees(uuid, purpose, user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(employees)
}
