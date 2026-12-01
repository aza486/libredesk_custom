package main

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/authz"
	authzModels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	vmodels "github.com/abhinavxd/libredesk/internal/view/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

type assigneeChangeReq struct {
	AssigneeID int `json:"assignee_id"`
}

type assigneesChangeReq struct {
	BulkSelection       bool   `json:"bulk_selection"`
	AssigneeIDs         []int  `json:"assignee_ids"`
	PreviousAssigneeIDs *[]int `json:"previous_assignee_ids"`
}

type serviceEmailAddressReq struct {
	Address string `json:"address"`
}

func handleGetServiceEmailAddresses(r *fastglue.Request) error {
	app := r.Context.(*App)
	addresses, err := app.conversation.GetServiceEmailAddresses()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(addresses)
}

func handleAddServiceEmailAddress(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req serviceEmailAddressReq
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, err)
	}
	requestedAddress := strings.TrimSpace(req.Address)
	address, err := mail.ParseAddress(requestedAddress)
	if err != nil || address.Address != requestedAddress {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid email address", nil, envelope.InputError)
	}
	if err := app.conversation.AddServiceEmailAddress(address.Address); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

func handleRemoveServiceEmailAddress(r *fastglue.Request) error {
	app := r.Context.(*App)
	address := strings.TrimSpace(string(r.RequestCtx.QueryArgs().Peek("address")))
	parsedAddress, err := mail.ParseAddress(address)
	if err != nil || parsedAddress.Address != address {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid email address", nil, envelope.InputError)
	}
	if err := app.conversation.RemoveServiceEmailAddress(address); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

type teamAssigneeChangeReq struct {
	AssigneeID int `json:"assignee_id"`
}

type priorityUpdateReq struct {
	Priority string `json:"priority"`
}

type statusUpdateReq struct {
	Status       string `json:"status"`
	SnoozedUntil string `json:"snoozed_until,omitempty"`
}

type tagsUpdateReq struct {
	Tags   []string `json:"tags"`
	Action string   `json:"action,omitempty"`
}

type createConversationRequest struct {
	AssignedAgentIDs []int          `json:"agent_ids"`
	BulkSelection    bool           `json:"bulk_selection"`
	InboxID          int            `json:"inbox_id"`
	AssignedAgentID  int            `json:"agent_id"`
	AssignedTeamID   int            `json:"team_id"`
	Email            string         `json:"contact_email"`
	FirstName        string         `json:"first_name"`
	LastName         string         `json:"last_name"`
	ExternalUserID   string         `json:"external_user_id"`
	ReuseContact     bool           `json:"reuse_contact"`
	Subject          string         `json:"subject"`
	Content          string         `json:"content"`
	Attachments      []int          `json:"attachments"`
	Initiator        string         `json:"initiator"` // "contact" | "agent"
	CustomAttributes map[string]any `json:"custom_attributes"`
}

// handleGetAllConversations retrieves all conversations.
func handleGetAllConversations(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		user    = r.RequestCtx.UserValue("user").(amodels.User)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)
	page, pageSize := getPagination(r)

	conversations, err := app.conversation.GetAllConversationsList(user.ID, order, orderBy, filters, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetAssignedConversations retrieves conversations assigned to the current user.
func handleGetAssignedConversations(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		user    = r.RequestCtx.UserValue("user").(amodels.User)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)
	page, pageSize := getPagination(r)
	highPriority := string(r.RequestCtx.QueryArgs().Peek("priority")) == "high"

	conversations, err := app.conversation.GetAssignedConversationsList(
		user.ID,
		user.ID,
		highPriority,
		order,
		orderBy,
		filters,
		page,
		pageSize,
	)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetVisibleConversations retrieves conversations visible to the current user.
func handleGetVisibleConversations(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		user    = r.RequestCtx.UserValue("user").(amodels.User)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)

	page, pageSize := getPagination(r)

	conversations, err := app.conversation.GetVisibleConversationsList(
		user.ID,
		order,
		orderBy,
		filters,
		page,
		pageSize,
	)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

func handleGetVisibleInternalConversations(r *fastglue.Request) error {
	app := r.Context.(*App)
	user := r.RequestCtx.UserValue("user").(amodels.User)
	order := string(r.RequestCtx.QueryArgs().Peek("order"))
	orderBy := string(r.RequestCtx.QueryArgs().Peek("order_by"))
	filters := string(r.RequestCtx.QueryArgs().Peek("filters"))
	page, pageSize := getPagination(r)
	conversations, err := app.conversation.GetVisibleInternalConversationsList(user.ID, order, orderBy, filters, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	total := 0
	if len(conversations) > 0 {
		total = conversations[0].Total
	}
	return r.SendEnvelope(envelope.PageResults{Results: conversations, Total: total, PerPage: pageSize, TotalPages: (total + pageSize - 1) / pageSize, Page: page})
}

func handleGetCustomerConversations(r *fastglue.Request) error {
	app := r.Context.(*App)
	user := r.RequestCtx.UserValue("user").(amodels.User)
	fullUser, err := app.user.GetAgentCachedOrLoad(user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if !fullUser.HasAdminRole() && !slices.Contains(fullUser.Roles, "Kundensupport") {
		return sendErrorEnvelope(r, envelope.NewError(envelope.PermissionError, "Permission denied", nil))
	}
	order := string(r.RequestCtx.QueryArgs().Peek("order"))
	orderBy := string(r.RequestCtx.QueryArgs().Peek("order_by"))
	filters := string(r.RequestCtx.QueryArgs().Peek("filters"))
	page, pageSize := getPagination(r)
	highPriority := string(r.RequestCtx.QueryArgs().Peek("priority")) == "high"
	var conversations []cmodels.ConversationListItem
	if string(r.RequestCtx.QueryArgs().Peek("routing")) == "redistributed" {
		listType := cmodels.CustomerRedistributedConversations
		if string(r.RequestCtx.QueryArgs().Peek("folder_mode")) == "unfiled" {
			listType = cmodels.CustomerRedistributedUnfiledConversations
		}
		conversations, err = app.conversation.GetConversations(user.ID, user.ID, nil, []string{listType}, order, orderBy, filters, page, pageSize)
	} else {
		conversations, err = app.conversation.GetCustomerConversationsList(user.ID, highPriority, order, orderBy, filters, page, pageSize)
	}
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	total := 0
	if len(conversations) > 0 {
		total = conversations[0].Total
	} else if page > 1 && string(r.RequestCtx.QueryArgs().Peek("routing")) == "redistributed" {
		listType := cmodels.CustomerRedistributedConversations
		if string(r.RequestCtx.QueryArgs().Peek("folder_mode")) == "unfiled" {
			listType = cmodels.CustomerRedistributedUnfiledConversations
		}
		first, e := app.conversation.GetConversations(user.ID, user.ID, nil, []string{listType}, order, orderBy, filters, 1, 1)
		if e != nil {
			return sendErrorEnvelope(r, e)
		}
		if len(first) > 0 {
			total = first[0].Total
		}
	}

	return r.SendEnvelope(envelope.PageResults{Results: conversations, Total: total, PerPage: pageSize, TotalPages: (total + pageSize - 1) / pageSize, Page: page})
}

func handleGetServiceMailConversations(r *fastglue.Request) error {
	app := r.Context.(*App)
	user := r.RequestCtx.UserValue("user").(amodels.User)
	fullUser, err := app.user.GetAgentCachedOrLoad(user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if !fullUser.HasAdminRole() && !slices.Contains(fullUser.Roles, "Kundensupport") {
		return sendErrorEnvelope(r, envelope.NewError(envelope.PermissionError, "Permission denied", nil))
	}
	order := string(r.RequestCtx.QueryArgs().Peek("order"))
	orderBy := string(r.RequestCtx.QueryArgs().Peek("order_by"))
	filters := string(r.RequestCtx.QueryArgs().Peek("filters"))
	page, pageSize := getPagination(r)
	conversations, err := app.conversation.GetServiceMailConversationsList(user.ID, order, orderBy, filters, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	total := 0
	if len(conversations) > 0 {
		total = conversations[0].Total
	}
	return r.SendEnvelope(envelope.PageResults{Results: conversations, Total: total, PerPage: pageSize, TotalPages: (total + pageSize - 1) / pageSize, Page: page})
}

// handleGetCreatedConversations retrieves conversations created by the current user.
func handleGetCreatedConversations(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		user    = r.RequestCtx.UserValue("user").(amodels.User)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)

	page, pageSize := getPagination(r)

	conversations, err := app.conversation.GetCreatedConversationsList(
		user.ID,
		order,
		orderBy,
		filters,
		page,
		pageSize,
	)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetUnassignedConversations retrieves unassigned conversations.
func handleGetUnassignedConversations(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		user    = r.RequestCtx.UserValue("user").(amodels.User)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)
	page, pageSize := getPagination(r)

	conversations, err := app.conversation.GetUnassignedConversationsList(user.ID, order, orderBy, filters, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetMentionedConversations retrieves conversations where the current user is mentioned.
func handleGetMentionedConversations(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		user    = r.RequestCtx.UserValue("user").(amodels.User)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)
	page, pageSize := getPagination(r)

	conversations, err := app.conversation.GetMentionedConversationsList(user.ID, order, orderBy, filters, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetViewConversations retrieves conversations for a view.
func handleGetViewConversations(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		auser     = r.RequestCtx.UserValue("user").(amodels.User)
		viewID, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
		order     = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy   = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		total     = 0
	)
	page, pageSize := getPagination(r)
	if viewID < 1 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	// Check if user has access to the view.
	view, err := app.view.Get(viewID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	hasAccess := false
	switch view.Visibility {
	case vmodels.VisibilityUser:
		hasAccess = view.UserID != nil && *view.UserID == auser.ID
	case vmodels.VisibilityAll:
		hasAccess = true
	case vmodels.VisibilityTeam:
		if view.TeamID != nil {
			hasAccess = slices.Contains(user.Teams.IDs(), *view.TeamID)
		}
	}

	if !hasAccess {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, app.i18n.T("conversation.viewPermissionDenied"), nil, envelope.PermissionError)
	}

	// Prepare lists user has access to based on user permissions, internally this prepares the SQL query.
	lists := []string{}
	hasTeamAll := slices.Contains(user.Permissions, authzModels.PermConversationsReadTeamAll)
	for _, perm := range user.Permissions {
		if perm == authzModels.PermConversationsReadAll {
			// No further lists required as user has access to all conversations.
			lists = []string{cmodels.AllConversations}
			break
		}
		if perm == authzModels.PermConversationsReadUnassigned {
			lists = append(lists, cmodels.UnassignedConversations)
		}
		if perm == authzModels.PermConversationsReadAssigned {
			lists = append(lists, cmodels.AssignedConversations)
		}
		// Skip TeamUnassignedConversations if user has TeamAllConversations (superset).
		if perm == authzModels.PermConversationsReadTeamInbox && !hasTeamAll {
			lists = append(lists, cmodels.TeamUnassignedConversations)
		}
		if perm == authzModels.PermConversationsReadTeamAll {
			lists = append(lists, cmodels.TeamAllConversations)
		}
	}

	// No lists found, user doesn't have access to any conversations.
	if len(lists) == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, app.i18n.T("status.deniedPermission"), nil, envelope.PermissionError)
	}

	conversations, err := app.conversation.GetViewConversationsList(user.ID, user.ID, user.Teams.IDs(), lists, order, orderBy, string(view.Filters), page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetTeamUnassignedConversations returns conversations assigned to a team but not to any user.
func handleGetTeamUnassignedConversations(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		auser     = r.RequestCtx.UserValue("user").(amodels.User)
		teamIDStr = r.RequestCtx.UserValue("id").(string)
		order     = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy   = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters   = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total     = 0
	)
	page, pageSize := getPagination(r)
	teamID, _ := strconv.Atoi(teamIDStr)
	if teamID < 1 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	// Check if user belongs to the team.
	exists, err := app.team.UserBelongsToTeam(teamID, auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if !exists {
		return sendErrorEnvelope(r, envelope.NewError(envelope.PermissionError, app.i18n.T("conversation.notMemberOfTeam"), nil))
	}

	conversations, err := app.conversation.GetTeamUnassignedConversationsList(auser.ID, teamID, order, orderBy, filters, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetTeamConversations returns all conversations assigned to a team.
func handleGetTeamConversations(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		auser     = r.RequestCtx.UserValue("user").(amodels.User)
		teamIDStr = r.RequestCtx.UserValue("id").(string)
		order     = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy   = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters   = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total     = 0
	)

	page, pageSize := getPagination(r)
	teamID, _ := strconv.Atoi(teamIDStr)
	if teamID < 1 {
		return r.SendErrorEnvelope(
			fasthttp.StatusBadRequest,
			app.i18n.T("globals.messages.somethingWentWrong"),
			nil,
			envelope.InputError,
		)
	}

	// Check if user belongs to the team.
	exists, err := app.team.UserBelongsToTeam(teamID, auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if !exists {
		return sendErrorEnvelope(
			r,
			envelope.NewError(
				envelope.PermissionError,
				app.i18n.T("conversation.notMemberOfTeam"),
				nil,
			),
		)
	}

	highPriority := string(r.RequestCtx.QueryArgs().Peek("priority")) == "high"

	conversations, err := app.conversation.GetTeamConversationsList(
		auser.ID,
		teamID,
		highPriority,
		order,
		orderBy,
		filters,
		page,
		pageSize,
	)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if len(conversations) > 0 {
		total = conversations[0].Total
	}

	return r.SendEnvelope(envelope.PageResults{
		Results:    conversations,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})
}

// handleGetConversation retrieves a single conversation by it's UUID.
func handleGetConversation(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conv, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	prev, _ := app.conversation.GetContactPreviousConversations(conv.ContactID, 10)
	previousUUIDs := make([]string, 0, len(prev))
	for _, item := range prev {
		previousUUIDs = append(previousUUIDs, item.UUID)
	}
	allowedPrevious, err := app.conversation.FilterAuthorizedListUUIDs(user.ID, previousUUIDs)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	allowedSet := uuidSet(allowedPrevious)
	visiblePrevious := prev[:0]
	for _, item := range prev {
		if _, ok := allowedSet[item.UUID]; ok {
			visiblePrevious = append(visiblePrevious, item)
		}
	}
	conv.PreviousConversations = filterCurrentPreviousConv(visiblePrevious, conv.UUID)
	allowedReturn, err := app.conversation.CustomerReturnAllowed(user.ID, *conv, func(current cmodels.Conversation, member bool) bool {
		return canReturnCustomerToSupport(user, current, member)
	})
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if conv.InboxChannel == "email" {
		recipient, _ := app.conversation.ResolveReplyRecipient(uuid)
		conv.ReplyRecipient = &recipient
	}
	conv.CanReturnToSupport = allowedReturn
	return r.SendEnvelope(conv)
}

// handleDownloadConversationTranscript sends the conversation transcript as a text file download.
func handleDownloadConversationTranscript(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	private := false
	messages, err := app.conversation.GetAllConversationMessages(uuid, &private, []string{cmodels.MessageIncoming, cmodels.MessageOutgoing}, 0)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	transcript := app.conversation.BuildTranscript(*conversation, messages, time.Now())
	safeRef := stringutil.SanitizeFilename(conversation.ReferenceNumber)
	filename := fmt.Sprintf("transcript-%s.txt", safeRef)
	r.RequestCtx.Response.Header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	r.RequestCtx.Response.Header.Set("X-Content-Type-Options", "nosniff")
	r.RequestCtx.SetContentType("text/plain; charset=utf-8")
	r.RequestCtx.SetBody(transcript)
	return nil
}

// handleGetContactPageVisits returns the recent page visits for the contact of a conversation.
func handleGetContactPageVisits(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conv, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	pages := getPageVisitsFromRedis(app, conv.ContactID)
	return r.SendEnvelope(pages)
}

// handleUpdateConversationAssigneeLastSeen updates the current user's last seen timestamp for a conversation.
func handleUpdateConversationAssigneeLastSeen(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err = app.conversation.UpdateUserLastSeen(uuid, auser.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleMarkConversationAsUnread marks a conversation as unread for the current user.
func handleMarkConversationAsUnread(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err = app.conversation.MarkAsUnread(uuid, auser.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleGetConversationParticipants retrieves participants of a conversation.
func handleGetConversationParticipants(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	p, err := app.conversation.GetConversationParticipants(uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(p)
}

// handleUpdateUserAssignee updates the user assigned to a conversation.
func handleUpdateUserAssignee(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   = assigneeChangeReq{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		app.lo.Error("error decoding assignee change request", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Already assigned?
	if conversation.AssignedUserID.Int == req.AssigneeID {
		return r.SendEnvelope(true)
	}

	if err := app.conversation.UpdateConversationUserAssignee(uuid, req.AssigneeID, user); err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(true)
}

// handleSetUserAssignees replaces a ticket's complete user-assignment list.
func handleSetUserAssignees(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := r.RequestCtx.UserValue("uuid").(string)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	var req assigneesChangeReq
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if _, err := enforceConversationAccess(app, uuid, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	for _, id := range req.AssigneeIDs {
		if _, err := app.user.GetAgent(id, ""); err != nil {
			return sendErrorEnvelope(r, err)
		}
	}
	var expected [][]int
	if req.PreviousAssigneeIDs != nil {
		expected = append(expected, *req.PreviousAssigneeIDs)
	}
	if req.BulkSelection {
		if req.PreviousAssigneeIDs == nil {
			return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "Bulk assignment requires previous_assignee_ids", nil))
		}
		if err := app.conversation.SetBulkConversationUserAssignees(uuid, req.AssigneeIDs, user, *req.PreviousAssigneeIDs); err != nil {
			return sendErrorEnvelope(r, err)
		}
		return r.SendEnvelope(true)
	}
	if err := app.conversation.SetConversationUserAssignees(uuid, req.AssigneeIDs, user, expected...); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleReturnCustomerToSupport uses the same atomic routing service as assignment.
func handleReturnCustomerToSupport(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	uuid := r.RequestCtx.UserValue("uuid").(string)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if _, err = enforceConversationAccess(app, uuid, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err = app.conversation.ReturnCustomerToSupport(uuid, user, func(locked cmodels.Conversation, teamMember bool) bool {
		return canReturnCustomerToSupport(user, locked, teamMember)
	}); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleUpdateTeamAssignee updates the team assigned to a conversation.
func handleUpdateTeamAssignee(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   = teamAssigneeChangeReq{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		app.lo.Error("error decoding team assignee change request", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	assigneeID := req.AssigneeID

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	_, err = app.team.Get(assigneeID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Already assigned?
	if conversation.AssignedTeamID.Int == assigneeID {
		return r.SendEnvelope(true)
	}
	if err := app.conversation.UpdateConversationTeamAssignee(uuid, assigneeID, user); err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(true)
}

// handleUpdateConversationPriority updates the priority of a conversation.
func handleUpdateConversationPriority(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   = priorityUpdateReq{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		app.lo.Error("error decoding priority update request", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	priority := req.Priority
	if priority == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.empty", "name", "`priority`"), nil, envelope.InputError)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.conversation.UpdateConversationPriority(uuid, 0 /**priority_id**/, priority, user); err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(true)
}

// handleUpdateConversationStatus updates the status of a conversation.
func handleUpdateConversationStatus(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   = statusUpdateReq{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		app.lo.Error("error decoding status update request", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	status := req.Status
	snoozedUntil := req.SnoozedUntil

	// Validate inputs
	if status == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.empty", "name", "`status`"), nil, envelope.InputError)
	}
	if snoozedUntil == "" && status == cmodels.StatusSnoozed {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.empty", "name", "`snoozed_until`"), nil, envelope.InputError)
	}
	if status == cmodels.StatusSnoozed {
		_, err := time.ParseDuration(snoozedUntil)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
		}
	}

	// Enforce conversation access.
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Update conversation status.
	if err := app.conversation.UpdateConversationStatus(uuid, 0 /**status_id**/, status, snoozedUntil, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	markAssignmentNotificationRead(app, conversation, user)
	return r.SendEnvelope(true)
}

// handleUpdateConversationtags updates conversation tags.
func handleUpdateConversationtags(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		req   = tagsUpdateReq{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		app.lo.Error("error decoding tags update request", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	tagNames := req.Tags

	// Default to set tags if action is not provided (backwards compatibility).
	action := models.ActionSetTags
	switch req.Action {
	case models.ActionAddTags, models.ActionRemoveTags, models.ActionSetTags:
		action = req.Action
	case "":
	default:
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	user, err := app.user.GetAgent(auser.ID, "")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	conv, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if conv.InboxChannel == "email" && allowedAIAnalysisCaller(fmt.Sprint(r.RequestCtx.UserValue("auth_method")), user.ID, app.aiNoteAgentIDs) {
		if err := app.conversation.CheckAutomaticAIAllowed(uuid); err != nil {
			return sendErrorEnvelope(r, err)
		}
	}

	if r.RequestCtx.UserValue("auth_method") == authMethodAPIKey && slices.Contains(user.Permissions, authzModels.PermConversationsAddSystemTags) {
		err = app.conversation.SetIntegrationConversationTags(uuid, action, tagNames, user)
	} else {
		err = app.conversation.SetConversationTags(uuid, action, tagNames, user)
	}
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleAddVisibleUser adds a user to the visible users list of a conversation.
func handleAddVisibleUser(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
	)

	req := struct {
		UserID int `json:"user_id"`
	}{}

	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, err)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	attrs := map[string]any{}
	_ = json.Unmarshal(conversation.CustomAttributes, &attrs)

	if !canManageConversationVisibility(attrs, user, conversation) {
		return sendErrorEnvelope(
			r,
			envelope.NewError(
				envelope.PermissionError,
				"Only creator can manage visibility",
				nil,
			),
		)
	}

	if err := app.conversation.AddVisibleUser(
		uuid,
		req.UserID,
	); err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(true)
}

// handleRemoveVisibleUser removes a user from the visible users list of a conversation.
func handleRemoveVisibleUser(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
	)

	req := struct {
		UserID int `json:"user_id"`
	}{}

	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, err)
	}

	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	attrs := map[string]any{}
	_ = json.Unmarshal(conversation.CustomAttributes, &attrs)

	if !canManageConversationVisibility(attrs, user, conversation) {
		return sendErrorEnvelope(
			r,
			envelope.NewError(
				envelope.PermissionError,
				"Only creator can manage visibility",
				nil,
			),
		)
	}
	if err := app.conversation.ValidateVisibleUserRemoval(conversation, req.UserID); err != nil {
		return sendErrorEnvelope(r, err)
	}

	assigned, err := app.conversation.IsUserAssigned(uuid, req.UserID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if assigned && !conversation.CustomerTicket {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "Assigned users must be unassigned before visibility can be removed", nil))
	}

	if err := app.conversation.RemoveVisibleUser(
		uuid,
		req.UserID,
	); err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(true)
}

func canManageConversationVisibility(attrs map[string]any, user umodels.User, conversation *cmodels.Conversation) bool {
	if user.HasAdminRole() {
		return true
	}
	if conversation != nil && conversation.InboxAccessMode == "personal" {
		for _, ownerID := range conversation.InboxOwnerUserIDs {
			if int(ownerID) == user.ID {
				return true
			}
		}
		if conversation.InboxOwnerUserID.Valid && conversation.InboxOwnerUserID.Int == user.ID {
			return true
		}
	}
	if customerVisibility, _ := attrs["customer_visibility"].(bool); customerVisibility && slices.Contains(user.Roles, "Kundensupport") {
		return true
	}
	if creatorID, ok := attrs["creator_id"].(float64); ok && int(creatorID) == user.ID {
		return true
	}
	managers, _ := attrs["visibility_managers"].([]any)
	for _, value := range managers {
		if id, ok := value.(float64); ok && int(id) == user.ID {
			return true
		}
	}
	return false
}

// handleUpdateConversationCustomAttributes updates custom attributes of a conversation.
func handleUpdateConversationCustomAttributes(r *fastglue.Request) error {
	var (
		app        = r.Context.(*App)
		attributes = map[string]any{}
		auser      = r.RequestCtx.UserValue("user").(amodels.User)
		uuid       = r.RequestCtx.UserValue("uuid").(string)
	)
	if err := r.Decode(&attributes, ""); err != nil {
		app.lo.Error("error unmarshalling custom attributes JSON", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	if attributes == nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, "Expected an attribute object", nil))
	}

	// Enforce conversation access.
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	for key := range attributes {
		if conversation.IsSystemAttribute(key) {
			return sendErrorEnvelope(r, envelope.NewError(envelope.PermissionError, key+" is read only; use the visibility endpoints", nil))
		}
	}

	// Update custom attributes.
	if err := app.conversation.UpdateConversationCustomAttributes(uuid, attributes); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleUpdateContactCustomAttributes updates custom attributes of a contact.
func handleUpdateContactCustomAttributes(r *fastglue.Request) error {
	var (
		app        = r.Context.(*App)
		attributes = map[string]any{}
		auser      = r.RequestCtx.UserValue("user").(amodels.User)
		uuid       = r.RequestCtx.UserValue("uuid").(string)
	)
	if err := r.Decode(&attributes, ""); err != nil {
		app.lo.Error("error unmarshalling custom attributes JSON", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	// Enforce conversation access.
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	conversation, err := enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.user.SaveCustomAttributes(conversation.ContactID, attributes, false); err != nil {
		return sendErrorEnvelope(r, err)
	}
	// Broadcast update.
	app.conversation.BroadcastContactUpdate(conversation.ContactID, map[string]any{"custom_attributes": attributes})
	return r.SendEnvelope(true)
}

// enforceConversationAccess fetches the conversation and checks if the user has access to it.
func enforceConversationAccess(app *App, uuid string, user umodels.User) (*cmodels.Conversation, error) {
	currentUser, err := app.user.GetAgent(user.ID, "")
	if err != nil {
		return nil, err
	}
	if !currentUser.Enabled {
		return nil, envelope.NewError(envelope.PermissionError, "Permission denied", nil)
	}
	conversation, err := app.conversation.GetConversation(0, uuid, "")
	if err != nil {
		return nil, err
	}
	allowed, err := app.authz.EnforceConversationAccess(currentUser, conversation)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, envelope.NewError(envelope.PermissionError, "Permission denied", nil)
	}
	return &conversation, nil
}

// handleRemoveUserAssignee removes the user assigned to a conversation.
func handleRemoveUserAssignee(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err = app.conversation.RemoveConversationAssignee(uuid, "user", user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleRemoveTeamAssignee removes the team assigned to a conversation.
func handleRemoveTeamAssignee(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	_, err = enforceConversationAccess(app, uuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err = app.conversation.RemoveConversationAssignee(uuid, "team", user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// filterCurrentPreviousConv removes the current conversation from the list of previous conversations.
func filterCurrentPreviousConv(convs []cmodels.PreviousConversation, uuid string) []cmodels.PreviousConversation {
	for i, c := range convs {
		if c.UUID == uuid {
			return append(convs[:i], convs[i+1:]...)
		}
	}
	return []cmodels.PreviousConversation{}
}

// handleCreateConversation creates a new conversation and sends a message to it.
func handleCreateConversation(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   = createConversationRequest{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		app.lo.Error("error decoding create conversation request", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	req.Email = strings.ToLower(strings.TrimSpace(req.Email))

	if err := validateCreateConversationRequest(&req, app, auser.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}

	email := req.Email
	to := []string{email}
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	contact := umodels.User{
		Email:            null.StringFrom(email),
		FirstName:        req.FirstName,
		LastName:         req.LastName,
		ExternalUserID:   null.NewString(req.ExternalUserID, req.ExternalUserID != ""),
		CustomAttributes: json.RawMessage(`{}`),
	}
	teamOnly := req.internalTeamOnly()
	if !teamOnly {
		canWriteContacts, err := app.authz.Enforce(user, "contacts", "write")
		if err != nil {
			app.lo.Error("error checking permission", "error", err)
			return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
		}
		policy := umodels.ContactReuse
		if canWriteContacts && !req.ReuseContact {
			policy = umodels.ContactSync
		}
		if err := app.user.ResolveContact(&contact, policy); err != nil {
			return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
		}
		// A contact matched by external ID keeps its stored email as the recipient.
		if policy == umodels.ContactReuse && contact.Email.String != "" {
			to = []string{contact.Email.String}
		}
	}

	// Private ticket metadata
	if req.CustomAttributes == nil {
		req.CustomAttributes = map[string]any{}
	}

	if private, ok := req.CustomAttributes["private"].(bool); ok && private {

		visibleUsers := []int{auser.ID}

		if req.AssignedAgentID > 0 && req.AssignedAgentID != auser.ID && !req.BulkSelection {
			visibleUsers = append(visibleUsers, req.AssignedAgentID)
		}

		req.CustomAttributes["creator_id"] = auser.ID
		req.CustomAttributes["visible_users"] = visibleUsers
	}

	app.lo.Info(
		"PRIVATE DEBUG",
		"assigned_agent", req.AssignedAgentID,
		"assigned_team", req.AssignedTeamID,
	)

	// Create conversation first.
	conversationID, conversationUUID, err := app.conversation.CreateConversation(
		contact.ID,
		req.InboxID,
		"",         /** last_message **/
		time.Now(), /** last_message_at **/
		req.Subject,
		true, /** append reference number to subject? **/
		nil,
		req.CustomAttributes,
		0, 0,
	)
	if err != nil {
		app.lo.Error("error creating conversation", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	if err := app.conversation.AddSystemTags(conversationUUID, []string{"🏢Intern"}); err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Get media for the attachment ids, skip any already associated with a model.
	media, err := getUnassociatedMedia(app, req.Attachments, user.ID, conversationUUID)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}

	app.lo.Info(
		"CREATE INTERNAL DEBUG",
		"agent_id", req.AssignedAgentID,
		"team_id", req.AssignedTeamID,
	)

	// Assign team first, it clears any assigned agent.
	if req.AssignedTeamID > 0 {
		if err := app.conversation.UpdateConversationTeamAssignee(conversationUUID, req.AssignedTeamID, user); err != nil {
			_ = app.conversation.DeleteConversation(conversationUUID)
			return sendErrorEnvelope(r, err)
		}
	}
	if req.AssignedAgentIDs != nil {
		var assignErr error
		if req.BulkSelection {
			assignErr = app.conversation.SetBulkConversationUserAssignees(conversationUUID, req.AssignedAgentIDs, user, []int{})
		} else {
			assignErr = app.conversation.SetConversationUserAssignees(conversationUUID, req.AssignedAgentIDs, user)
		}
		if assignErr != nil {
			_ = app.conversation.DeleteConversation(conversationUUID)
			return sendErrorEnvelope(r, assignErr)
		}
	} else if req.AssignedAgentID > 0 {
		if err := app.conversation.UpdateConversationUserAssignee(conversationUUID, req.AssignedAgentID, user); err != nil {
			_ = app.conversation.DeleteConversation(conversationUUID)
			return sendErrorEnvelope(r, err)
		}
	}

	// A team assignment is not an email recipient. Persist a normal internal
	// message without queueing transport or publishing email-message webhooks.
	if teamOnly {
		if _, err := app.conversation.StoreInternalMessage(media, auser.ID, conversationUUID, req.Content); err != nil {
			_ = app.conversation.DeleteConversation(conversationUUID)
			return sendErrorEnvelope(r, err)
		}
		if c, err := app.conversation.GetConversation(0, conversationUUID, ""); err == nil {
			app.webhook.TriggerEvent(wmodels.EventConversationCreated, c)
		}
	} else {
		// Send initial message based on the initiator of conversation.
		switch req.Initiator {
		case umodels.UserTypeAgent:
			// Queue reply.
			if _, err := app.conversation.QueueReply(media, req.InboxID, auser.ID /**sender_id**/, contact.ID, conversationUUID, req.Content, to, nil /**cc**/, nil /**bcc**/, map[string]any{} /**meta**/); err != nil {
				// Delete the conversation if msg queue fails.
				if err := app.conversation.DeleteConversation(conversationUUID); err != nil {
					app.lo.Error("error deleting conversation", "error", err)
				}
				return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.errorSendingMessage"), nil))
			}
			// Trigger webhook for agent-initiated conversation, for contact intitiated the incoming message hooks handle it.
			if c, err := app.conversation.GetConversation(0, conversationUUID, ""); err == nil {
				app.webhook.TriggerEvent(wmodels.EventConversationCreated, c)
			}
		case umodels.UserTypeContact:
			// Create contact message.
			if _, err := app.conversation.CreateContactMessage(media, contact.ID, conversationUUID, req.Content, cmodels.ContentTypeHTML, true); err != nil {
				// Delete the conversation if message creation fails.
				if err := app.conversation.DeleteConversation(conversationUUID); err != nil {
					app.lo.Error("error deleting conversation", "error", err)
				}
				return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.errorSendingMessage"), nil))
			}
		default:
			// Guard anyway.
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
		}
	}
	conversation, _ := app.conversation.GetConversation(conversationID, "", "")
	return r.SendEnvelope(conversation)
}

func validateCreateConversationRequest(req *createConversationRequest, app *App, actorID int) error {
	if err := validateCreateSystemAttributes(*req); err != nil {
		return err
	}
	internal, _ := req.CustomAttributes["internal"].(bool)
	if req.AssignedAgentIDs != nil || req.BulkSelection {
		if !internal || len(req.AssignedAgentIDs) == 0 {
			return notificationInput("Multiple employee assignments require an internal ticket and employees")
		}
		unique := []int{}
		for _, id := range req.AssignedAgentIDs {
			if id <= 0 {
				return notificationInput("Invalid employee")
			}
			if !slices.Contains(unique, id) {
				unique = append(unique, id)
			}
			agent, err := app.user.GetAgent(id, "")
			if err != nil {
				return err
			}
			if !agent.Enabled || agent.Type != umodels.UserTypeAgent || (req.BulkSelection && !slices.Contains(agent.Permissions, "conversations:read")) {
				return notificationInput("Employees must be active and eligible")
			}
		}
		req.AssignedAgentIDs = unique
		if req.AssignedAgentID != 0 && req.AssignedAgentID != unique[0] {
			return notificationInput("Conflicting primary employee")
		}
		req.AssignedAgentID = unique[0]
	}
	if internal {
		if err := prepareInternalConversation(req, app, actorID); err != nil {
			return err
		}
	}
	if req.InboxID <= 0 {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`inbox_id`"), nil)
	}
	if req.Content == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`content`"), nil)
	}
	if !req.internalTeamOnly() {
		if req.Email == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`contact_email`"), nil)
		}
		if req.FirstName == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`first_name`"), nil)
		}
		if !stringutil.ValidEmail(req.Email) {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidEmail"), nil)
		}
	}
	if req.internalTeamOnly() && req.Initiator != umodels.UserTypeAgent {
		return notificationInput("Internal team messages must be authored by the creating agent")
	}
	if req.Initiator != umodels.UserTypeContact && req.Initiator != umodels.UserTypeAgent {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Check if inbox exists and is enabled.
	inbox, err := app.inbox.GetDBRecord(req.InboxID)
	if err != nil {
		return err
	}
	if !inbox.Enabled {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.disabled"), nil)
	}
	if inbox.Channel != "email" {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Internal creation has already passed the same private/assignment checks.
	if private, _ := req.CustomAttributes["private"].(bool); private && !internal {
		if err := validatePrivateConversationCreate(*req, app, actorID, inbox.AccessMode); err != nil {
			return err
		}
	}

	// System flags were validated above and never depend on attribute definitions.
	// Retain the existing filtering behavior for ordinary custom attributes.
	if len(req.CustomAttributes) > 0 {
		attrs, err := app.customAttribute.GetAll("conversation")
		if err != nil {
			return err
		}
		validKeys := make(map[string]struct{}, len(attrs))
		for _, a := range attrs {
			validKeys[a.Key] = struct{}{}
		}
		for key := range req.CustomAttributes {
			if _, ok := validKeys[key]; !ok && !conversation.IsSystemAttribute(key) {
				delete(req.CustomAttributes, key)
			}
		}
	}

	return nil
}

// Dedicated return authority does not grant arbitrary assignment/status writes.
func canReturnCustomerToSupport(user umodels.User, conversation cmodels.Conversation, teamMember bool) bool {
	if !user.Enabled || !slices.Contains(user.Permissions, "conversations:read") || !conversation.CustomerTicket || !conversation.CustomerRedistributed || !authz.CanReadConversation(user, conversation) {
		return false
	}
	var names []string
	if json.Unmarshal(conversation.Tags.JSON, &names) != nil || slices.Contains(names, "🗑Spam") {
		return false
	}
	var attrs map[string]any
	if json.Unmarshal(conversation.CustomAttributes, &attrs) != nil {
		return false
	}
	if canManageConversationVisibility(attrs, user, &conversation) {
		return true
	}
	allWrites := true
	for _, permission := range []string{"conversations:update_team_assignee", "conversations:update_user_assignee", "conversations:update_status"} {
		allWrites = allWrites && slices.Contains(user.Permissions, permission)
	}
	if allWrites {
		return true
	}
	if slices.Contains(conversation.AssignedUserIDs, int64(user.ID)) || (conversation.AssignedUserID.Valid && conversation.AssignedUserID.Int == user.ID) {
		return true
	}
	return teamMember && (slices.Contains(user.Permissions, "conversations:read_team_all") || (len(conversation.AssignedUserIDs) == 0 && !conversation.AssignedUserID.Valid && slices.Contains(user.Permissions, "conversations:read_team_inbox")))
}

// Derived only from validated system attributes and assignments, never a
// client-selectable message type or transport bypass.
func (req createConversationRequest) internalTeamOnly() bool {
	internal, _ := req.CustomAttributes["internal"].(bool)
	return internal && req.AssignedAgentID == 0 && req.AssignedTeamID > 0
}
