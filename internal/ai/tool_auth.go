package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/jmoiron/sqlx/types"
)

// Empty auth and the schema's legacy {} default deliberately mean no auth.
// Other malformed/unknown shapes must not normalize into an unauthenticated tool.
func parseToolAuth(raw types.JSONText) (models.ToolAuth, error) {
	var auth models.ToolAuth
	if len(raw) == 0 {
		return auth, nil
	}
	invalid := errors.New("invalid custom tool authentication configuration")
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return auth, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&auth); err != nil {
		return auth, invalid
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return auth, invalid
	}
	// Do not accept duplicate or case-folded root keys that could hide a
	// configured header list behind a later empty one before JSONB storage.
	shape := json.NewDecoder(bytes.NewReader(raw))
	if _, err := shape.Token(); err != nil {
		return auth, invalid
	}
	seenHeaders := false
	for shape.More() {
		key, err := shape.Token()
		if err != nil || key != "headers" || seenHeaders {
			return auth, invalid
		}
		seenHeaders = true
		var headers json.RawMessage
		if err := shape.Decode(&headers); err != nil || bytes.Equal(bytes.TrimSpace(headers), []byte("null")) {
			return auth, invalid
		}
	}
	seen := make(map[string]bool, len(auth.Headers))
	for _, h := range auth.Headers {
		if h.Key == "" {
			return auth, invalid
		}
		for _, c := range h.Key {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
				return auth, invalid
			}
		}
		key := http.CanonicalHeaderKey(h.Key)
		if seen[key] {
			return auth, invalid
		}
		seen[key] = true
		// These values are always set by ToolContext after auth injection.
		// They cannot serve as configured authentication or override identity.
		switch key {
		case "X-Libredesk-Contact-Id", "X-Libredesk-Contact-External-Id", "X-Libredesk-Contact-Type",
			"X-Libredesk-Contact-Email", "X-Libredesk-Contact-Verified", "X-Libredesk-Conversation-Uuid", "X-Libredesk-Inbox-Id":
			return auth, invalid
		}
	}
	return auth, nil
}

func validToolHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] == 127 || value[i] < 32 && value[i] != '\t' {
			return false
		}
	}
	return true
}
