package inbox

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/migrations"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

func TestInboxAIProcessingLifecycle(t *testing.T) {
	db := testutil.NewPersonalDB(t, "inbox_ai_processing")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, testutil.NewI18n(t), strings.Repeat("x", 32))
	if err != nil {
		t.Fatal(err)
	}
	// Existing inboxes get TRUE; replay never resets an explicit FALSE.
	var enabled bool
	if err := db.Get(&enabled, `SELECT bool_and(ai_processing_enabled) FROM inboxes`); err != nil || !enabled {
		t.Fatal("existing inbox default", err)
	}
	for _, auth := range []string{"password", "oauth2"} {
		t.Run(auth, func(t *testing.T) {
			for _, mode := range []string{"public", "personal"} {
				in := imodels.Inbox{Name: auth + mode, Channel: "email", AccessMode: mode, Enabled: true, From: "test@example.test", Config: json.RawMessage(`{"auth_type":"` + auth + `","imap":[{"password":"secret"}],"smtp":[{"password":"secret"}]}`)}
				if mode == "personal" {
					in.OwnerUserIDs = pq.Int64Array{101, 102}
				}
				created, err := m.Create(in)
				if err != nil || !created.AIProcessingEnabled.Valid || !created.AIProcessingEnabled.Bool {
					t.Fatal("create default", err)
				}
				read, err := m.GetDBRecord(created.ID)
				if err != nil || !read.AIProcessingEnabled.Bool {
					t.Fatal("read default", err)
				}
				read.AIProcessingEnabled = null.BoolFrom(false)
				updated, err := m.Update(read.ID, read)
				if mode == "public" {
					if err == nil {
						t.Fatal("public inbox accepted false")
					}
					continue
				}
				if err != nil || updated.AIProcessingEnabled.Bool {
					t.Fatal("explicit false lost", err)
				}
				if len(updated.OwnerUserIDs) != 2 {
					t.Fatal("setting changed shared owners")
				}
				// Decode an older client's body without the field, exactly as the handler does.
				raw, _ := json.Marshal(updated)
				var body map[string]json.RawMessage
				json.Unmarshal(raw, &body)
				delete(body, "ai_processing_enabled")
				raw, _ = json.Marshal(body)
				var legacy imodels.Inbox
				if err := json.Unmarshal(raw, &legacy); err != nil {
					t.Fatal(err)
				}
				if _, err := m.Update(created.ID, legacy); err != nil {
					t.Fatal(err)
				}
				// OAuth reconnect uses this config-only path, including when FALSE is saved.
				if err := m.UpdateConfig(created.ID, json.RawMessage(`{"auth_type":"`+auth+`","imap":[{"password":"secret"}],"smtp":[{"password":"secret"}]}`)); err != nil {
					t.Fatal(err)
				}
				if err := migrations.V2_29_0(db, nil, nil); err != nil {
					t.Fatal(err)
				}
				read, err = m.GetDBRecord(created.ID)
				if err != nil || !read.AIProcessingEnabled.Valid || read.AIProcessingEnabled.Bool {
					t.Fatal("omission/reconnect/migration reset false", err)
				}
				byUUID, err := m.GetDBRecord(read.UUID)
				if err != nil || byUUID.AIProcessingEnabled.Bool {
					t.Fatal("uuid lookup", err)
				}
				all, err := m.GetAll()
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, record := range all {
					if record.ID == read.ID {
						found = true
						if record.AIProcessingEnabled.Bool {
							t.Fatal("list lost false")
						}
					}
				}
				if !found {
					t.Fatal("missing inbox")
				}
				read.AIProcessingEnabled = null.BoolFrom(true)
				if _, err := m.Update(read.ID, read); err != nil {
					t.Fatal(err)
				}
			}
			// Explicit FALSE at creation, not only after editing.
			in := imodels.Inbox{Name: auth + "-disabled", Channel: "email", AccessMode: "personal", OwnerUserIDs: pq.Int64Array{101, 102}, AIProcessingEnabled: null.BoolFrom(false), Config: json.RawMessage(`{"imap":[{"password":"secret"}],"smtp":[{"password":"secret"}]}`)}
			created, err := m.Create(in)
			if err != nil || created.AIProcessingEnabled.Bool {
				t.Fatal("create false", err)
			}
		})
	}
	for _, in := range []imodels.Inbox{
		{Channel: "email", AccessMode: "public", AIProcessingEnabled: null.BoolFrom(false)},
		{Channel: "livechat", AccessMode: "public", AIProcessingEnabled: null.BoolFrom(false)},
	} {
		if _, err := m.Create(in); err == nil {
			t.Fatal("non-personal create accepted false")
		}
	}
}

func TestPrivateMailPolicySQLUsesConversationAndOriginalMessage(t *testing.T) {
	db := testutil.NewPersonalDB(t, "private_mail_policy")
	raw, err := os.ReadFile("../../workflows/E-Mail Anonymisierung - Private Mail Guard.json")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Nodes []struct {
			Name       string `json:"name"`
			Parameters struct {
				Query string `json:"query"`
			} `json:"parameters"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &workflow); err != nil {
		t.Fatal(err)
	}
	var query string
	for _, node := range workflow.Nodes {
		if node.Name == "Private Mail - Postfach prüfen" {
			query = node.Parameters.Query
		}
	}
	if query == "" {
		t.Fatal("guard query missing")
	}
	db.MustExec(`UPDATE inboxes SET ai_processing_enabled=false WHERE id=101`)
	var cid int
	var conversationUUID, first, reply string
	if err := db.QueryRow(`INSERT INTO conversations(inbox_id,contact_id,status_id) VALUES(101,105,101) RETURNING id,uuid`).Scan(&cid, &conversationUUID); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []*string{&first, &reply} {
		if err := db.QueryRow(`INSERT INTO conversation_messages(conversation_id,type,status,sender_id,sender_type,content) VALUES($1,'incoming','received',105,'contact','Synthetic input') RETURNING uuid`, cid).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	var result struct {
		Mode     null.String `db:"access_mode"`
		Enabled  null.Bool   `db:"ai_processing_enabled"`
		Original null.String `db:"source_message_uuid"`
	}
	for _, event := range []string{"conversation.created", "message.created"} {
		if err := db.Get(&result, query, conversationUUID, event, reply); err != nil {
			t.Fatal(err)
		}
		want := first
		if event == "message.created" {
			want = reply
		}
		if result.Mode.String != "personal" || !result.Enabled.Valid || result.Enabled.Bool || result.Original.String != want {
			t.Fatalf("wrong authoritative result: %+v", result)
		}
	}
	if err := db.Get(&result, query, conversationUUID, "message.created", "00000000-0000-4000-8000-000000000001"); err != nil || result.Original.Valid {
		t.Fatal("foreign message accepted", err)
	}
	if err := db.Get(&result, query, "00000000-0000-4000-8000-000000000001", "message.created", reply); err != nil || result.Mode.Valid || result.Enabled.Valid {
		t.Fatal("unknown inbox enabled", err)
	}
}
