package ai

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

const syntheticProviderPrivate = "SYNTHETIC_API_KEY SYNTHETIC_BEARER SYNTHETIC_PROMPT synthetic-customer@example.invalid SYNTHETIC_TICKET"

func assertNoProviderPrivate(t *testing.T, text string) {
	t.Helper()
	for _, marker := range []string{"SYNTHETIC_", "synthetic-customer@", "Authorization", "Bearer ", "provider.invalid", "credential="} {
		if strings.Contains(text, marker) {
			t.Fatal("private synthetic marker found in diagnostic output")
		}
	}
}

type syntheticProviderTimeout struct{}

func (syntheticProviderTimeout) Error() string   { return syntheticProviderPrivate }
func (syntheticProviderTimeout) Timeout() bool   { return true }
func (syntheticProviderTimeout) Temporary() bool { return true }

func TestProviderErrorSafeIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		category providerErrorCategory
		identity error
	}{
		{"missing", fmt.Errorf("%s: %w", syntheticProviderPrivate, ErrApiKeyNotSet), providerConfiguration, ErrApiKeyNotSet},
		{"authentication", fmt.Errorf("%s: %w", syntheticProviderPrivate, ErrInvalidAPIKey), providerAuthentication, ErrInvalidAPIKey},
		{"rate", errors.Join(errors.New(syntheticProviderPrivate), ErrRateLimited), providerRateLimit, ErrRateLimited},
		{"unavailable", fmt.Errorf("%s: %w", syntheticProviderPrivate, ErrProviderUnavailable), providerUnavailable, ErrProviderUnavailable},
		{"timeout", fmt.Errorf("%s: %w", syntheticProviderPrivate, context.DeadlineExceeded), providerTimeout, context.DeadlineExceeded},
		{"canceled", fmt.Errorf("%s: %w", syntheticProviderPrivate, context.Canceled), providerCanceled, context.Canceled},
		{"unknown", errors.New(syntheticProviderPrivate), providerUnknown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := safeProviderFailure(tc.err)
			if failure.category != tc.category || (tc.identity != nil && !errors.Is(failure, tc.identity)) {
				t.Fatal("error classification/identity changed")
			}
			assertNoProviderPrivate(t, fmt.Sprintf("%v %+v %#v %v", failure, failure, failure, providerErrorFields(tc.err)))
			if errors.Unwrap(failure) != nil {
				t.Fatal("unsafe upstream cause retained")
			}
		})
	}
	wrapped := fmt.Errorf("%s: %w", syntheticProviderPrivate, &providerFailure{category: providerPermission, status: 403})
	if got := safeProviderFailure(wrapped); got.category != providerPermission || got.status != 403 {
		t.Fatal("wrapped local metadata lost")
	}
	assertNoProviderPrivate(t, fmt.Sprint(providerErrorFields(wrapped)))
}

func TestProviderTransportErrorSafeIdentity(t *testing.T) {
	for _, tc := range []struct {
		err      error
		category providerErrorCategory
		identity error
	}{
		{context.Canceled, providerCanceled, context.Canceled},
		{context.DeadlineExceeded, providerTimeout, context.DeadlineExceeded},
		{syntheticProviderTimeout{}, providerTimeout, context.DeadlineExceeded},
		{errors.New(syntheticProviderPrivate), providerConnection, ErrProviderUnavailable},
	} {
		err := &url.Error{Op: "Post", URL: "https://SYNTHETIC_USER:SYNTHETIC_PASSWORD@provider.invalid/?credential=SYNTHETIC_QUERY", Err: fmt.Errorf("%s: %w", syntheticProviderPrivate, tc.err)}
		failure := transportProviderFailure(err, true)
		if failure.category != tc.category || !errors.Is(failure, tc.identity) || !errors.Is(failure, ErrProviderUnavailable) {
			t.Fatal("transport classification/identity changed")
		}
		assertNoProviderPrivate(t, fmt.Sprintf("%+v %#v %v", failure, failure, providerErrorFields(failure)))
	}
}
