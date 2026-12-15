package testutil

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jmoiron/sqlx"
)

// FaultDB is an in-memory fault injector for real manager/logging boundaries.
// It never interprets a DSN, opens sockets or reads environment configuration.
func FaultDB(t *testing.T, failure error) (*sqlx.DB, *atomic.Int64) {
	t.Helper()
	calls := &atomic.Int64{}
	db := sqlx.NewDb(sql.OpenDB(faultConnector{failure, calls}), "postgres")
	t.Cleanup(func() { _ = db.Close() })
	return db, calls
}

type faultConnector struct {
	failure error
	calls   *atomic.Int64
}

func (c faultConnector) Connect(context.Context) (driver.Conn, error) { return faultConn{c}, nil }
func (c faultConnector) Driver() driver.Driver                        { return faultDriver{} }

type faultDriver struct{}

func (faultDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector required") }

type faultConn struct{ faultConnector }

func (c faultConn) Prepare(string) (driver.Stmt, error) { return faultStmt{c.faultConnector}, nil }
func (faultConn) Close() error                          { return nil }
func (faultConn) Begin() (driver.Tx, error)             { return faultTx{}, nil }

type faultTx struct{}

func (faultTx) Commit() error   { return nil }
func (faultTx) Rollback() error { return nil }

type faultStmt struct{ faultConnector }

func (faultStmt) Close() error  { return nil }
func (faultStmt) NumInput() int { return -1 }
func (s faultStmt) fail() error {
	s.calls.Add(1)
	return s.failure
}
func (s faultStmt) Exec([]driver.Value) (driver.Result, error) { return nil, s.fail() }
func (s faultStmt) Query([]driver.Value) (driver.Rows, error)  { return nil, s.fail() }
