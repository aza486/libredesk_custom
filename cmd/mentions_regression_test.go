package main

import (
	"encoding/json"
	"fmt"
	"testing"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
)

func TestMentionPrivateNoteHTTPGrantsAndRevokesTargetedAccess(t *testing.T) {
	f := newNotificationHTTP(t, "mention_saved_http")
	f.db.MustExec(`UPDATE roles SET permissions=array_append(permissions,'messages:write') WHERE name IN ('Security creator','Kundensupport')`)
	for _, tc := range []struct {
		name, attrs string
		inbox       int
		customer    bool
	}{
		{"internal", `{"private":true,"internal":true,"creator_id":101,"visible_users":[101]}`, 102, false},
		{"personal", `{"access_mode":"personal","owner_user_id":101,"visible_users":[101]}`, 101, false},
		{"customer", `{"customer_visibility":true,"creator_id":101,"visible_users":[101,103]}`, 102, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var uuid string
			f.db.Get(&uuid, `INSERT INTO conversations(contact_id,inbox_id,status_id,custom_attributes,subject) VALUES(105,$1,101,$2,'Mention access regression') RETURNING uuid`, tc.inbox, tc.attrs)
			if tc.customer {
				f.db.MustExec(`INSERT INTO conversation_tags(conversation_id,tag_id) SELECT id,13 FROM conversations WHERE uuid=$1`, uuid)
			}
			path := "/api/v1/conversations/" + uuid
			f.request(t, 102, "GET", path, "", 403)
			f.request(t, 102, "GET", path+"/messages", "", 403)
			// Unsent selections have no effects. An ordinary saved note without the
			// removed mention does not grant anything either.
			f.request(t, 101, "POST", path+"/messages", `{"sender_type":"agent","private":true,"message":"<p>Recipient removed</p>","mentions":[]}`, 200)
			f.request(t, 102, "GET", path, "", 403)
			raw := f.request(t, 101, "POST", path+"/messages", `{"sender_type":"agent","private":true,"message":"<p>@Employee</p>","mentions":[{"type":"agent","id":102},{"type":"agent","id":102}]}`, 200)
			var response struct {
				Data cmodels.Message `json:"data"`
			}
			if err := json.Unmarshal(raw, &response); err != nil {
				t.Fatal(err)
			}
			msg := response.Data
			f.request(t, 102, "GET", path, "", 200)
			f.request(t, 102, "GET", path+"/messages", "", 200)
			var count int
			f.db.Get(&count, `SELECT count(*) FROM conversation_mentions WHERE message_id=$1`, msg.ID)
			if count != 1 {
				t.Fatal("HTTP mention not deduplicated", count)
			}
			actor, err := f.app.user.GetAgent(101, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := f.app.conversation.SetConversationUserAssignees(uuid, nil, actor, []int{102}); err != nil {
				t.Fatal(err)
			}
			f.request(t, 102, "GET", path, "", 403)
			f.request(t, 102, "GET", path+"/messages", "", 403)
			permitted, err := f.app.conversation.FilterAuthorizedListUUIDs(102, []string{uuid})
			if err != nil || len(permitted) != 0 {
				t.Fatal("revoked UUID remained visible", permitted, err)
			}
		})
	}
	// A user with note permission but no sharing capability cannot add an outsider.
	var uuid string
	f.db.Get(&uuid, `INSERT INTO conversations(contact_id,inbox_id,status_id,custom_attributes) VALUES(105,102,101,'{"private":true,"creator_id":101,"visible_users":[101,102]}') RETURNING uuid`)
	f.db.MustExec(`INSERT INTO roles(name,permissions) VALUES('Mention note writer',ARRAY['messages:write']); INSERT INTO user_roles(user_id,role_id) SELECT 102,id FROM roles WHERE name='Mention note writer'`)
	f.request(t, 102, "POST", fmt.Sprintf("/api/v1/conversations/%s/messages", uuid), `{"sender_type":"agent","private":true,"message":"<p>@Other</p>","mentions":[{"type":"agent","id":103}]}`, 403)
}
