package learning

import (
	"context"
	"crypto/x509"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type syntheticSQLFailure string

func (e syntheticSQLFailure) SQLState() string { return string(e) }
func (e syntheticSQLFailure) Error() string    { return "SYNTHETIC_PRIVATE_DETAIL" }

func TestAvailabilityNotConfigured(t *testing.T) {
	reports := 0
	a := NewAvailability(nil, func(s AvailabilityState) {
		reports++
		if s != NotConfigured {
			t.Fatal(s)
		}
	})
	for i := 0; i < 100; i++ {
		if a.Check(context.Background()) == nil {
			t.Fatal("disabled database ready")
		}
	}
	if reports != 1 || a.State() != NotConfigured {
		t.Fatal("disabled state")
	}
}

func TestAvailabilityOutageRecoveryAndRuntimeLoss(t *testing.T) {
	for _, service := range []string{"learning", "publisher"} {
		t.Run(service, func(t *testing.T) {
			now := time.Unix(1, 0)
			attempts, reports := 0, 0
			failure := error(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("SYNTHETIC_PRIVATE_DETAIL")})
			a := NewAvailability(func(ctx context.Context) error {
				attempts++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > availabilityTimeout {
					t.Fatal("unbounded probe")
				}
				return failure
			}, func(AvailabilityState) { reports++ })
			a.now = func() time.Time { return now }
			for i := 0; i < 100; i++ {
				if a.Check(context.Background()) == nil {
					t.Fatal("outage ready")
				}
			}
			if attempts != 1 || reports != 1 {
				t.Fatal("outage probe/log storm")
			}
			now = now.Add(availabilityInterval)
			failure = nil
			if a.Check(context.Background()) != nil || a.State() != Available {
				t.Fatal("no recovery")
			}
			a.ObserveDatabaseError(syntheticSQLFailure("08006"))
			if a.Check(context.Background()) == nil || a.State() != TemporarilyUnavailable {
				t.Fatal("runtime outage ignored")
			}
			now = now.Add(availabilityInterval)
			if a.Check(context.Background()) != nil || attempts != 3 {
				t.Fatal("no second recovery")
			}
			if reports != 4 {
				t.Fatal("wrong transition count", reports)
			}
		})
	}
}

func TestAvailabilityPermanentFailuresAndRevalidation(t *testing.T) {
	for _, tc := range []struct {
		err   error
		state AvailabilityState
	}{
		{syntheticSQLFailure("28P01"), AuthenticationError},
		{syntheticSQLFailure("42501"), PermissionError},
		{syntheticSQLFailure("42P01"), InitializationError},
		{syntheticSQLFailure("42703"), InitializationError},
		{x509.UnknownAuthorityError{}, ConfigurationError},
		{errors.New("SYNTHETIC_PRIVATE_DETAIL"), InitializationError},
		{&AvailabilityError{Available}, InitializationError},
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			now := time.Unix(1, 0)
			calls := 0
			err := tc.err
			a := NewAvailability(func(context.Context) error { calls++; return err }, nil)
			a.now = func() time.Time { return now }
			got := a.Check(context.Background())
			if got == nil || a.State() != tc.state || strings.Contains(got.Error(), "SYNTHETIC_PRIVATE_DETAIL") {
				t.Fatal("unsafe classification", a.State())
			}
			now = now.Add(availabilityInterval)
			_ = a.Check(context.Background())
			if calls != 1 {
				t.Fatal("permanent failure retried too fast")
			}
			now = now.Add(availabilityErrorInterval)
			err = nil
			if a.Check(context.Background()) != nil || calls != 2 {
				t.Fatal("did not revalidate after repair")
			}
		})
	}
}

func TestAvailabilitySeparatePoolsAndBusinessFailures(t *testing.T) {
	a := NewAvailability(func(context.Context) error { return nil }, nil)
	b := NewAvailability(func(context.Context) error { return syntheticSQLFailure("28P01") }, nil)
	if a.Check(context.Background()) != nil || b.Check(context.Background()) == nil {
		t.Fatal("separate availability")
	}
	for _, err := range []error{syntheticSQLFailure("40001"), syntheticSQLFailure("40P01"), syntheticSQLFailure("P0001"), syntheticSQLFailure("23505"), context.Canceled} {
		a.ObserveDatabaseError(err)
	}
	if a.State() != Available || b.State() != AuthenticationError {
		t.Fatal("business error changed database state")
	}
}

func TestAvailabilitySerializesProbesAndCancellation(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	a := NewAvailability(func(ctx context.Context) error {
		calls.Add(1)
		close(started)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Check(ctx) }()
	<-started
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a.Check(context.Background()) == nil {
				t.Error("in-flight probe marked ready")
			}
		}()
	}
	wg.Wait()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled probe ready")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled probe stuck")
	}
	close(release)
	if calls.Load() != 1 || a.State() != TemporarilyUnavailable {
		t.Fatal("duplicate probe")
	}
}

func TestAvailabilityLateSuccessCannotEraseKnownFailure(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	a := NewAvailability(func(context.Context) error { close(entered); <-release; return nil }, nil)
	done := make(chan error, 1)
	go func() { done <- a.Check(context.Background()) }()
	<-entered
	a.ObserveDatabaseError(syntheticSQLFailure("42501"))
	close(release)
	if <-done == nil || a.State() != PermissionError {
		t.Fatal("late success erased permission failure")
	}
}

func TestAvailabilityTimeoutAndUnknownStatesFailClosed(t *testing.T) {
	for _, err := range []error{context.DeadlineExceeded, driver.ErrBadConn, io.EOF, io.ErrUnexpectedEOF, syntheticSQLFailure("57P03")} {
		if classifyAvailability(err) != TemporarilyUnavailable {
			t.Fatal("temporary error")
		}
	}
	if classifyAvailability(&AvailabilityError{AvailabilityState("PRIVATE")}) != InitializationError {
		t.Fatal("unknown state accepted")
	}
	a := NewAvailability(func(ctx context.Context) error {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		return cancelled.Err()
	}, nil)
	if a.Check(context.Background()) == nil {
		t.Fatal("canceled operation ready")
	}
}

func TestAvailabilityUnknownDatabaseFailureBlocksUntilRevalidated(t *testing.T) {
	a := NewAvailability(func(context.Context) error { return nil }, nil)
	if a.Check(context.Background()) != nil {
		t.Fatal("initial readiness")
	}
	a.ObserveDatabaseError(errors.New("SYNTHETIC_PRIVATE_DETAIL"))
	if a.State() != InitializationError || a.Check(context.Background()) == nil {
		t.Fatal("unknown database failure left operations enabled")
	}
}
