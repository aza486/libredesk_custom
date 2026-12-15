package testutil_test

import (
	"encoding/json"
	"strings"
	"testing"

	businesshours "github.com/abhinavxd/libredesk/internal/business_hours"
	contextLink "github.com/abhinavxd/libredesk/internal/context_link"
	clmodels "github.com/abhinavxd/libredesk/internal/context_link/models"
	"github.com/abhinavxd/libredesk/internal/conversation/status"
	"github.com/abhinavxd/libredesk/internal/custom_attribute"
	camodels "github.com/abhinavxd/libredesk/internal/custom_attribute/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/macro"
	"github.com/abhinavxd/libredesk/internal/tag"
	"github.com/abhinavxd/libredesk/internal/team"
	"github.com/abhinavxd/libredesk/internal/template"
	tmodels "github.com/abhinavxd/libredesk/internal/template/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/webhook"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/jmoiron/sqlx/types"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

func TestSecurityPostgresHistoricalValidation(t *testing.T) {
	db := testutil.NewDB(t, "historical_security")
	defer db.Close()
	lo := logf.New(logf.Opts{})
	i18n := testutil.NewI18n(t)
	// Table names below are fixed source constants, never user input.
	snapshot := func(table string) string {
		var raw string
		if err := db.Get(&raw, `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY id),'[]'::jsonb)::text FROM `+table+` t`); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	reject := func(name, table string, code int, operation func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			before := snapshot(table)
			err := operation()
			e, ok := err.(envelope.Error)
			if !ok || e.Code != code {
				t.Fatalf("expected controlled status %d", code)
			}
			if snapshot(table) != before {
				t.Fatal("rejected request changed database state")
			}
		})
	}
	bh, err := businesshours.New(businesshours.Opts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	reject("business_hours_clock", "business_hours", 400, func() error {
		_, err := bh.Create("Synthetic", null.String{}, false, types.JSONText(`{"Monday":{"open":"25:99","close":"nope"}}`), nil)
		return err
	})
	reject("business_hours_missing", "business_hours", 404, func() error { _, err := bh.Update(98765432, "Synthetic", null.String{}, true, nil, nil); return err })
	teams, err := team.New(team.Opts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	reject("team_timezone", "teams", 400, func() error {
		_, err := teams.Create("Synthetic", "SYNTHETIC_UNKNOWN", "Manual", null.Int{}, null.Int{}, "", 1)
		return err
	})
	reject("team_missing", "teams", 404, func() error {
		_, err := teams.Update(98765432, "Synthetic", "UTC", "Manual", null.Int{}, null.Int{}, "", 1)
		return err
	})
	attrs, err := customAttribute.New(customAttribute.Opts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	created, err := attrs.Create(camodels.CustomAttribute{Name: "Synthetic", Description: "Synthetic", Key: "synthetic", DataType: "text", AppliesTo: "conversation"})
	if err != nil || created.Values == nil || len(created.Values) != 0 {
		t.Fatal("omitted values not normalized")
	}
	templates, err := template.New(&lo, db, nil, nil, nil, i18n)
	if err != nil {
		t.Fatal(err)
	}
	reject("template_unknown_type", "templates", 400, func() error {
		_, err := templates.Create(tmodels.Template{Name: "Synthetic", Type: "SYNTHETIC_UNKNOWN"})
		return err
	})
	reject("template_missing", "templates", 404, func() error {
		_, err := templates.Update(98765432, tmodels.Template{Name: "Synthetic", Type: "email_outgoing"})
		return err
	})
	if _, err := templates.Create(tmodels.Template{Name: "Synthetic first default", Type: "email_outgoing", IsDefault: true}); err != nil {
		t.Fatal(err)
	}
	reject("template_second_default", "templates", 409, func() error {
		_, err := templates.Create(tmodels.Template{Name: "Synthetic", Type: "email_outgoing", IsDefault: true})
		return err
	})
	statuses, err := status.New(status.Opts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	reject("status_missing", "conversation_statuses", 404, func() error { _, err := statuses.Update(98765432, "Synthetic", "open"); return err })
	reject("status_duplicate", "conversation_statuses", 409, func() error { _, err := statuses.Create("Open", "open"); return err })
	tags, err := tag.New(tag.Opts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	reject("tag_missing", "tags", 404, func() error { _, err := tags.Update(98765432, "Synthetic"); return err })
	macros, err := macro.New(macro.Opts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	reject("macro_foreign_owner", "macros", 400, func() error {
		id := 98765432
		_, err := macros.Create("Synthetic", "", &id, nil, "user", []string{"replying"}, json.RawMessage(`[]`))
		return err
	})
	reject("macro_missing", "macros", 404, func() error {
		_, err := macros.Update(98765432, "Synthetic", "", nil, nil, "all", []string{"replying"}, json.RawMessage(`[]`))
		return err
	})
	hooks, err := webhook.New(webhook.Opts{DB: db, Lo: &lo, I18n: i18n, EncryptionKey: strings.Repeat("S", 32)})
	if err != nil {
		t.Fatal(err)
	}
	reject("webhook_missing", "webhooks", 404, func() error {
		_, err := hooks.Update(98765432, wmodels.Webhook{Name: "Synthetic", URL: "https://synthetic.invalid/", Events: []string{"conversation.created"}})
		return err
	})
	links, err := contextLink.New(contextLink.Opts{DB: db, Lo: &lo, I18n: i18n, EncryptionKey: strings.Repeat("S", 32)})
	if err != nil {
		t.Fatal(err)
	}
	reject("context_link_missing", "context_links", 404, func() error {
		_, err := links.Update(98765432, clmodels.ContextLink{Name: "Synthetic", URLTemplate: "https://synthetic.invalid/"})
		return err
	})
}
