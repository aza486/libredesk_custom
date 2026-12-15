package businesshours

import (
	"github.com/jmoiron/sqlx/types"
	"testing"
)

func TestBusinessHoursValidation(t *testing.T) {
	for _, raw := range []string{`{"Monday":{"open":"25:99","close":"nope"}}`, `{"Unknown":{"open":"09:00","close":"17:00"}}`, `{"Monday":{"open":"09:00"}}`, `[]`} {
		if validateHours("Synthetic", types.JSONText(raw), nil) == nil {
			t.Fatal("invalid hours accepted")
		}
	}
	for _, raw := range []string{`{"Monday":{"open":"09:00","close":"17:00"}}`, `{"Monday":{"open":"","close":""}}`, `{}`} {
		if validateHours("Synthetic", types.JSONText(raw), nil) != nil {
			t.Fatal("valid hours rejected")
		}
	}
	if validateHours("Synthetic", nil, types.JSONText(`[{"name":"Synthetic","date":"invalid"}]`)) == nil {
		t.Fatal("invalid date accepted")
	}
}
