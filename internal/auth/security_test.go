package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/zerodha/logf"
)

type privateFailureTransport struct {
	calls    int
	response bool
}

func (p *privateFailureTransport) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls++
	if p.response {
		return &http.Response{StatusCode: 401, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("SYNTHETIC_RESPONSE_BODY"))}, nil
	}
	return nil, errors.New("SYNTHETIC_SECRET_PASSWORD_EMAIL_URL_HEADER_PROMPT")
}

func TestOIDCDiagnosticsExcludeProviderData(t *testing.T) {
	for _, response := range []bool{false, true} {
		var sink bytes.Buffer
		lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
		transport := &privateFailureTransport{response: response}
		a := &Auth{logger: &lo, oidcClient: &http.Client{Transport: transport}}
		err := a.TestProvider("https://SYNTHETIC_USER:SYNTHETIC_PASSWORD@oidc.invalid/?secret=SYNTHETIC_QUERY")
		if err == nil {
			t.Fatal("provider failure accepted")
		}
		raw, _ := json.Marshal(err)
		if strings.Contains(sink.String()+string(raw), "SYNTHETIC_") {
			t.Fatal("OIDC provider data leaked")
		}
		if transport.calls != 1 {
			t.Fatal("unexpected transport count")
		}
	}
}
