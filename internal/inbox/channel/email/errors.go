package email

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"

	"github.com/abhinavxd/libredesk/internal/dbutil"
)

// SafeTransportError retains the SMTP status and standard cancellation identities,
// but never server text, addresses, URLs, credentials or response bodies.
func SafeTransportError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var reply *textproto.Error
	if errors.As(err, &reply) && reply.Code >= 100 && reply.Code <= 599 {
		return &textproto.Error{Code: reply.Code, Msg: "Mail operation failed"}
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return safeMailNetworkError{timeout: ne.Timeout(), temporary: ne.Temporary()}
	}
	return fmt.Errorf("Mail operation failed: %s", dbutil.ErrorCategory(err))
}

type safeMailNetworkError struct{ timeout, temporary bool }

func (e safeMailNetworkError) Error() string {
	if e.timeout {
		return "Mail operation failed: timeout"
	}
	return "Mail operation failed: connection"
}
func (e safeMailNetworkError) Timeout() bool   { return e.timeout }
func (e safeMailNetworkError) Temporary() bool { return e.temporary }
