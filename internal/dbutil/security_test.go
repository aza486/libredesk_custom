package dbutil

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

func TestSafeDatabaseDiagnosticSinks(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_PASSWORD_EMAIL_DSN_URL_QUERY_HEADER_CUSTOMER_PROMPT_RESPONSE"
	for _, err := range []error{
		errors.New(marker), fmt.Errorf("%s: %w", marker, errors.New(marker)),
		&url.Error{Op: "POST", URL: "https://" + marker + ".invalid/?secret=" + marker, Err: errors.New(marker)},
		&pq.Error{Code: "23505", Message: marker, Detail: marker, Where: marker, InternalQuery: marker},
		&pq.Error{Code: "28P01", Message: marker}, &pq.Error{Code: "42501", Detail: marker},
		fmt.Errorf("%s: %w", marker, context.DeadlineExceeded), sql.ErrNoRows,
	} {
		var sink bytes.Buffer
		lo := logf.New(logf.Opts{Writer: &sink, Level: logf.DebugLevel})
		lo.Error("database operation failed", "category", ErrorCategory(err))
		data, marshalErr := json.Marshal(WriteError(err))
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if strings.Contains(sink.String()+string(data), marker) {
			t.Fatal("private marker reached diagnostic sink")
		}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{{context.Canceled, "canceled"}, {context.DeadlineExceeded, "timeout"}, {sql.ErrNoRows, "not_found"}, {&pq.Error{Code: "08006"}, "database_connection"}, {&pq.Error{Code: "28P01"}, "database_authentication"}, {&pq.Error{Code: "23503"}, "database_constraint"}, {&pq.Error{Code: "42P01"}, "database_schema_or_permission"}} {
		if got := ErrorCategory(tc.err); got != tc.want {
			t.Fatalf("category %s, expected %s", got, tc.want)
		}
	}
}
