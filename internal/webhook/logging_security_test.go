package webhook

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/zerodha/logf"
)

type syntheticTransport func(*http.Request) (*http.Response, error)

func (f syntheticTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, errors.New("SYNTHETIC_RESPONSE_READ_SECRET") }
func (brokenBody) Close() error             { return nil }

func TestWebhookDiagnosticsExcludePayloadHeadersURLsAndBodies(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_PASSWORD_EMAIL_URL_HEADER_CUSTOMER_PROMPT_BODY"
	for _, mode := range []string{"success", "http_error", "transport_error", "body_error"} {
		t.Run(mode, func(t *testing.T) {
			var sink bytes.Buffer
			lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
			calls := 0
			m := &Manager{lo: &lo, httpClient: &http.Client{Transport: syntheticTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				payload, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(payload), marker) || r.Header.Get("X-Libredesk-Signature") == "" {
					t.Fatal("legitimate payload or signing changed")
				}
				if mode == "transport_error" {
					return nil, errors.New(marker)
				}
				code := 200
				if mode == "http_error" {
					code = 503
				}
				var body io.ReadCloser = io.NopCloser(strings.NewReader(marker))
				if mode == "body_error" {
					body = brokenBody{}
				}
				return &http.Response{StatusCode: code, Header: make(http.Header), Body: body}, nil
			})}}
			m.deliverSingleWebhook(models.Webhook{ID: 1, URL: "https://SYNTHETIC_USER:SYNTHETIC_PASSWORD@synthetic.invalid/?token=SYNTHETIC_QUERY", Secret: marker}, DeliveryTask{Event: models.EventConversationCreated, Payload: map[string]any{"synthetic": marker}})
			if calls != 1 {
				t.Fatal("delivery contract changed")
			}
			if strings.Contains(sink.String(), "SYNTHETIC_") {
				t.Fatal("private data leaked")
			}
			if strings.Contains(sink.String(), "webhook delivered successfully") != (mode == "success") {
				t.Fatal("failed delivery reported success")
			}
		})
	}
}

func TestWebhookCorruptSigningSecretBlocksDeliverySet(t *testing.T) {
	var sink bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &sink})
	m := &Manager{lo: &lo, encryptionKey: strings.Repeat("S", 32)}
	if err := m.decryptWebhooks([]models.Webhook{{ID: 1, Secret: "enc:SYNTHETIC_CORRUPT_SECRET"}}); err == nil {
		t.Fatal("undecrypted signing secret accepted")
	}
	if strings.Contains(sink.String(), "SYNTHETIC_") {
		t.Fatal("signing secret leaked")
	}
}
