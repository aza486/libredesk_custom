package main

import (
	"encoding/json"
	cmodels "github.com/abhinavxd/libredesk/internal/custom_attribute/models"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	mmodels "github.com/abhinavxd/libredesk/internal/macro/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"testing"
)

func TestSecurityRequestEnums(t *testing.T) {
	app := newValidatorTestApp(t)
	for _, attr := range []cmodels.CustomAttribute{{Name: "Synthetic", Description: "Synthetic", Key: "synthetic", AppliesTo: "SYNTHETIC_UNKNOWN", DataType: "text"}, {Name: "Synthetic", Description: "Synthetic", Key: "synthetic", AppliesTo: "conversation", DataType: "SYNTHETIC_UNKNOWN"}} {
		if validateCustomAttribute(app, attr) == nil {
			t.Fatal("unknown attribute enum accepted")
		}
	}
	for _, macro := range []mmodels.Macro{{Name: "Synthetic", Visibility: "SYNTHETIC_UNKNOWN", VisibleWhen: []string{"replying"}, Actions: json.RawMessage(`[]`)}, {Name: "Synthetic", Visibility: "all", VisibleWhen: []string{"SYNTHETIC_UNKNOWN"}, Actions: json.RawMessage(`[]`)}} {
		if validateMacro(app, macro) == nil {
			t.Fatal("unknown macro enum accepted")
		}
	}
	if validateWebhook(app, wmodels.Webhook{Name: "Synthetic", URL: "https://synthetic.invalid/", Events: []string{"conversation.created", "SYNTHETIC_UNKNOWN"}}) == nil {
		t.Fatal("partly valid events accepted")
	}
	if validateInbox(app, imodels.Inbox{Name: "Synthetic", Channel: "SYNTHETIC_UNKNOWN", Config: json.RawMessage(`{}`)}) == nil {
		t.Fatal("unknown channel accepted")
	}
}
