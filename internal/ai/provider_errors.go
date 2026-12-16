package ai

import (
	"context"
	"errors"
	"net"
	"strconv"
)

var (
	ErrInvalidAPIKey         = errors.New("invalid API Key")
	ErrApiKeyNotSet          = errors.New("api Key not set")
	ErrCompletionModelNotSet = errors.New("completion provider model is not configured")
	ErrRateLimited           = errors.New("rate limited by AI provider")
	ErrProviderUnavailable   = errors.New("AI provider unavailable")
)

type providerErrorCategory string

const (
	providerConfiguration        providerErrorCategory = "missing_configuration"
	providerAuthentication       providerErrorCategory = "authentication"
	providerPermission           providerErrorCategory = "permission"
	providerInvalidRequest       providerErrorCategory = "invalid_request"
	providerRateLimit            providerErrorCategory = "rate_limit"
	providerTimeout              providerErrorCategory = "timeout"
	providerConnection           providerErrorCategory = "connection"
	providerUnavailable          providerErrorCategory = "unavailable"
	providerInvalidResponse      providerErrorCategory = "invalid_response"
	providerCanceled             providerErrorCategory = "canceled"
	providerUnknown              providerErrorCategory = "unknown"
	providerInvalidConfiguration providerErrorCategory = "invalid_configuration"
	providerMissingModel         providerErrorCategory = "missing_completion_model"
)

// providerFailure deliberately never retains an upstream cause, URL, body, header,
// code or request ID. Even traversing/formatting this error cannot reveal them.
// Is preserves the existing sentinel/context identities without unwrapping unsafe errors.
type providerFailure struct {
	category    providerErrorCategory
	status      int
	unavailable bool
}

func (e *providerFailure) Error() string {
	msg := "AI provider error: " + string(e.category)
	if e.status != 0 {
		msg += " (HTTP " + strconv.Itoa(e.status) + ")"
	}
	return msg
}

func (e *providerFailure) Is(target error) bool {
	return (target == ErrInvalidAPIKey && e.category == providerAuthentication) ||
		(target == ErrApiKeyNotSet && e.category == providerConfiguration) ||
		(target == ErrRateLimited && e.category == providerRateLimit) ||
		(target == ErrProviderUnavailable && e.unavailable) ||
		(target == context.DeadlineExceeded && e.category == providerTimeout) ||
		(target == context.Canceled && e.category == providerCanceled)
}

func transportProviderFailure(err error, unavailable bool) *providerFailure {
	category := providerConnection
	switch {
	case errors.Is(err, context.Canceled):
		category = providerCanceled
	case errors.Is(err, context.DeadlineExceeded), providerTransportTimeout(err):
		category = providerTimeout
	}
	return &providerFailure{category: category, unavailable: unavailable}
}

// url.Error implements net.Error but may report false for Timeout when its
// underlying timeout was wrapped. Inspect the chain, including joined errors.
func providerTransportTimeout(err error) bool {
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range joined.Unwrap() {
			if providerTransportTimeout(child) {
				return true
			}
		}
	}
	if child := errors.Unwrap(err); child != nil {
		return providerTransportTimeout(child)
	}
	return false
}

// safeProviderFailure accepts wrapped errors but only copies locally assigned metadata.
// Unknown errors are classified without calling Error() or preserving their cause.
func safeProviderFailure(err error) *providerFailure {
	var failure *providerFailure
	if errors.As(err, &failure) {
		return failure
	}
	category := providerUnknown
	switch {
	case errors.Is(err, ErrApiKeyNotSet):
		category = providerConfiguration
	case errors.Is(err, ErrCompletionModelNotSet):
		category = providerMissingModel
	case errors.Is(err, ErrInvalidAPIKey):
		category = providerAuthentication
	case errors.Is(err, ErrRateLimited):
		category = providerRateLimit
	case errors.Is(err, context.Canceled):
		category = providerCanceled
	case errors.Is(err, context.DeadlineExceeded):
		category = providerTimeout
	case errors.Is(err, ErrProviderUnavailable):
		category = providerUnavailable
	}
	return &providerFailure{category: category, unavailable: errors.Is(err, ErrProviderUnavailable)}
}

func providerErrorFields(err error) []any {
	failure := safeProviderFailure(err)
	fields := []any{"provider", "openai_compatible", "category", string(failure.category)}
	if failure.status != 0 {
		fields = append(fields, "http_status", failure.status)
	}
	return fields
}
