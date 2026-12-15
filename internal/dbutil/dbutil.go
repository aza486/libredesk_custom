package dbutil

import (
	"context"
	"database/sql"
	"errors"
	"net"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/lib/pq"
)

// IsForeignKeyError checks if the given error is a PostgreSQL foreign key violation (error code 23503)
func IsForeignKeyError(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23503"
}

// IsUniqueViolationError checks if the given error is a PostgreSQL unique violation (error code 23505)
func IsUniqueViolationError(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505"
}

// IsTableNotExistError checks if the given error is a PostgreSQL table does not exist error (error code 42P01)
func IsTableNotExistError(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "42P01"
}

// ErrorCategory renders only fixed technical categories, never driver messages,
// SQL details, credentials, URLs or wrapped response bodies. It does not replace
// the original error used by the caller's control flow.
func ErrorCategory(err error) string {
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, sql.ErrNoRows):
		return "not_found"
	}
	var pg *pq.Error
	if errors.As(err, &pg) {
		switch pg.Code.Class() {
		case "08":
			return "database_connection"
		case "28":
			return "database_authentication"
		case "23":
			return "database_constraint"
		case "42":
			return "database_schema_or_permission"
		case "53":
			return "database_resource"
		case "40":
			return "database_transaction"
		case "57":
			return "database_unavailable"
		}
		return "database_error"
	}
	var ne net.Error
	if errors.As(err, &ne) {
		if ne.Timeout() {
			return "timeout"
		}
		return "connection"
	}
	return "operation_failed"
}

// WriteError translates known database rejections without exposing SQL data.
// Call at a specific write boundary, not as a global HTTP error interceptor.
func WriteError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return envelope.NewError(envelope.NotFoundError, "Resource not found", nil)
	}
	var pg *pq.Error
	if errors.As(err, &pg) {
		if pg.Code == "23505" {
			return envelope.NewError(envelope.ConflictError, "Resource already exists", nil)
		}
		if pg.Code.Class() == "22" || pg.Code.Class() == "23" {
			return envelope.NewError(envelope.InputError, "Invalid resource fields", nil)
		}
	}
	return envelope.NewError(envelope.GeneralError, "Operation failed", nil)
}
