package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestDynamicCompletionModelAndParameters(t *testing.T) {
	for _, model := range []string{"synthetic/vendor-custom:next", "synthetic-model-v987"} {
		t.Run(model, func(t *testing.T) {
			temperature := 0.4
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["model"] != model || body["reasoning_effort"] != "synthetic-effort" || body["temperature"] != temperature || body["max_tokens"] != float64(321) {
					t.Error("configured completion parameters changed")
				}
				if r.URL.Path != "/v1/chat/completions" || len(body["tools"].([]any)) != 1 || body["tool_choice"] != "auto" {
					t.Error("chat/tools protocol changed")
				}
				messages := body["messages"].([]any)
				if _, ok := messages[0].(map[string]any)["content"].([]any); !ok {
					t.Error("configured vision lost")
				}
				w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"call","type":"function","function":{"name":"synthetic_tool","arguments":"{}"}}]}}]}`))
			}))
			defer srv.Close()
			lo := logf.New(logf.Opts{})
			client := NewOpenAIClient(models.ProviderConfig{BaseURL: srv.URL + "/v1", APIKey: "synthetic-key", Model: model, ReasoningEffort: "synthetic-effort", Temperature: &temperature, MaxTokens: 321, Vision: true}, &lo, srv.Client())
			result, err := client.SendChatCompletion(context.Background(), models.ChatCompletionPayload{Messages: []models.ChatMessage{{Role: "user", Content: "synthetic", Images: []models.ChatImage{{MediaType: "image/png", Data: "synthetic"}}}}, Tools: []models.ToolDef{{Type: "function", Function: models.ToolFunction{Name: "synthetic_tool"}}}})
			if err != nil || len(result.ToolCalls) != 1 || result.ToolCalls[0].Function.Name != "synthetic_tool" {
				t.Fatal("tool response contract failed", err)
			}
		})
	}
}

// Runtime regression guard: no new default may turn an unconfigured client into a request.
func TestCompletionRequiresConfiguredModelWithoutNetwork(t *testing.T) {
	calls := 0
	client, _ := securityProvider(t, func(*http.Request) (*http.Response, error) {
		calls++
		return securityResponse(200, `{"choices":[{"message":{"content":"ok"}}]}`), nil
	})
	for _, model := range []string{"", " ", "\t\n\u2003"} {
		client.cfg.Model = model
		_, err := client.SendPrompt(context.Background(), models.PromptPayload{})
		if !errors.Is(err, ErrCompletionModelNotSet) || calls != 0 {
			t.Fatal("missing model must fail before transport")
		}
	}
}

func TestInvalidModelAndExplicitReasoningDoNotFallback(t *testing.T) {
	for _, param := range []string{"model", "reasoning_effort", "tools"} {
		t.Run(param, func(t *testing.T) {
			calls := 0
			client, logs := securityProvider(t, func(r *http.Request) (*http.Response, error) {
				calls++
				var body map[string]any
				json.NewDecoder(r.Body).Decode(&body)
				if body["model"] != "synthetic-invalid" || body["reasoning_effort"] != "synthetic-effort" {
					t.Error("explicit config changed")
				}
				return securityResponse(400, `{"error":{"code":"unsupported_value","param":"`+param+`","message":"`+syntheticProviderPrivate+`"}}`), nil
			})
			client.cfg.Model = "synthetic-invalid"
			client.cfg.ReasoningEffort = "synthetic-effort"
			_, err := client.SendChatCompletion(context.Background(), models.ChatCompletionPayload{Tools: []models.ToolDef{{Type: "function", Function: models.ToolFunction{Name: "synthetic"}}}})
			if err == nil || calls != 1 {
				t.Fatal("invalid model/effort/tools must fail without fallback")
			}
			assertNoProviderPrivate(t, logs.String()+err.Error())
		})
	}
}

func TestNoHardcodedCompletionModelInBackend(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	hardcoding := regexp.MustCompile(`(?i)defaultCompletionModel|["\x60](?:openai/)?(?:gpt-[0-9]|claude-(?:sonnet|opus|haiku)|llama[0-9])`)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if hardcoding.Match(raw) {
			t.Errorf("fixed completion model in %s", file)
		}
	}
}

func TestDynamicProviderPersistenceAndConcurrency(t *testing.T) {
	db := testutil.NewPersonalDB(t, "dynamic_model")
	m := newTestManager(t)
	m.i18n = testutil.NewI18n(t)
	var err error
	m.q.GetProviderByType, err = db.Preparex(`SELECT id,created_at,updated_at,name,provider,type,config,is_default FROM ai_providers WHERE type=$1`)
	if err != nil {
		t.Fatal(err)
	}
	defer m.q.GetProviderByType.Close()
	m.q.UpdateProviderConfig, err = db.Preparex(`UPDATE ai_providers SET config=$2,updated_at=now() WHERE type=$1`)
	if err != nil {
		t.Fatal(err)
	}
	defer m.q.UpdateProviderConfig.Close()
	var calls atomic.Int64
	var reject atomic.Bool
	var toolMode atomic.Bool
	var toolRounds atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		model, _ := body["model"].(string)
		if !strings.HasPrefix(model, "synthetic-") {
			t.Error("unexpected model")
		}
		if toolMode.Load() {
			if toolRounds.Add(1) == 1 {
				if len(body["tools"].([]any)) != 1 {
					t.Error("agent tool definition missing")
				}
				w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"synthetic-call","type":"function","function":{"name":"synthetic_tool","arguments":"{}"}}]}}]}`))
			} else {
				messages := body["messages"].([]any)
				last := messages[len(messages)-1].(map[string]any)
				if last["role"] != "tool" || last["tool_call_id"] != "synthetic-call" || last["content"] != syntheticProviderPrivate {
					t.Error("agent tool result round trip failed")
				}
				w.Write([]byte(`{"choices":[{"message":{"content":"synthetic-tool-answer"}}]}`))
			}
			return
		}
		if reject.Load() {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"code":"model_not_found"}}`))
			return
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"` + model + `"}}]}`))
	}))
	defer srv.Close()
	m.providerHTTPClient = srv.Client()
	cfg := models.ProviderConfig{APIKey: "synthetic-key", BaseURL: srv.URL, Model: "synthetic-old", ReasoningEffort: "synthetic-effort"}
	if err := m.UpdateProviderConfig("completion", cfg); err != nil {
		t.Fatal(err)
	}
	rawBefore, err := m.getRawProviderConfig("completion")
	if err != nil {
		t.Fatal(err)
	}
	if !crypto.IsEncrypted(rawBefore.APIKey) {
		t.Fatal("stored key is not encrypted")
	}
	view, err := m.GetProviderConfig("completion")
	if err != nil || !view.HasAPIKey || view.APIKey == cfg.APIKey {
		t.Fatal("key view leaked")
	}
	masked := strings.Repeat(stringutil.PasswordDummy, 10)
	cfg.APIKey = masked
	cfg.Model = "  synthetic-new  "
	if err := m.TestProviderConfig("completion", cfg); err != nil {
		t.Fatal(err)
	}
	active, _ := m.getRawProviderConfig("completion")
	if active != rawBefore {
		t.Fatal("test modified active config")
	}
	if err := m.UpdateProviderConfig("completion", cfg); err != nil {
		t.Fatal(err)
	}
	client, err := m.getProviderClient("completion")
	if err != nil {
		t.Fatal(err)
	}
	out, err := client.SendPrompt(context.Background(), models.PromptPayload{})
	if err != nil || out != "synthetic-new" {
		t.Fatal("model change required restart", err)
	}
	saved, _ := m.getRawProviderConfig("completion")
	if saved.APIKey != rawBefore.APIKey || saved.ReasoningEffort != "synthetic-effort" {
		t.Fatal("saved credentials/effort changed")
	}
	toolMode.Store(true)
	answer, err := m.RunAgentWithTools(context.Background(), "synthetic", []models.ChatMessage{{Role: "user", Content: "synthetic"}}, 3, ToolContext{}, nil, false, false, []Tool{securityAgentTool{}})
	toolMode.Store(false)
	if err != nil || answer != "synthetic-tool-answer" || toolRounds.Load() != 2 {
		t.Fatal("agent tool execution failed", err)
	}
	assertSaved := func() {
		t.Helper()
		got, err := m.getRawProviderConfig("completion")
		if err != nil || got != saved {
			t.Fatal("failed operation changed active config")
		}
	}
	reject.Store(true)
	if err := m.TestProviderConfig("completion", cfg); err == nil {
		t.Fatal("failed test accepted")
	}
	assertSaved()
	reject.Store(false)
	for _, model := range []string{"", " \t\n"} {
		invalid := cfg
		invalid.Model = model
		beforeCalls := calls.Load()
		if m.TestProviderConfig("completion", invalid) == nil || m.UpdateProviderConfig("completion", invalid) == nil {
			t.Fatal("blank model accepted")
		}
		if calls.Load() != beforeCalls {
			t.Fatal("blank config caused transport")
		}
		assertSaved()
	}
	invalid := cfg
	invalid.Temperature = new(float64)
	*invalid.Temperature = math.NaN()
	if m.UpdateProviderConfig("completion", invalid) == nil {
		t.Fatal("invalid serialization accepted")
	}
	assertSaved()
	for _, kind := range []string{"tokens", "temperature", "secret"} {
		invalid := cfg
		switch kind {
		case "tokens":
			invalid.MaxTokens = -1
		case "temperature":
			v := 3.0
			invalid.Temperature = &v
		case "secret":
			invalid.APIKey = "enc:synthetic-reserved"
		}
		beforeCalls := calls.Load()
		if m.TestProviderConfig("completion", invalid) == nil || m.UpdateProviderConfig("completion", invalid) == nil {
			t.Fatal("invalid provider input accepted")
		}
		if calls.Load() != beforeCalls {
			t.Fatal("invalid provider input made a request")
		}
		assertSaved()
	}
	// SQL rejection must leave the existing JSONB snapshot unchanged.
	if _, err := db.Exec(`ALTER TABLE ai_providers ADD CONSTRAINT dynamic_test_reject CHECK(config->>'model' <> 'synthetic-reject')`); err != nil {
		t.Fatal(err)
	}
	invalid = cfg
	invalid.Model = "synthetic-reject"
	if m.UpdateProviderConfig("completion", invalid) == nil {
		t.Fatal("SQL failure accepted")
	}
	assertSaved()
	// All concurrent readers must see complete old or new snapshots. No client/config cache is involved.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 12; j++ {
				if i%2 == 0 {
					next := cfg
					next.Model = "synthetic-concurrent"
					if err := m.UpdateProviderConfig("completion", next); err != nil {
						t.Error(err)
					}
				} else {
					client, err := m.getProviderClient("completion")
					if err != nil {
						t.Error(err)
						return
					}
					if _, err = client.SendPrompt(context.Background(), models.PromptPayload{}); err != nil {
						t.Error(err)
					}
				}
			}
		}(i)
	}
	wg.Wait()
	// Simulate a concurrent row disappearance after the initial read.
	originalUpdate := m.q.UpdateProviderConfig
	m.q.UpdateProviderConfig, err = db.Preparex(`UPDATE ai_providers SET config=$2 WHERE type=$1 AND false`)
	if err != nil {
		t.Fatal(err)
	}
	if m.UpdateProviderConfig("completion", cfg) == nil {
		t.Fatal("zero updated rows reported as saved")
	}
	m.q.UpdateProviderConfig.Close()
	m.q.UpdateProviderConfig = originalUpdate
	// A statement affecting no provider row must not report a successful save.
	if _, err := db.Exec(`DELETE FROM ai_providers WHERE type='completion'`); err != nil {
		t.Fatal(err)
	}
	if m.UpdateProviderConfig("completion", cfg) == nil {
		t.Fatal("missing provider row reported as saved")
	}
}
