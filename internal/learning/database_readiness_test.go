package learning

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/jmoiron/sqlx"
)

// A real database/sql pool over an entirely in-memory driver. No registered
// postgres driver, DSN, socket or network call is involved.
type readinessStub struct {
	mu         sync.Mutex
	values     []bool
	failure    error
	queries    int
	rolledBack bool
	readOnly   bool
}
type readinessConnector struct{ s *readinessStub }

func (c readinessConnector) Connect(context.Context) (driver.Conn, error) {
	return &readinessConn{c.s}, nil
}
func (c readinessConnector) Driver() driver.Driver { return readinessDriver{} }

type readinessDriver struct{}

func (readinessDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("unexpected direct driver open")
}

type readinessConn struct{ s *readinessStub }

func (c *readinessConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("probe must not prepare writes")
}
func (c *readinessConn) Close() error { return nil }
func (c *readinessConn) Begin() (driver.Tx, error) {
	return nil, errors.New("probe requires explicit read-only transaction")
}
func (c *readinessConn) BeginTx(_ context.Context, o driver.TxOptions) (driver.Tx, error) {
	c.s.readOnly = o.ReadOnly
	return c, nil
}
func (c *readinessConn) Ping(ctx context.Context) error { return ctx.Err() }
func (c *readinessConn) Commit() error                  { return errors.New("probe must not commit") }
func (c *readinessConn) Rollback() error                { c.s.rolledBack = true; return nil }
func (c *readinessConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.queries++
	if c.s.failure != nil {
		return nil, c.s.failure
	}
	if c.s.queries == 1 {
		return &readinessRows{empty: true}, nil
	}
	i := c.s.queries - 2
	if i >= len(c.s.values) {
		return nil, errors.New("unexpected probe query")
	}
	return &readinessRows{value: c.s.values[i]}, nil
}

type readinessRows struct {
	value bool
	empty bool
}

func (*readinessRows) Columns() []string { return []string{"ready"} }
func (*readinessRows) Close() error      { return nil }
func (r *readinessRows) Next(v []driver.Value) error {
	if r.empty {
		return io.EOF
	}
	v[0] = r.value
	r.empty = true
	return nil
}
func stubPool(t *testing.T, s *readinessStub) *sqlx.DB {
	t.Helper()
	db := sqlx.NewDb(sql.OpenDB(readinessConnector{s}), "synthetic")
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestDatabaseReadinessIsReadOnlyAndRechecksGuardsAndPermissions(t *testing.T) {
	for _, publisher := range []bool{false, true} {
		n := 2
		if publisher {
			n = 3
		}
		for failure := -1; failure < n; failure++ {
			values := make([]bool, n)
			for i := range values {
				values[i] = true
			}
			if failure >= 0 {
				values[failure] = false
			}
			s := &readinessStub{values: values}
			db := stubPool(t, s)
			err := checkDatabase(context.Background(), db, publisher)
			if failure < 0 && err != nil {
				t.Fatal("valid readiness failed")
			}
			if failure >= 0 {
				var unavailable *AvailabilityError
				if !errors.As(err, &unavailable) {
					t.Fatal("unsafe readiness succeeded")
				}
				want := InitializationError
				if failure == n-1 {
					want = PermissionError
				}
				if unavailable.State != want {
					t.Fatal("wrong diagnostic category")
				}
			}
			if !s.readOnly || !s.rolledBack {
				t.Fatal("probe transaction not read-only/closed")
			}
		}
	}
}

func TestDatabaseReadinessReturnsSchemaErrorsWithoutMutation(t *testing.T) {
	s := &readinessStub{failure: syntheticSQLFailure("42P01")}
	db := stubPool(t, s)
	a := NewAvailability(func(ctx context.Context) error { return CheckLearningDatabase(ctx, db) }, nil)
	if a.Check(context.Background()) == nil || a.State() != InitializationError {
		t.Fatal("missing schema accepted")
	}
	if !s.rolledBack {
		t.Fatal("probe transaction leaked")
	}
}

func TestUnavailableLearningNeverReportsPublicationOrReviewSuccess(t *testing.T) {
	a := NewAvailability(func(context.Context) error { return syntheticSQLFailure("08006") }, nil)
	embed := func(context.Context, string) ([]float64, error) {
		t.Fatal("unavailable database reached embedder")
		return nil, nil
	}
	m := &Manager{Availability: a, Embed: embed}
	if m.PublishOne(context.Background()) == nil {
		t.Fatal("fact publication success without database")
	}
	p := NewCasePublisher(nil, embed, true)
	p.Availability = a
	if p.PublishOne(context.Background()) == nil {
		t.Fatal("case publication success without database")
	}
	if _, err := m.Mutate(context.Background(), "", "", Mutation{}); err == nil {
		t.Fatal("mutation success without database")
	}
	if _, err := m.ReviewCase(context.Background(), "", "", CaseDecision{}); err == nil {
		t.Fatal("review success without database")
	}
	if _, err := m.List(context.Background(), Filter{}); err == nil {
		t.Fatal("read succeeded without database")
	}
}
