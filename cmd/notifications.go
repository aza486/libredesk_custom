package main

import (
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
)

func markAssignmentNotificationRead(app *App, conv *cmodels.Conversation, user umodels.User) {
	if app.userNotification == nil || conv == nil || conv.ID == 0 {
		return
	}
	_ = app.userNotification.MarkAssignmentAsRead(conv.ID, user.ID)
}
