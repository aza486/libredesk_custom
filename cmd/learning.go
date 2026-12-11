package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/aiassist"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/learning"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

// initLearning validates local configuration synchronously, but never probes an
// integration database on the core startup path. Pools reconnect on demand.
func initLearning(ctx context.Context, lo *logf.Logger) (*learning.Manager, func()) {
	return initLearningWithPools(ctx, lo, openLearningPool)
}

// Pool construction is injectable for offline startup/lifecycle regression tests.
func initLearningWithPools(ctx context.Context, lo *logf.Logger, openPool func(string, int) (*sqlx.DB, error)) (*learning.Manager, func()) {
	dsn := ko.String("ai_learning.database_dsn")
	enabled := ko.Bool("ai_learning.case_publisher_enabled")
	endpoint, token := ko.String("ai_learning.embedding_endpoint"), ko.String("ai_learning.embedding_token")
	if dsn == "" {
		if enabled || endpoint != "" || token != "" {
			logLearningFatal(lo, "case_config", &learning.AvailabilityError{State: learning.ConfigurationError})
		}
		reportLearningAvailability(lo, "learning", learning.NotConfigured)
		reportLearningAvailability(lo, "publisher", learning.NotConfigured)
		return nil, func() {}
	}
	var embed learning.Embedder
	if endpoint != "" || token != "" {
		client, err := aiassist.New(endpoint, token)
		if err != nil {
			logLearningFatal(lo, "embedding_config", err)
		}
		embed = newLearningEmbedder(client)
	}
	if err := validateCasePublisherConfig(enabled, ko.String("ai_learning.case_publisher_database_dsn"), embed); err != nil {
		logLearningFatal(lo, "case_config", &learning.AvailabilityError{State: learning.ConfigurationError})
	}
	db, err := openPool(dsn, 4)
	if err != nil {
		logLearningFatal(lo, "database_open", err)
	}
	publisher, publisherDB, err := initLearningCasePublisher(lo, embed, openPool)
	if err != nil {
		db.Close()
		logLearningFatal(lo, "case_config", &learning.AvailabilityError{State: learning.ConfigurationError})
	}
	availability := learning.NewAvailability(func(ctx context.Context) error {
		return learning.CheckLearningDatabase(ctx, db)
	}, func(state learning.AvailabilityState) { reportLearningAvailability(lo, "learning", state) })
	m := &learning.Manager{DB: db, Embed: embed, Availability: availability,
		ReportFailure: func(stage string, err error) { reportLearningFailure(lo, stage, err) }}
	workers := []func(context.Context){m.Run}
	if publisher != nil {
		workers = append(workers, publisher.Run)
	}
	stop := learning.StartWorkers(ctx, workers, func() {
		db.Close()
		if publisherDB != nil {
			publisherDB.Close()
		}
	})
	return m, stop
}

// Parsing the connector is local and eager; sqlx.Open alone may defer invalid
// DSN detection until dialing. No DSN/error strings are ever passed to logs.
func openLearningPool(dsn string, maxOpen int) (*sqlx.DB, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, &learning.AvailabilityError{State: learning.ConfigurationError}
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, &learning.AvailabilityError{State: learning.ConfigurationError}
	}
	db := sqlx.NewDb(sql.OpenDB(connector), "postgres")
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)
	return db, nil
}

func logLearningFatal(lo *logf.Logger, stage string, err error) {
	reportLearningFailure(lo, stage, err)
	panic("invalid ai_learning configuration; credentials withheld")
}
func handleLearning(r *fastglue.Request) error           { return handleLearningRequest(r, false) }
func handleLearningCaseReview(r *fastglue.Request) error { return handleLearningRequest(r, true) }
func handleLearningRequest(r *fastglue.Request, caseReview bool) error {
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	app := r.Context.(*App)
	caller, ok := r.RequestCtx.UserValue("user").(amodels.User)
	if !ok || r.RequestCtx.UserValue("auth_method") != authMethodSession {
		return r.SendErrorEnvelope(403, "Mitarbeiter-Sitzung erforderlich.", nil, envelope.PermissionError)
	}
	user, err := app.user.GetAgentCachedOrLoad(caller.ID)
	if err != nil {
		return r.SendErrorEnvelope(403, "Aktiver Mitarbeiter erforderlich.", nil, envelope.PermissionError)
	}
	if !user.Enabled || user.Type != "agent" || user.IsSystemUser() || !learningAllowed(user.HasAdminRole(), user.Permissions) {
		return r.SendErrorEnvelope(403, "Keine Berechtigung für KI-Lernverwaltung.", nil, envelope.PermissionError)
	}
	if app.learning == nil {
		return r.SendErrorEnvelope(503, "KI-Lernverwaltung ist noch nicht konfiguriert.", nil, envelope.GeneralError)
	}
	ctx, cancel := context.WithTimeout(app.ctx, 40*time.Second)
	defer cancel()
	if app.learning.Availability != nil {
		if err := app.learning.Availability.Check(ctx); err != nil {
			return learningResult(r, nil, err)
		}
	}
	// Copy: authorization and context belong to this request, never a global user store.
	view := *app.learning
	view.View = learningView(app, user)
	id, _ := r.RequestCtx.UserValue("id").(string)
	if string(r.RequestCtx.Method()) == "GET" {
		if id != "" {
			item, e := view.Get(ctx, id)
			return learningResult(r, item, e)
		}
		args := r.RequestCtx.QueryArgs()
		page := 1
		if args.Has("page") {
			page, err = strconv.Atoi(string(args.Peek("page")))
			if err != nil {
				return learningResult(r, nil, learning.ErrInput)
			}
		}
		result, e := view.List(ctx, learning.Filter{Tab: string(args.Peek("tab")), Type: string(args.Peek("type")), Status: string(args.Peek("status")), Page: page})
		return learningResult(r, result, e)
	}
	if caseReview {
		var req learning.CaseDecision
		if err = decodeLearningCaseDecision(r.RequestCtx.PostBody(), &req); err != nil {
			return learningResult(r, nil, err)
		}
		revision, e := view.ReviewCase(ctx, id, strconv.Itoa(user.ID), req)
		return learningResult(r, map[string]any{"id": id, "revision": revision}, e)
	}
	var req learning.Decision
	if err = decodeLearningDecision(r.RequestCtx.PostBody(), &req); err != nil {
		return learningResult(r, nil, err)
	}
	result, e := view.Decide(ctx, id, strconv.Itoa(user.ID), req)
	return learningResult(r, map[string]string{"id": result}, e)
}
func learningAllowed(admin bool, permissions []string) bool {
	if admin {
		return true
	}
	for _, p := range permissions {
		if p == "ai_learning:manage" {
			return true
		}
	}
	return false
}
func learningResult(r *fastglue.Request, data any, err error) error {
	switch {
	case err == nil:
		return r.SendEnvelope(data)
	case errors.Is(err, learning.ErrForbidden):
		return r.SendErrorEnvelope(403, "Kein Zugriff auf die zugrunde liegende Konversation.", nil, envelope.PermissionError)
	case errors.Is(err, learning.ErrInput):
		if learning.DiagnosticCode(err) != "" {
			if app, ok := r.Context.(*App); ok {
				reportLearningFailure(app.lo, "review_validation", err)
			}
		}
		return r.SendErrorEnvelope(400, "Vorschlag kann nicht sicher übernommen werden.", nil, envelope.InputError)
	case errors.Is(err, learning.ErrConflict):
		return r.SendErrorEnvelope(409, "Eintrag geändert oder Aktion nicht zulässig. Bitte neu laden.", nil, envelope.InputError)
	case errors.Is(err, sql.ErrNoRows):
		return r.SendErrorEnvelope(404, "Lerninhalt nicht gefunden.", nil, envelope.InputError)
	default:
		var unavailable *learning.AvailabilityError
		if errors.As(err, &unavailable) {
			message := "Lernverwaltung vorübergehend nicht verfügbar. Keine Freigabe bestätigt."
			if unavailable.State != learning.TemporarilyUnavailable {
				message = "Lernverwaltung wegen eines Konfigurations- oder Initialisierungsfehlers nicht verfügbar. Keine Freigabe bestätigt."
			}
			return r.SendErrorEnvelope(503, message, nil, envelope.GeneralError)
		}
		if app, ok := r.Context.(*App); ok {
			if app.learning != nil && app.learning.Availability != nil {
				app.learning.Availability.ObserveDatabaseError(err)
				if state := app.learning.Availability.State(); state != learning.Available {
					return learningResult(r, nil, &learning.AvailabilityError{State: state})
				}
			} else {
				reportLearningFailure(app.lo, "review_request", err)
			}
		}
		return r.SendErrorEnvelope(503, "Lernverwaltung vorübergehend nicht verfügbar. Keine Freigabe bestätigt.", nil, envelope.GeneralError)
	}
}

func decodeLearningDecision(body []byte, req *learning.Decision) error {
	if !utf8.Valid(body) || len(body) > 1024 || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		return learning.ErrInput
	}
	var wire struct {
		Action   string `json:"action"`
		Revision *int64 `json:"revision"`
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&wire) != nil || d.Decode(new(any)) != io.EOF || wire.Revision == nil || *wire.Revision < 0 {
		return learning.ErrInput
	}
	req.Action = wire.Action
	req.Revision = *wire.Revision
	return nil
}

func decodeLearningCaseDecision(body []byte, req *learning.CaseDecision) error {
	if !utf8.Valid(body) || len(body) > 1024 || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		return learning.ErrInput
	}
	var wire struct {
		Action   string              `json:"action"`
		Revision *int64              `json:"revision"`
		Checks   learning.CaseChecks `json:"checks"`
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&wire) != nil || d.Decode(new(any)) != io.EOF || wire.Revision == nil || *wire.Revision < 0 {
		return learning.ErrInput
	}
	*req = learning.CaseDecision{Action: wire.Action, Revision: *wire.Revision, Checks: wire.Checks}
	return nil
}

func learningView(app *App, user umodels.User) func(context.Context, *learning.Item) error {
	return func(_ context.Context, item *learning.Item) error {
		var refs struct {
			Original       string `json:"original_message_uuid"`
			Outgoing       string `json:"outgoing_message_uuid"`
			AgentID        string `json:"case_source_agent_id"`
			ResponseSource string `json:"case_response_source"`
		}
		if json.Unmarshal(item.Provenance, &refs) != nil {
			return learning.ErrForbidden
		}
		if _, e := uuid.Parse(refs.Original); e != nil {
			return learning.ErrForbidden
		}
		if _, e := uuid.Parse(refs.Outgoing); e != nil {
			return learning.ErrForbidden
		}
		if app.conversation == nil || app.authz == nil {
			return learning.ErrForbidden
		}
		original, e := app.conversation.GetMessage(refs.Original)
		if e != nil || original.Private || original.Type != "incoming" || original.SenderType != "contact" {
			return learning.ErrForbidden
		}
		if _, e = enforceConversationAccess(app, original.ConversationUUID, user); e != nil {
			return learning.ErrForbidden
		}
		outgoing, e := app.conversation.GetMessage(refs.Outgoing)
		if e != nil || outgoing.Private || outgoing.Type != "outgoing" || outgoing.SenderType != "agent" || outgoing.Status != "sent" || outgoing.ConversationUUID != original.ConversationUUID {
			return learning.ErrForbidden
		}
		if item.Content.Type == "case_example" {
			agentID, err := strconv.Atoi(refs.AgentID)
			if err != nil || agentID <= 0 || outgoing.SenderID != agentID || refs.ResponseSource != "human" || item.SentAnswer == "" {
				return learning.ErrForbidden
			}
		}
		var originalMeta, outgoingMeta map[string]json.RawMessage
		if json.Unmarshal(original.Meta, &originalMeta) != nil || json.Unmarshal(outgoing.Meta, &outgoingMeta) != nil {
			return learning.ErrForbidden
		}
		if _, deleted := originalMeta["deleted_at"]; deleted {
			return learning.ErrForbidden
		}
		if _, deleted := outgoingMeta["deleted_at"]; deleted {
			return learning.ErrForbidden
		}
		if item.Content.Type == "case_example" {
			if raw, exists := outgoingMeta["ai_response"]; exists {
				var provenance responseProvenance
				if json.Unmarshal(raw, &provenance) != nil || provenance.Source != "human" || provenance.SourceUUID != refs.Original {
					return learning.ErrForbidden
				}
			}
			if raw, exists := outgoingMeta["response_source"]; exists {
				var source string
				if json.Unmarshal(raw, &source) != nil || source != "human" {
					return learning.ErrForbidden
				}
			}
		}
		for _, key := range []string{"reply_to_message_uuid", "ai_feedback_original_message_uuid"} {
			if raw, exists := outgoingMeta[key]; exists {
				var source string
				if json.Unmarshal(raw, &source) != nil || source != refs.Original {
					return learning.ErrForbidden
				}
			}
		}
		item.Context = &learning.DisplayContext{Question: stringutil.HTML2Text(original.Content), Answer: stringutil.HTML2Text(item.SentAnswer)}
		item.SentAnswer = ""
		return nil
	}
}
