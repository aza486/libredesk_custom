package ai

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx"
	"github.com/jmoiron/sqlx/types"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

const toolPrivate = "SYNTHETIC_TOOL_SECRET SYNTHETIC_TOOL_PII SYNTHETIC_TOOL_PROMPT SYNTHETIC_TOOL_BODY"

type toolSecurityTransport func(*http.Request) (*http.Response, error)

func (f toolSecurityTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func securityTool(transport toolSecurityTransport) (*httpTool, *bytes.Buffer) {
	logs := new(bytes.Buffer)
	lo := logf.New(logf.Opts{Writer: logs, Level: logf.DebugLevel})
	tool := models.Tool{Name: "SYNTHETIC_TOOL_NAME", URL: "https://SYNTHETIC_TOOL_USER:SYNTHETIC_TOOL_PASSWORD@tool.invalid/?fixed=SYNTHETIC_TOOL_QUERY", Method: "POST"}
	return newHTTPTool(tool, strings.Repeat("S", 32), &lo, &http.Client{Transport: transport}, ToolContext{}), logs
}

func toolAuthJSON(t *testing.T, headers ...models.ToolAuthHeader) types.JSONText {
	t.Helper()
	raw, err := json.Marshal(models.ToolAuth{Headers: headers})
	if err != nil {
		t.Fatal("could not marshal synthetic auth")
	}
	return types.JSONText(raw)
}

func encryptedToolHeader(t *testing.T, key, value string) models.ToolAuthHeader {
	t.Helper()
	enc, err := crypto.Encrypt(value, strings.Repeat("S", 32))
	if err != nil {
		t.Fatal("could not encrypt synthetic auth")
	}
	return models.ToolAuthHeader{Key: key, Value: enc}
}

func assertToolPrivateAbsent(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "SYNTHETIC_TOOL_") || strings.Contains(text, "tool.invalid") {
		t.Fatal("synthetic confidential marker escaped the tool boundary")
	}
}

func TestCustomToolAuthFailsBeforeTransport(t *testing.T) {
	good := encryptedToolHeader(t, "Authorization", "Bearer SYNTHETIC_TOOL_TOKEN")
	blank := encryptedToolHeader(t, "X-Blank", "   ")
	control := encryptedToolHeader(t, "X-Control", "SYNTHETIC_TOOL_HEADER\r\nInjected: value")
	for _, tc := range []struct {
		name string
		auth types.JSONText
	}{
		{"invalid JSON", types.JSONText(`{"SYNTHETIC_TOOL_SECRET":`)},
		{"null", types.JSONText(`null`)}, {"wrong shape", types.JSONText(`[]`)},
		{"unknown field", types.JSONText(`{"SYNTHETIC_TOOL_SECRET":"value"}`)},
		{"null headers", types.JSONText(`{"headers":null}`)},
		{"case alias", types.JSONText(`{"Headers":null}`)},
		{"duplicate root", types.JSONText(`{"headers":[],"headers":[]}`)},
		{"wrong headers", types.JSONText(`{"headers":"SYNTHETIC_TOOL_SECRET"}`)},
		{"unknown row field", types.JSONText(`{"headers":[{"key":"Authorization","SYNTHETIC_TOOL_SECRET":"value"}]}`)},
		{"blank key", toolAuthJSON(t, models.ToolAuthHeader{Value: good.Value})},
		{"invalid key", toolAuthJSON(t, models.ToolAuthHeader{Key: "X-Bad\r\n", Value: good.Value})},
		{"missing secret", toolAuthJSON(t, models.ToolAuthHeader{Key: "Authorization"})},
		{"unencrypted secret", toolAuthJSON(t, models.ToolAuthHeader{Key: "Authorization", Value: "SYNTHETIC_TOOL_SECRET"})},
		{"corrupt ciphertext", toolAuthJSON(t, models.ToolAuthHeader{Key: "Authorization", Value: "enc:SYNTHETIC_TOOL_CIPHERTEXT"})},
		{"second header invalid", toolAuthJSON(t, good, models.ToolAuthHeader{Key: "X-Second", Value: "enc:SYNTHETIC_TOOL_CIPHERTEXT"})},
		{"case duplicate", toolAuthJSON(t, good, models.ToolAuthHeader{Key: "authorization", Value: good.Value})},
		{"identity header", toolAuthJSON(t, models.ToolAuthHeader{Key: "X-Libredesk-Contact-Verified", Value: good.Value})},
		{"blank decrypted value", toolAuthJSON(t, blank)},
		{"control decrypted value", toolAuthJSON(t, control)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tool, logs := securityTool(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New(toolPrivate) })
			tool.tool.Auth = tc.auth
			out, err := tool.Execute(context.Background(), toolPrivate)
			if err == nil || out != "" || calls != 0 || safeProviderFailure(err).category != providerInvalidConfiguration {
				t.Fatal("invalid authentication was not blocked before transport")
			}
			wire, _ := json.Marshal(envelope.NewError(envelope.GeneralError, err.Error(), nil))
			assertToolPrivateAbsent(t, string(wire)+fmt.Sprintf("%+v %#v", err, err)+logs.String())
		})
	}
	for _, key := range []string{"SYNTHETIC_TOOL_INVALID_KEY", strings.Repeat("X", 32)} {
		tool, _ := securityTool(func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid encryption key reached transport")
			return nil, nil
		})
		tool.tool.Auth = toolAuthJSON(t, good)
		tool.encryptionKey = key
		if _, err := tool.Execute(context.Background(), "{}"); err == nil {
			t.Fatal("invalid encryption key accepted")
		}
	}
}

func TestCustomToolSuccessfulContracts(t *testing.T) {
	for _, auth := range []types.JSONText{nil, types.JSONText(`{}`), types.JSONText(`{"headers":[]}`),
		toolAuthJSON(t, encryptedToolHeader(t, "Authorization", "Bearer SYNTHETIC_TOOL_TOKEN"), encryptedToolHeader(t, "X-Api-Key", "SYNTHETIC_TOOL_KEY"))} {
		for _, method := range []string{"GET", "POST", ""} {
			calls := 0
			tool, logs := securityTool(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get("X-Libredesk-Contact-Email") != "SYNTHETIC_TOOL_EMAIL@example.test" || r.Header.Get("X-Libredesk-Contact-Verified") != "true" {
					t.Fatal("server-side contact context changed")
				}
				if bytes.Contains(auth, []byte("Authorization")) && (r.Header.Get("Authorization") != "Bearer SYNTHETIC_TOOL_TOKEN" || r.Header.Get("X-Api-Key") != "SYNTHETIC_TOOL_KEY") {
					t.Fatal("configured headers not delivered together")
				}
				if !bytes.Contains(auth, []byte("Authorization")) && r.Header.Get("Authorization") != "" {
					t.Fatal("no-auth tool acquired an authentication header")
				}
				if method == "GET" {
					if r.URL.Query().Get("fixed") != "SYNTHETIC_TOOL_QUERY" || r.URL.Query().Get("input") != toolPrivate || r.Body != nil {
						t.Fatal("GET arguments or fixed query protection changed")
					}
				} else {
					body, _ := io.ReadAll(r.Body)
					if r.Method != "POST" || !bytes.Contains(body, []byte(toolPrivate)) {
						t.Fatal("POST body or default method changed")
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(toolPrivate))}, nil
			})
			tool.tool.URL = "https://tool.invalid/?fixed=SYNTHETIC_TOOL_QUERY"
			tool.tool.Auth, tool.tool.Method, tool.tool.RequiresVerification = auth, method, true
			tool.tctx = ToolContext{ContactID: 9, Verified: func() bool { return true }, ContactEmail: func() string { return "SYNTHETIC_TOOL_EMAIL@example.test" }}
			args, _ := json.Marshal(map[string]string{"fixed": "SYNTHETIC_TOOL_OVERRIDE", "input": toolPrivate})
			out, err := tool.Execute(context.Background(), string(args))
			if err != nil || out != toolPrivate || calls != 1 {
				t.Fatal("successful custom tool contract changed")
			}
			assertToolPrivateAbsent(t, logs.String())
		}
	}
}

type toolSecurityBody struct {
	err          error
	read, closed bool
}

func (b *toolSecurityBody) Read(p []byte) (int, error) {
	b.read = true
	return copy(p, toolPrivate), b.err
}
func (b *toolSecurityBody) Close() error { b.closed = true; return nil }

func TestCustomToolHTTPFailuresDoNotReachModel(t *testing.T) {
	for _, tc := range []struct {
		status   int
		category providerErrorCategory
	}{
		{302, providerInvalidResponse}, {400, providerInvalidRequest}, {401, providerAuthentication},
		{403, providerPermission}, {408, providerTimeout}, {429, providerRateLimit},
		{500, providerUnavailable}, {503, providerUnavailable}, {504, providerTimeout},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			calls := 0
			body := &toolSecurityBody{err: errors.New(toolPrivate)}
			tool, logs := securityTool(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://SYNTHETIC_TOOL_REDIRECT.invalid/"}, "SYNTHETIC_TOOL_HEADER": {toolPrivate}}, Body: body}, nil
			})
			// Use the same redirect policy as the production tool client.
			tool.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			out, err := tool.Execute(context.Background(), toolPrivate)
			if err == nil || out != "" || calls != 1 || body.read || !body.closed {
				t.Fatal("HTTP failure read a body, retried, leaked output or failed to close")
			}
			failure := safeProviderFailure(err)
			if failure.category != tc.category || failure.status != tc.status || errors.Unwrap(err) != nil {
				t.Fatal("safe HTTP classification changed")
			}
			m := &Manager{lo: tool.lo}
			result := m.executeToolCall(context.Background(), map[string]Tool{tool.Name(): tool}, models.ToolCall{Function: models.ToolCallFunction{Name: tool.Name(), Arguments: toolPrivate}})
			message, _ := json.Marshal(models.ChatMessage{Role: models.RoleTool, Content: result})
			if result != "the tool call failed" || calls != 2 {
				t.Fatal("agent treated failed HTTP as successful tool data")
			}
			wire, _ := json.Marshal(envelope.NewError(envelope.GeneralError, err.Error(), nil))
			assertToolPrivateAbsent(t, string(message)+string(wire)+err.Error()+logs.String())
		})
	}
}

func TestCustomToolTransportAndReadFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		category providerErrorCategory
	}{
		{"connection", errors.New(toolPrivate), providerConnection},
		{"timeout", fmt.Errorf("%s: %w", toolPrivate, context.DeadlineExceeded), providerTimeout},
		{"cancel", fmt.Errorf("%s: %w", toolPrivate, context.Canceled), providerCanceled},
	} {
		for _, reading := range []bool{false, true} {
			t.Run(fmt.Sprint(tc.name, reading), func(t *testing.T) {
				calls := 0
				body := &toolSecurityBody{err: tc.err}
				tool, logs := securityTool(func(*http.Request) (*http.Response, error) {
					calls++
					if reading {
						return &http.Response{StatusCode: 200, Body: body}, nil
					}
					return nil, &url.Error{Op: "POST", URL: "https://SYNTHETIC_TOOL_URL.invalid/?secret=SYNTHETIC_TOOL_QUERY", Err: tc.err}
				})
				out, err := tool.Execute(context.Background(), toolPrivate)
				category := tc.category
				if reading && category == providerConnection {
					category = providerInvalidResponse
				}
				if err == nil || out != "" || calls != 1 || safeProviderFailure(err).category != category || reading && !body.closed {
					t.Fatal("transport/read failure was not safely classified")
				}
				if tc.category == providerTimeout && !errors.Is(err, context.DeadlineExceeded) || tc.category == providerCanceled && !errors.Is(err, context.Canceled) {
					t.Fatal("context identity lost")
				}
				assertToolPrivateAbsent(t, fmt.Sprintf("%+v %#v", err, err)+logs.String())
			})
		}
	}
}

func TestCustomToolLocalFailuresAndLimits(t *testing.T) {
	for _, tc := range []struct{ method, address, args string }{
		{"DELETE", "https://tool.invalid/", "{}"}, {"GET", ":SYNTHETIC_TOOL_URL", "{}"},
		{"GET", "https://tool.invalid/", "SYNTHETIC_TOOL_ARGS"},
	} {
		tool, logs := securityTool(func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid input reached transport")
			return nil, nil
		})
		tool.tool.Method, tool.tool.URL = tc.method, tc.address
		if out, err := tool.Execute(context.Background(), tc.args); err == nil || out != "" {
			t.Fatal("invalid input succeeded")
		} else {
			assertToolPrivateAbsent(t, err.Error()+logs.String())
		}
	}
	tool, logs := securityTool(func(*http.Request) (*http.Response, error) {
		t.Fatal("unverified contact reached transport")
		return nil, nil
	})
	tool.tool.RequiresVerification = true
	if out, err := tool.Execute(context.Background(), "{}"); err != nil || !strings.Contains(out, "not verified") {
		t.Fatal("verification gate changed")
	}
	assertToolPrivateAbsent(t, logs.String())
	tool, _ = securityTool(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("é", maxToolResponseBytes)))}, nil
	})
	out, err := tool.Execute(context.Background(), "{}")
	if err != nil || out != strings.Repeat("é", maxToolResultChars/2)+"\n[tool response truncated]" {
		t.Fatal("successful response size/UTF-8 contract changed")
	}
}

func TestPrepareToolAuthRejectsMalformedConfiguration(t *testing.T) {
	m := newTestManager(t)
	for _, raw := range []string{`null`, `{"SYNTHETIC_TOOL_SECRET":"value"}`, `{"headers":null}`, `{"headers":[],"headers":[]}`, `{"headers":[{"key":"","value":"SYNTHETIC_TOOL_SECRET"}]}`, `{"headers":[{"key":"Authorization","value":"SYNTHETIC_TOOL_SECRET\r\nvalue"}]}`} {
		_, err := m.prepareToolAuth(types.JSONText(raw), nil)
		var apiErr envelope.Error
		if !errors.As(err, &apiErr) || apiErr.Code != http.StatusBadRequest {
			t.Fatal("malformed auth normalized into a valid saved tool")
		}
	}
}

type toolConfigConnector struct{}
type toolConfigDriver struct{}
type toolConfigConn struct{}
type toolConfigStmt struct{}
type toolConfigRows struct{ done bool }

func (toolConfigConnector) Connect(context.Context) (driver.Conn, error) {
	return toolConfigConn{}, nil
}
func (toolConfigConnector) Driver() driver.Driver { return toolConfigDriver{} }
func (toolConfigDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("synthetic connector only")
}
func (toolConfigConn) Prepare(string) (driver.Stmt, error) { return toolConfigStmt{}, nil }
func (toolConfigConn) Close() error                        { return nil }
func (toolConfigConn) Begin() (driver.Tx, error)           { return nil, errors.New("unexpected transaction") }
func (toolConfigStmt) Close() error                        { return nil }
func (toolConfigStmt) NumInput() int                       { return -1 }
func (toolConfigStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("unexpected write")
}
func (toolConfigStmt) Query([]driver.Value) (driver.Rows, error) { return &toolConfigRows{}, nil }
func (*toolConfigRows) Columns() []string                        { return []string{"config"} }
func (*toolConfigRows) Close() error                             { return nil }
func (r *toolConfigRows) Next(values []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	values[0] = `{"api_key":"SYNTHETIC_MODEL_KEY","model":"SYNTHETIC_MODEL","base_url":"https://model.invalid/v1"}`
	return nil
}

// Exercise the actual agent loop and inspect the next serialized model request,
// not merely a manually assembled approximation of its tool-result message.
func TestCustomToolAgentLoopDoesNotForwardFailureBody(t *testing.T) {
	toolCalls, modelCalls := 0, 0
	tool, logs := securityTool(func(*http.Request) (*http.Response, error) {
		toolCalls++
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader(toolPrivate))}, nil
	})
	tool.tool.Name = "synthetic_lookup"
	db := sqlx.NewDb(sql.OpenDB(toolConfigConnector{}), "synthetic_tool_config")
	t.Cleanup(func() { db.Close() })
	stmt, err := db.Preparex("synthetic provider config")
	if err != nil {
		t.Fatal(err)
	}
	lang, err := i18n.New([]byte(`{"_.code":"en","_.name":"English"}`))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{lo: tool.lo, i18n: lang}
	m.q.GetProviderByType = stmt
	m.providerHTTPClient = &http.Client{Transport: toolSecurityTransport(func(r *http.Request) (*http.Response, error) {
		modelCalls++
		if modelCalls == 1 {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"tool_calls":[{"id":"synthetic_call","type":"function","function":{"name":"synthetic_lookup","arguments":"{}"}}]}}]}`))}, nil
		}
		var payload struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, msg := range payload.Messages {
			if msg.Role == models.RoleTool {
				found = true
				if msg.Content != "the tool call failed" {
					t.Fatal("technical error became successful model data")
				}
				assertToolPrivateAbsent(t, msg.Content)
			}
		}
		if !found {
			t.Fatal("agent omitted tool failure state")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"Safe final answer"}}]}`))}, nil
	})}
	out, err := m.RunAgentWithTools(context.Background(), "", nil, 2, ToolContext{}, nil, false, false, []Tool{tool})
	if err != nil || out != "Safe final answer" || modelCalls != 2 || toolCalls != 1 {
		t.Fatal("agent failure/continuation or retry contract changed")
	}
	assertToolPrivateAbsent(t, out+logs.String())
}
