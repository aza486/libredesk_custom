package main

import (
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/authz"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/zerodha/fastglue"
)

func TestBulkInternalCreationAndAssignmentHTTP(t *testing.T) {
	app, db := systemAttributesHTTPFixture(t, "bulk_internal_http")
	db.MustExec(`INSERT INTO users(id,type,email,first_name,last_name) SELECT n,'agent','employee'||n||'@example.test','Employee',n::text FROM generate_series(300,329)n;
 INSERT INTO user_roles(user_id,role_id) SELECT u.id,r.id FROM users u CROSS JOIN roles r WHERE r.name='Security observer' AND u.id BETWEEN 300 AND 329;
 INSERT INTO users(id,type,email,first_name,last_name,enabled,deleted_at) VALUES(400,'agent','disabled@example.test','Disabled','',false,NULL),(401,'agent','deleted@example.test','Deleted','',true,now()),(402,'agent','no-rights@example.test','No rights','',true,NULL);`)
	ids := []int{}
	for id := 300; id < 330; id++ {
		ids = append(ids, id)
	}
	var input map[string]any
	json.Unmarshal([]byte(internalCreateBody(0, 300, 0)), &input)
	input["agent_ids"] = ids
	input["bulk_selection"] = true
	encoded, _ := json.Marshal(input)
	raw := systemAttributesRequest(t, app, 101, "POST", "", string(encoded), perm(handleCreateConversation, "conversations:write"), 200)
	var response struct {
		Data cmodels.Conversation `json:"data"`
	}
	json.Unmarshal(raw, &response)
	uuid := response.Data.UUID
	conv, err := app.conversation.GetConversation(0, uuid, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.AssignedUserIDs) != 30 || conv.AssignedUserID.Int != 300 || conv.InboxID != 102 {
		t.Fatal("incomplete create assignment")
	}
	// Every assigned employee is an ordinary reader, never an owner or manager.
	reader, _ := app.user.GetAgent(300, "")
	if !authz.CanReadConversation(reader, conv) {
		t.Fatal("assignee cannot read")
	}
	// Existing middleware rejects missing assignment rights, even on an open ticket.
	systemAttributesRequest(t, app, 300, "PUT", uuid, `{"assignee_ids":[],"previous_assignee_ids":[],"bulk_selection":true}`, perm(handleSetUserAssignees, "conversations:update_user_assignee"), 403)
	// The original full set must be supplied; a missing baseline cannot replace it.
	systemAttributesRequest(t, app, 101, "PUT", uuid, `{"assignee_ids":[],"bulk_selection":true}`, perm(handleSetUserAssignees, "conversations:update_user_assignee"), 400)
	undo, _ := json.Marshal(map[string]any{"assignee_ids": []int{}, "previous_assignee_ids": ids})
	systemAttributesRequest(t, app, 101, "PUT", uuid, string(undo), perm(handleSetUserAssignees, "conversations:update_user_assignee"), 200)
	systemAttributesRequest(t, app, 300, "GET", uuid, "", perm(handleGetConversation, "conversations:read"), 403)
	systemAttributesRequest(t, app, 101, "GET", uuid, "", perm(handleGetConversation, "conversations:read"), 200)
	conv, _ = app.conversation.GetConversation(0, uuid, "")
	if len(conv.AssignedUserIDs) != 0 {
		t.Fatal("undo incomplete")
	}
	// Batch-only provenance is protected from ordinary custom-attribute saves.
	systemAttributesRequest(t, app, 101, "PUT", uuid, `{"_assignment_visible_users":[101]}`, perm(handleUpdateConversationCustomAttributes, "conversations:read"), 403)
	// Validate the entire creation list before creating a ticket/contact/message.
	for _, bad := range []int{400, 401, 402, 105} {
		var before, after int
		db.Get(&before, `SELECT count(*) FROM conversations`)
		input["agent_ids"] = []int{300, bad}
		encoded, _ = json.Marshal(input)
		want := 400
		if bad == 401 || bad == 105 {
			want = 404
		}
		systemAttributesRequest(t, app, 101, "POST", "", string(encoded), perm(handleCreateConversation, "conversations:write"), want)
		db.Get(&after, `SELECT count(*) FROM conversations`)
		if before != after {
			t.Fatal("invalid employee created a partial ticket")
		}
	}
}

func TestConversationEmployeeMenusAuthorizeCurrentContext(t *testing.T) {
	app, db := systemAttributesHTTPFixture(t, "bulk_menu_http")
	db.MustExec(`UPDATE roles SET permissions=array_append(permissions,'messages:write') WHERE name='Security creator'`)
	var uuid string
	db.Get(&uuid, `INSERT INTO conversations(contact_id,inbox_id,status_id,custom_attributes) VALUES(105,101,101,'{"access_mode":"personal","visible_users":[101]}') RETURNING uuid`)
	withPurpose := func(purpose string, handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
		return func(r *fastglue.Request) error { r.RequestCtx.QueryArgs().Set("purpose", purpose); return handler(r) }
	}
	systemAttributesRequest(t, app, 102, "GET", uuid, "", perm(withPurpose("mention", handleConversationEmployees), "conversations:read"), 403)
	raw := systemAttributesRequest(t, app, 101, "GET", uuid, "", perm(withPurpose("mention", handleConversationEmployees), "conversations:read"), 200)
	var response struct {
		Data []struct {
			ID int `json:"id"`
		} `json:"data"`
	}
	json.Unmarshal(raw, &response)
	if len(response.Data) < 3 {
		t.Fatal("mention menu excluded employees without access")
	}
	// Listing candidates itself must not share the ticket.
	systemAttributesRequest(t, app, 102, "GET", uuid, "", perm(handleGetConversation, "conversations:read"), 403)
	systemAttributesRequest(t, app, 101, "GET", uuid, "", perm(withPurpose("invalid", handleConversationEmployees), "conversations:read"), 400)
	systemAttributesRequest(t, app, 102, "GET", "", "", auth(withPurpose("internal-assignment", handleGetAgentsCompact)), 403)
	raw = systemAttributesRequest(t, app, 101, "GET", "", "", auth(withPurpose("internal-assignment", handleGetAgentsCompact)), 200)
	json.Unmarshal(raw, &response)
	if len(response.Data) == 0 {
		t.Fatal("empty internal assignment scope")
	}
}
