package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/zerodha/logf"
)

// Every request is handled in memory, including URLs carrying synthetic credentials.
type securityProviderTransport func(*http.Request) (*http.Response, error)

func (f securityProviderTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func securityProvider(t *testing.T, transport securityProviderTransport) (*OpenAIClient, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &logs, Level: logf.DebugLevel})
	client := NewOpenAIClient(models.ProviderConfig{
		APIKey: "SYNTHETIC_API_KEY", Model: "SYNTHETIC_MODEL",
		BaseURL: "https://SYNTHETIC_USER:SYNTHETIC_PASSWORD@provider.invalid/v1?credential=SYNTHETIC_QUERY",
	}, &lo, &http.Client{Transport: transport, Timeout: overallRequestTimeout})
	return client, &logs
}

func securityResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"X-Request-Id": {"SYNTHETIC_EXTERNAL_ID"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestProviderHTTPFailuresDoNotLeak(t *testing.T) {
	for _, tc := range []struct {
		status   int
		category providerErrorCategory
		retry    bool
	}{
		{400, providerInvalidRequest, false}, {401, providerAuthentication, false},
		{403, providerPermission, false}, {429, providerRateLimit, true},
		{500, providerUnavailable, true}, {503, providerUnavailable, true},
		{418, providerUnknown, false},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			for _, body := range []string{`{"error":{"message":"` + syntheticProviderPrivate + `","code":"SYNTHETIC_CODE"}}`, "<html>" + syntheticProviderPrivate + "</html>"} {
				client, logs := securityProvider(t, func(r *http.Request) (*http.Response, error) {
					if r.Header.Get("Authorization") != "Bearer SYNTHETIC_API_KEY" {
						t.Fatal("provider authentication changed")
					}
					res := securityResponse(tc.status, body)
					res.Header.Set("Retry-After", "100")
					return res, nil
				})
				_, retryAfter, retry, err := client.doRequest(context.Background(), "/chat/completions", []byte(syntheticProviderPrivate))
				failure := safeProviderFailure(err)
				if err == nil || failure.category != tc.category || failure.status != tc.status || retry != tc.retry {
					t.Fatal("HTTP classification/retry contract changed")
				}
				if tc.status == 429 && (retryAfter != retryMaxBackoff || !errors.Is(err, ErrRateLimited)) {
					t.Fatal("rate limit identity/delay changed")
				}
				if tc.status == 401 && !errors.Is(err, ErrInvalidAPIKey) {
					t.Fatal("authentication identity changed")
				}
				if tc.status >= 500 && !errors.Is(err, ErrProviderUnavailable) {
					t.Fatal("availability identity changed")
				}
				assertNoProviderPrivate(t, logs.String()+fmt.Sprintf("%+v %#v", err, err))
				if !strings.Contains(logs.String(), string(tc.category)) {
					t.Fatal("technical diagnostic category missing")
				}
			}
		})
	}
}

func TestProviderInvalidResponsesDoNotLeak(t *testing.T) {
	for _, body := range []string{
		"<html>" + syntheticProviderPrivate,
		`{"choices":"` + syntheticProviderPrivate + `"}`,
		`{"choices":[]}`,
	} {
		client, logs := securityProvider(t, func(*http.Request) (*http.Response, error) { return securityResponse(200, body), nil })
		result, err := client.SendChatCompletion(context.Background(), models.ChatCompletionPayload{Messages: []models.ChatMessage{{Role: "user", Content: syntheticProviderPrivate}}})
		if err == nil || result.Content != "" || safeProviderFailure(err).category != providerInvalidResponse {
			t.Fatal("invalid response reported as success")
		}
		assertNoProviderPrivate(t, logs.String()+err.Error())
	}
	for _, body := range []string{`{"data":"SYNTHETIC_EMBEDDING"}`, `{"data":[]}`, `{"data":[{"index":2,"embedding":[1]}]}`, `{"data":[{"index":0,"embedding":[1]},{"index":0,"embedding":[2]}]}`} {
		client, logs := securityProvider(t, func(*http.Request) (*http.Response, error) { return securityResponse(200, body), nil })
		inputs := []string{"SYNTHETIC_EMBEDDING"}
		if strings.Contains(body, `"index":0`) {
			inputs = append(inputs, "SYNTHETIC_SECOND")
		}
		vec, err := client.embedBatch(context.Background(), "SYNTHETIC_MODEL", inputs)
		if err == nil || vec != nil || safeProviderFailure(err).category != providerInvalidResponse {
			t.Fatal("invalid embedding response reported as success")
		}
		assertNoProviderPrivate(t, logs.String()+err.Error())
	}
}

func TestProviderRetryAndAdaptationRemainBounded(t *testing.T) {
	if maxRequestRetries != 2 || maxParamAdaptations != 2 || overallRequestTimeout != 60*time.Second || backoffDelay(0) != 500*time.Millisecond || backoffDelay(1) != time.Second || backoffDelay(20) != 5*time.Second {
		t.Fatal("existing retry/timeout budgets changed")
	}
	calls := 0
	client, logs := securityProvider(t, func(r *http.Request) (*http.Response, error) {
		calls++
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > overallRequestTimeout {
			t.Fatal("logical request timeout missing")
		}
		return securityResponse(503, syntheticProviderPrivate), nil
	})
	_, err := client.SendPrompt(context.Background(), models.PromptPayload{SystemPrompt: "SYNTHETIC_SYSTEM_PROMPT", UserPrompt: syntheticProviderPrivate})
	if !errors.Is(err, ErrProviderUnavailable) || calls != maxRequestRetries+1 {
		t.Fatal("transient retry limit changed")
	}
	assertNoProviderPrivate(t, logs.String()+err.Error())

	calls = 0
	client, logs = securityProvider(t, func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		switch calls {
		case 1:
			return securityResponse(400, `{"error":{"code":"unsupported_parameter","param":"max_tokens","message":"`+syntheticProviderPrivate+`"}}`), nil
		case 2:
			if _, ok := body["max_completion_tokens"]; !ok {
				t.Fatal("max_tokens adaptation missing")
			}
			return securityResponse(400, `{"error":{"code":"unsupported_value","param":"temperature","message":"`+syntheticProviderPrivate+`"}}`), nil
		case 3:
			if _, ok := body["temperature"]; ok {
				t.Fatal("temperature adaptation missing")
			}
			return securityResponse(429, syntheticProviderPrivate), nil
		}
		return securityResponse(200, `{"choices":[{"message":{"content":"ok"}}]}`), nil
	})
	client.cfg.BaseURL = "https://provider.invalid/adaptation-security-test"
	defer wantsMaxCompletionTokens.Delete(client.cfg.BaseURL + "|" + client.cfg.Model)
	temperature := 0.2
	client.cfg.Temperature = &temperature
	result, err := client.SendPrompt(context.Background(), models.PromptPayload{UserPrompt: syntheticProviderPrivate})
	if err != nil || result != "ok" || calls != 4 {
		t.Fatal("parameter adaptations consumed transient retry budget or success changed")
	}
	assertNoProviderPrivate(t, logs.String())
	if _, ok := wantsMaxCompletionTokens.Load(client.cfg.BaseURL + "|" + client.cfg.Model); !ok {
		t.Fatal("learned adaptation missing")
	}
}

type securityBrokenBody struct{}

func (securityBrokenBody) Read([]byte) (int, error) { return 0, errors.New(syntheticProviderPrivate) }
func (securityBrokenBody) Close() error             { return nil }

func TestProviderTransportAndCancellationDoNotLeak(t *testing.T) {
	for _, cause := range []error{errors.New(syntheticProviderPrivate), syntheticProviderTimeout{}, context.DeadlineExceeded, context.Canceled} {
		client, logs := securityProvider(t, func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("%s: %w", syntheticProviderPrivate, cause)
		})
		_, _, retry, err := client.doRequest(context.Background(), "/chat/completions", nil)
		if err == nil || !retry || !errors.Is(err, ErrProviderUnavailable) {
			t.Fatal("transport retry contract changed")
		}
		assertNoProviderPrivate(t, logs.String()+err.Error())
	}
	client, logs := securityProvider(t, func(*http.Request) (*http.Response, error) {
		res := securityResponse(200, "")
		res.Body = securityBrokenBody{}
		return res, nil
	})
	_, _, retry, err := client.doRequest(context.Background(), "/embeddings", nil)
	if err == nil || !retry {
		t.Fatal("body read failure reported as success")
	}
	assertNoProviderPrivate(t, logs.String()+err.Error())

	calls := 0
	client, logs = securityProvider(t, func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New(syntheticProviderPrivate) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.SendPrompt(ctx, models.PromptPayload{})
	if !errors.Is(err, context.Canceled) || calls > 1 {
		t.Fatal("cancellation did not stop retries")
	}
	assertNoProviderPrivate(t, logs.String()+err.Error())
}

func TestProviderSuccessAndLocalFailures(t *testing.T) {
	calls := 0
	client, logs := securityProvider(t, func(*http.Request) (*http.Response, error) {
		calls++
		return securityResponse(200, `{"choices":[{"message":{"content":"SYNTHETIC_ANSWER","tool_calls":[{"id":"synthetic-tool","type":"function","function":{"name":"search","arguments":"{}"}}]}}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`), nil
	})
	res, err := client.SendChatCompletion(context.Background(), models.ChatCompletionPayload{})
	if err != nil || res.Content != "SYNTHETIC_ANSWER" || len(res.ToolCalls) != 1 || res.Usage.TotalTokens != 5 {
		t.Fatal("successful completion/tool/usage processing changed")
	}
	assertNoProviderPrivate(t, logs.String())
	client.cfg.APIKey = ""
	_, err = client.SendPrompt(context.Background(), models.PromptPayload{})
	if !errors.Is(err, ErrApiKeyNotSet) || calls != 1 {
		t.Fatal("unconfigured provider made a request")
	}
	client.cfg.APIKey = "SYNTHETIC_API_KEY"
	client.cfg.BaseURL = ":SYNTHETIC_INVALID_URL"
	_, err = client.SendPrompt(context.Background(), models.PromptPayload{})
	if err == nil || safeProviderFailure(err).category != providerInvalidConfiguration || calls != 1 {
		t.Fatal("invalid URL not rejected locally")
	}
	assertNoProviderPrivate(t, logs.String()+err.Error())

	client, logs = securityProvider(t, func(*http.Request) (*http.Response, error) {
		return securityResponse(200, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":"SYNTHETIC_USAGE"}}`), nil
	})
	res, err = client.SendChatCompletion(context.Background(), models.ChatCompletionPayload{})
	if err != nil || res.Content != "ok" {
		t.Fatal("invalid optional usage broke successful completion")
	}
	assertNoProviderPrivate(t, logs.String())
}

type securityBrokenJSON struct{}

func (securityBrokenJSON) MarshalJSON() ([]byte, error) {
	return nil, errors.New(syntheticProviderPrivate)
}

func TestProviderRequestEncodingAndEmbeddingSuccess(t *testing.T) {
	calls := 0
	client, logs := securityProvider(t, func(*http.Request) (*http.Response, error) {
		calls++
		return securityResponse(200, `{"data":[{"index":1,"embedding":[3,4]},{"index":0,"embedding":[1,2]}]}`), nil
	})
	_, err := client.post(context.Background(), "/chat/completions", map[string]any{"synthetic": securityBrokenJSON{}})
	if err == nil || safeProviderFailure(err).category != providerInvalidRequest || calls != 0 {
		t.Fatal("invalid request encoding did not fail before transport")
	}
	assertNoProviderPrivate(t, logs.String()+err.Error())
	vecs, err := client.GetEmbeddingsBatch(context.Background(), []string{"SYNTHETIC_FIRST", "SYNTHETIC_SECOND"})
	if err != nil || len(vecs) != 2 || len(vecs[0]) != 2 || vecs[0][0] != 1 || vecs[1][0] != 3 || calls != 1 {
		t.Fatal("successful embedding indexing changed")
	}
	assertNoProviderPrivate(t, logs.String())
}
