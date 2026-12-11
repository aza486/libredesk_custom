package learning

import (
	"context"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

var ErrUnavailable = errors.New("learning integration unavailable")

type AvailabilityState string

const (
	NotConfigured             AvailabilityState = "not_configured"
	TemporarilyUnavailable    AvailabilityState = "temporarily_unavailable"
	Available                 AvailabilityState = "available"
	ConfigurationError        AvailabilityState = "configuration_error"
	AuthenticationError       AvailabilityState = "authentication_error"
	PermissionError           AvailabilityState = "permission_error"
	InitializationError       AvailabilityState = "initialization_error"
	availabilityTimeout                         = 5 * time.Second
	availabilityInterval                        = 15 * time.Second
	availabilityErrorInterval                   = time.Minute
)

// AvailabilityError never retains an underlying error, DSN or database message.
type AvailabilityError struct{ State AvailabilityState }

func (e *AvailabilityError) Error() string { return "learning database is not ready" }
func (e *AvailabilityError) Unwrap() error { return ErrUnavailable }

// Availability reuses the sql pool; it never creates connections or workers of
// its own. Probes are lazy, serialized and read-only. Copies of Manager share it.
type Availability struct {
	mu         sync.Mutex
	probe      func(context.Context) error
	report     func(AvailabilityState)
	now        func() time.Time
	state      AvailabilityState
	next       time.Time
	probing    bool
	generation uint64
}

func NewAvailability(probe func(context.Context) error, report func(AvailabilityState)) *Availability {
	state := TemporarilyUnavailable
	if probe == nil {
		state = NotConfigured
	}
	a := &Availability{probe: probe, report: report, now: time.Now, state: state}
	if report != nil {
		report(state)
	}
	return a
}

func (a *Availability) State() AvailabilityState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// Check allows at most one probe every interval, including under request bursts.
// A concurrent probe fails closed instead of queuing an unbounded set of waiters.
func (a *Availability) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return &AvailabilityError{TemporarilyUnavailable}
	}
	a.mu.Lock()
	if a.probe == nil {
		a.mu.Unlock()
		return &AvailabilityError{NotConfigured}
	}
	if a.probing {
		a.mu.Unlock()
		return &AvailabilityError{TemporarilyUnavailable}
	}
	if a.now().Before(a.next) {
		state := a.state
		a.mu.Unlock()
		if state == Available {
			return nil
		}
		return &AvailabilityError{state}
	}
	a.probing = true
	generation := a.generation
	a.mu.Unlock()
	probeCtx, cancel := context.WithTimeout(ctx, availabilityTimeout)
	err := a.probe(probeCtx)
	// A driver/probe that finishes late must never mark a canceled request ready.
	if probeCtx.Err() != nil {
		err = probeCtx.Err()
	}
	cancel()
	state := classifyAvailability(err)
	a.mu.Lock()
	a.probing = false
	if generation != a.generation {
		state = a.state
		a.mu.Unlock()
		return &AvailabilityError{state}
	}
	if ctx.Err() != nil {
		// Cancellation is not a permanent database failure and does not add cooldown.
		a.mu.Unlock()
		return &AvailabilityError{TemporarilyUnavailable}
	}
	changed := state != a.state
	a.state = state
	interval := availabilityInterval
	if state != Available && state != TemporarilyUnavailable {
		interval = availabilityErrorInterval
	}
	a.next = a.now().Add(interval)
	a.mu.Unlock()
	if changed && a.report != nil {
		a.report(state)
	}
	if state != Available {
		return &AvailabilityError{state}
	}
	return nil
}

// ObserveDatabaseError invalidates readiness on database/transport failures in
// actual database operations. Callers must exclude domain/embedding failures;
// unknown database failures block operations until successful revalidation.
func (a *Availability) ObserveDatabaseError(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	var status *AvailabilityError
	if errors.As(err, &status) {
		return
	}
	var code interface{ SQLState() string }
	state := classifyAvailability(err)
	// Data conflicts/input errors retain the existing per-operation handling.
	if errors.As(err, &code) && (code.SQLState() == "40001" || code.SQLState() == "40P01" || code.SQLState() == "P0001" || len(code.SQLState()) >= 2 && code.SQLState()[:2] == "23") {
		return
	}
	a.mu.Lock()
	changed := state != a.state
	a.generation++
	a.state = state
	interval := availabilityInterval
	if state != TemporarilyUnavailable {
		interval = availabilityErrorInterval
	}
	a.next = a.now().Add(interval)
	a.mu.Unlock()
	if changed && a.report != nil {
		a.report(state)
	}
}

func classifyAvailability(err error) AvailabilityState {
	if err == nil {
		return Available
	}
	var status *AvailabilityError
	if errors.As(err, &status) {
		switch status.State {
		case NotConfigured, TemporarilyUnavailable, ConfigurationError, AuthenticationError, PermissionError, InitializationError:
			return status.State
		default:
			return InitializationError
		}
	}
	var code interface{ SQLState() string }
	if errors.As(err, &code) {
		s := code.SQLState()
		switch {
		case len(s) >= 2 && s[:2] == "28":
			return AuthenticationError
		case s == "42501":
			return PermissionError
		case len(s) >= 2 && (s[:2] == "08" || s[:2] == "53"), s == "57P01", s == "57P02", s == "57P03", s == "57014":
			return TemporarilyUnavailable
		default:
			return InitializationError
		}
	}
	var certificate x509.CertificateInvalidError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	if errors.As(err, &certificate) || errors.As(err, &authority) || errors.As(err, &hostname) {
		return ConfigurationError
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return TemporarilyUnavailable
	}
	// Unknown failures must not be interpreted as a harmless outage.
	return InitializationError
}
