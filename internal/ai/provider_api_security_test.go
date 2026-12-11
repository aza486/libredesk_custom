package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx/types"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

// No manager initialization, database, network or production configuration is used.
func TestProviderAPIErrorsDoNotLeak(t *testing.T) {
	tr, err := i18n.New([]byte(`{"_.code":"en","_.name":"English","ai.apiKeyNotSet":"Missing API key","ai.invalidAPIKey":"Invalid API key","ai.rateLimited":"Rate limited","ai.providerTimeout":"Provider timeout","ai.providerUnavailable":"Provider unavailable"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{
		{ErrApiKeyNotSet, 400}, {ErrInvalidAPIKey, 400}, {ErrRateLimited, 429},
		{context.DeadlineExceeded, 500}, {context.Canceled, 500}, {ErrProviderUnavailable, 500},
		{&providerFailure{category: providerPermission, status: 403}, 500},
		{&providerFailure{category: providerInvalidRequest, status: 400}, 500},
		{&providerFailure{category: providerInvalidResponse}, 500},
		{errors.New(syntheticProviderPrivate), 500},
	} {
		var logs bytes.Buffer
		lo := logf.New(logf.Opts{Writer: &logs, Level: logf.DebugLevel})
		m := &Manager{lo: &lo, i18n: tr}
		wrapped := fmt.Errorf("%s: %w", syntheticProviderPrivate, fmt.Errorf("%s: %w", syntheticProviderPrivate, tc.err))
		for i, apiErr := range []error{m.providerError(wrapped), m.testProviderError(wrapped)} {
			e, ok := apiErr.(envelope.Error)
			wantCode := tc.code
			if i == 1 {
				wantCode = 400
			}
			if !ok || e.Code != wantCode || e.Data != nil {
				t.Fatal("API envelope/status contract changed")
			}
			wire, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			assertNoProviderPrivate(t, string(wire)+e.Error()+logs.String())
		}
	}
}

type securityAgentTool struct{ fail bool }

func (securityAgentTool) Name() string               { return "synthetic_tool" }
func (securityAgentTool) Description() string        { return "Synthetic test tool" }
func (securityAgentTool) Parameters() types.JSONText { return types.JSONText(`{}`) }
func (tool securityAgentTool) Execute(context.Context, string) (string, error) {
	if tool.fail {
		return "", errors.New(syntheticProviderPrivate)
	}
	return syntheticProviderPrivate, nil
}

func TestProviderAgentLogsDoNotLeak(t *testing.T) {
	var logs bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &logs, Level: logf.DebugLevel})
	tr, err := i18n.New([]byte(`{"_.code":"en","_.name":"English","ai.invalidAPIKey":"Invalid API key"}`))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{lo: &lo, i18n: tr}
	client, providerLogs := securityProvider(t, func(*http.Request) (*http.Response, error) {
		return securityResponse(401, syntheticProviderPrivate), nil
	})
	_, err = m.chatCompletion(context.Background(), client, models.ChatCompletionPayload{Messages: []models.ChatMessage{{Role: "user", Content: syntheticProviderPrivate}}})
	if err == nil {
		t.Fatal("agent provider failure reported as success")
	}
	assertNoProviderPrivate(t, err.Error()+logs.String()+providerLogs.String())
	tc := models.ToolCall{Function: models.ToolCallFunction{Name: "synthetic_tool", Arguments: syntheticProviderPrivate}}
	for _, fail := range []bool{false, true} {
		out := m.executeToolCall(context.Background(), map[string]Tool{"synthetic_tool": securityAgentTool{fail: fail}}, tc)
		if (!fail && out != syntheticProviderPrivate) || (fail && out != "the tool call failed") {
			t.Fatal("tool result contract changed")
		}
		assertNoProviderPrivate(t, logs.String())
	}
	tc.Function.Name = syntheticProviderPrivate
	m.executeToolCall(context.Background(), nil, tc)
	assertNoProviderPrivate(t, logs.String())
}
