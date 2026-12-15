package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/jmoiron/sqlx/types"
	"github.com/zerodha/logf"
)

const (
	toolSearchArticles = "search_articles"

	maxToolResponseBytes = 1 << 20

	// maxToolResultChars caps tool output fed to the model so a large response can't blow the context window.
	maxToolResultChars = 64 << 10

	maxToolNameLen = 64
)

var (
	// toolNameFormat must stay in sync with the ai_tools.name DB check constraint.
	toolNameFormat = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

	// reservedToolNames are built-in tool names (including the autonomous assistant's, see
	// internal/aiagent/tools.go) custom tools may not use: a colliding custom tool would be
	// silently replaced by the built-in in the agent loop's registry.
	reservedToolNames = map[string]bool{
		toolSearchArticles:           true,
		"search_knowledge_base":      true,
		"hand_off_to_human":          true,
		"resolve":                    true,
		"get_previous_conversations": true,
		"send_email_verification":    true,
		"check_email_verification":   true,
		"set_contact_email":          true,
	}

	// allowedToolMethods are the HTTP methods a custom tool may use: GET reads, POST writes.
	allowedToolMethods = map[string]bool{http.MethodGet: true, http.MethodPost: true}

	searchArticlesParams = types.JSONText(`{
		"type": "object",
		"properties": {
			"query": {
				"type": "string",
				"description": "The natural-language search query to find relevant knowledge base content."
			}
		},
		"required": ["query"]
	}`)

	// defaultToolParams is used when an admin defines a custom tool without a JSON schema.
	defaultToolParams = types.JSONText(`{
		"type": "object",
		"properties": {
			"input": {
				"type": "string",
				"description": "Input passed to the tool."
			}
		}
	}`)
)

// Tool is a callable the agent loop can invoke. Its schema is advertised to the model.
type Tool interface {
	Name() string
	Description() string
	Parameters() types.JSONText
	Execute(ctx context.Context, args string) (string, error)
}

// searchArticlesTool is the built-in retrieval tool over embedded articles + snippets.
type searchArticlesTool struct {
	m *Manager
}

func (t *searchArticlesTool) Name() string { return toolSearchArticles }

func (t *searchArticlesTool) Description() string {
	return "Search the knowledge base snippets and help center articles for information relevant to the customer's question. Returns the most relevant content chunks."
}

func (t *searchArticlesTool) Parameters() types.JSONText { return searchArticlesParams }

func (t *searchArticlesTool) Execute(ctx context.Context, args string) (string, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	if strings.TrimSpace(in.Query) == "" {
		return "No query provided.", nil
	}

	results, err := t.m.Search(ctx, in.Query, 5)
	if err != nil {
		return "", err
	}
	if len(results) == 0 {
		return "No relevant articles found in the knowledge base.", nil
	}

	var b strings.Builder
	for i, r := range results {
		fmt.Fprintf(&b, "[%d] (relevance %.2f)\n%s\n\n", i+1, r.Score, r.ChunkText)
	}
	return b.String(), nil
}

// ToolContext is per-run context injected into custom tool calls server-side. It is never part
// of the model-facing schema, so the model cannot see or spoof it (e.g. the contact's identity).
type ToolContext struct {
	ContactID         int
	ContactExternalID string
	ContactType       string
	ConversationUUID  string
	InboxID           int
	// ContactEmail is evaluated live per tool call (never snapshotted) so a contact whose email is
	// set or corrected mid-turn is identified by the current address, not the one at run start.
	ContactEmail func() string
	// Verified is evaluated live per tool call (never snapshotted) so a contact who verifies
	// mid-turn passes on the same turn. A nil func is treated as unverified (fail closed).
	Verified func() bool
}

func (c ToolContext) verified() bool { return c.Verified != nil && c.Verified() }

func (c ToolContext) contactEmail() string {
	if c.ContactEmail == nil {
		return ""
	}
	return c.ContactEmail()
}

// httpTool is an admin-defined custom tool that calls an external HTTP endpoint.
type httpTool struct {
	tool          models.Tool
	encryptionKey string
	lo            *logf.Logger
	client        *http.Client
	tctx          ToolContext
}

func newHTTPTool(t models.Tool, encryptionKey string, lo *logf.Logger, client *http.Client, tctx ToolContext) *httpTool {
	return &httpTool{
		tool:          t,
		encryptionKey: encryptionKey,
		lo:            lo,
		client:        client,
		tctx:          tctx,
	}
}

func (t *httpTool) Name() string { return t.tool.Name }

func (t *httpTool) Description() string { return t.tool.Description }

func (t *httpTool) Parameters() types.JSONText {
	if len(t.tool.Parameters) == 0 || strings.TrimSpace(string(t.tool.Parameters)) == "{}" {
		return defaultToolParams
	}
	return t.tool.Parameters
}

func (t *httpTool) Execute(ctx context.Context, args string) (string, error) {
	if t.tool.RequiresVerification && !t.tctx.verified() {
		t.lo.Debug("custom tool blocked, contact not verified", "component", "custom_tool")
		return "The contact is not verified. Call send_email_verification first, then ask them for the code and call check_email_verification before retrying this tool.", nil
	}

	method := strings.ToUpper(t.tool.Method)
	if method == "" {
		method = http.MethodPost
	}
	if !allowedToolMethods[method] {
		return t.fail(&providerFailure{category: providerInvalidConfiguration})
	}

	// GET carries no body, so the model's arguments go on the query string; other methods send them as
	// the JSON body.
	url := t.tool.URL
	parsed, err := neturl.Parse(url)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return t.fail(&providerFailure{category: providerInvalidConfiguration})
	}
	var bodyReader io.Reader
	if method == http.MethodGet {
		u := parsed
		q, err := argsToQuery(args, u.Query())
		if err != nil {
			return t.fail(&providerFailure{category: providerInvalidRequest})
		}
		if q != "" {
			if u.RawQuery != "" {
				u.RawQuery += "&" + q
			} else {
				u.RawQuery = q
			}
			url = u.String()
		}
	} else {
		bodyReader = bytes.NewBufferString(args)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return t.fail(&providerFailure{category: providerInvalidRequest})
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	auth, err := parseToolAuth(t.tool.Auth)
	if err != nil {
		return t.fail(&providerFailure{category: providerInvalidConfiguration})
	}
	for _, h := range auth.Headers {
		// Stored tool credentials are encrypted by prepareToolAuth. In particular,
		// a blank, masked or legacy plaintext value is not proof of usable auth.
		if !crypto.IsEncrypted(h.Value) {
			return t.fail(&providerFailure{category: providerInvalidConfiguration})
		}
		value, err := crypto.Decrypt(h.Value, t.encryptionKey)
		if err != nil || strings.TrimSpace(value) == "" || !validToolHeaderValue(value) {
			return t.fail(&providerFailure{category: providerInvalidConfiguration})
		}
		req.Header.Set(h.Key, value)
	}

	// Inject the contact's identity so tools (e.g. a CRM lookup) know who this is. Server-side
	// only, never advertised to the model. The verified header is always sent (defaulting to
	// false) so a tool can distinguish an OTP-verified contact from a self-claimed one.
	if t.tctx.ContactID != 0 {
		req.Header.Set("X-Libredesk-Contact-Id", strconv.Itoa(t.tctx.ContactID))
	}
	if t.tctx.ContactExternalID != "" {
		req.Header.Set("X-Libredesk-Contact-External-Id", t.tctx.ContactExternalID)
	}
	if t.tctx.ContactType != "" {
		req.Header.Set("X-Libredesk-Contact-Type", t.tctx.ContactType)
	}
	if email := t.tctx.contactEmail(); email != "" {
		req.Header.Set("X-Libredesk-Contact-Email", email)
	}
	req.Header.Set("X-Libredesk-Contact-Verified", strconv.FormatBool(t.tctx.verified()))
	if t.tctx.ConversationUUID != "" {
		req.Header.Set("X-Libredesk-Conversation-UUID", t.tctx.ConversationUUID)
	}
	if t.tctx.InboxID != 0 {
		req.Header.Set("X-Libredesk-Inbox-Id", strconv.Itoa(t.tctx.InboxID))
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return t.fail(transportProviderFailure(err, false))
	}
	defer resp.Body.Close()

	// Error bodies are untrusted technical failures, never successful tool data
	// for the next model turn. Do not read or retain them.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		category := providerInvalidResponse
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			category = providerAuthentication
		case resp.StatusCode == http.StatusForbidden:
			category = providerPermission
		case resp.StatusCode == http.StatusTooManyRequests:
			category = providerRateLimit
		case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusGatewayTimeout:
			category = providerTimeout
		case resp.StatusCode >= 500 && resp.StatusCode <= 599:
			category = providerUnavailable
		case resp.StatusCode >= 400 && resp.StatusCode <= 499:
			category = providerInvalidRequest
		}
		return t.fail(&providerFailure{category: category, status: resp.StatusCode})
	}
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxToolResponseBytes))
	if err != nil {
		failure := transportProviderFailure(err, false)
		if failure.category == providerConnection {
			failure.category = providerInvalidResponse
		}
		return t.fail(failure)
	}
	body := string(out)
	if len(body) > maxToolResultChars {
		body = trimToRuneBoundary(body, maxToolResultChars) + "\n[tool response truncated]"
	}
	return body, nil
}

// Reuse the provider's safe error representation without retaining any cause.
// Tool failures have their own component label, never a URL, tool/header name,
// argument, body or arbitrary error field. There are deliberately no retries.
func (t *httpTool) fail(failure *providerFailure) (string, error) {
	fields := []any{"component", "custom_tool", "category", string(failure.category)}
	if failure.status >= 100 && failure.status <= 599 {
		fields = append(fields, "http_status", failure.status)
	} else {
		failure.status = 0
	}
	t.lo.Error("custom tool request failed", fields...)
	return "", failure
}

// buildToolRegistry assembles the tools advertised to the model; earlier registrations win, so custom tools (restricted to allowedToolIDs, empty loads none) can't shadow built-ins.
func (m *Manager) buildToolRegistry(tctx ToolContext, allowedToolIDs []int, includeBuiltinSearch bool, extra []Tool) (map[string]Tool, []models.ToolDef, error) {
	registry := map[string]Tool{}
	var defs []models.ToolDef

	register := func(t Tool) {
		if _, exists := registry[t.Name()]; exists {
			m.lo.Warn("skipping tool that collides with an already-registered tool", "name", t.Name())
			return
		}
		registry[t.Name()] = t
		defs = append(defs, toolDef(t))
	}

	if includeBuiltinSearch {
		register(&searchArticlesTool{m: m})
	}
	for _, t := range extra {
		register(t)
	}

	if len(allowedToolIDs) == 0 {
		return registry, defs, nil
	}

	customTools, err := m.GetEnabledToolsByIDs(allowedToolIDs)
	if err != nil {
		return nil, nil, err
	}
	for _, ct := range customTools {
		register(newHTTPTool(ct, m.encryptionKey, m.lo, m.toolHTTPClient, tctx))
	}
	return registry, defs, nil
}

// argsToQuery flattens the model's JSON argument object into a URL query string, JSON-encoding any
// non-scalar values and dropping keys already pinned in the tool URL. A blank or "{}" args string yields an empty query.
func argsToQuery(args string, pinned neturl.Values) (string, error) {
	args = strings.TrimSpace(args)
	if args == "" || args == "{}" {
		return "", nil
	}
	dec := json.NewDecoder(strings.NewReader(args))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	q := neturl.Values{}
	for k, v := range m {
		if _, ok := pinned[k]; ok {
			continue
		}
		switch val := v.(type) {
		case nil:
			continue
		case string:
			q.Set(k, val)
		case json.Number:
			q.Set(k, val.String())
		case bool:
			q.Set(k, fmt.Sprintf("%v", val))
		default:
			b, err := json.Marshal(val)
			if err != nil {
				return "", fmt.Errorf("encoding argument %q: %w", k, err)
			}
			q.Set(k, string(b))
		}
	}
	return q.Encode(), nil
}

func toolDef(t Tool) models.ToolDef {
	return models.ToolDef{
		Type: "function",
		Function: models.ToolFunction{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters(),
		},
	}
}
