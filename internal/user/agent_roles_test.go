package user

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

// In-memory driver: no PostgreSQL, sockets, environment variables or credentials.
// It executes the manager's actual prepared SQL boundary and stages writes until
// commit, so the tests detect partial writes and missing rollback independently.
type roleTestState struct {
	users                              map[int]roleTestUser
	pending                            map[int]roleTestUser
	writes, begins, commits, rollbacks int
	readError, writeError, commitError bool
}
type roleTestUser struct {
	name  string
	roles []string
}
type roleTestConnector struct{ state *roleTestState }
type roleTestDriver struct{}
type roleTestConn struct{ state *roleTestState }
type roleTestStmt struct {
	conn  *roleTestConn
	query string
}
type roleTestTx struct{ state *roleTestState }
type roleTestRows struct {
	columns []string
	values  [][]driver.Value
}

func (c roleTestConnector) Connect(context.Context) (driver.Conn, error) {
	return &roleTestConn{state: c.state}, nil
}
func (roleTestConnector) Driver() driver.Driver { return roleTestDriver{} }
func (roleTestDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("synthetic connector only")
}
func (c *roleTestConn) Prepare(q string) (driver.Stmt, error) {
	return &roleTestStmt{conn: c, query: q}, nil
}
func (*roleTestConn) Close() error { return nil }
func (c *roleTestConn) Begin() (driver.Tx, error) {
	c.state.begins++
	c.state.pending = make(map[int]roleTestUser)
	for id, u := range c.state.users {
		c.state.pending[id] = u
	}
	return &roleTestTx{c.state}, nil
}
func (s *roleTestStmt) Close() error { return nil }
func (*roleTestStmt) NumInput() int  { return -1 }
func (s *roleTestStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.conn.query(s.query, args)
}
func (s *roleTestStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.conn.exec(s.query, args)
}
func (c *roleTestConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	values := make([]driver.Value, len(args))
	for i, arg := range args {
		values[i] = arg.Value
	}
	return c.query(q, values)
}
func (tx *roleTestTx) Commit() error {
	tx.state.commits++
	if tx.state.commitError {
		tx.state.pending = nil
		return errors.New("SYNTHETIC_ROLE_PRIVATE commit failure")
	}
	tx.state.users = tx.state.pending
	tx.state.pending = nil
	return nil
}
func (tx *roleTestTx) Rollback() error    { tx.state.rollbacks++; tx.state.pending = nil; return nil }
func (r *roleTestRows) Columns() []string { return r.columns }
func (*roleTestRows) Close() error        { return nil }
func (r *roleTestRows) Next(dest []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(dest, r.values[0])
	r.values = r.values[1:]
	return nil
}
func (s *roleTestState) data() map[int]roleTestUser {
	if s.pending != nil {
		return s.pending
	}
	return s.users
}
func roleTestNames(value driver.Value) []string {
	var names pq.StringArray
	if err := names.Scan(value); err != nil {
		panic("invalid synthetic role array")
	}
	return names
}
func (c *roleTestConn) query(q string, args []driver.Value) (driver.Rows, error) {
	s := c.state
	switch {
	case strings.HasPrefix(q, "SELECT name FROM roles"):
		if s.readError {
			return nil, errors.New("SYNTHETIC_ROLE_PRIVATE read failure")
		}
		if !strings.Contains(q, "FOR SHARE") || s.pending == nil {
			return nil, errors.New("role locks require the write transaction")
		}
		rows := &roleTestRows{columns: []string{"name"}}
		seen := map[string]bool{}
		for _, name := range roleTestNames(args[0]) {
			if (name == "Agent" || name == "Admin") && !seen[name] {
				rows.values = append(rows.values, []driver.Value{name})
				seen[name] = true
			}
		}
		return rows, nil
	case strings.Contains(q, "WITH inserted_user AS"):
		s.writes++
		roles := roleTestNames(args[5])
		s.data()[102] = roleTestUser{args[1].(string), roles}
		if s.writeError {
			return nil, errors.New("SYNTHETIC_ROLE_PRIVATE insert failure")
		}
		return &roleTestRows{columns: []string{"user_id"}, values: [][]driver.Value{{int64(102)}}}, nil
	case strings.Contains(q, "FROM users u"):
		id := int(args[0].(int64))
		u, ok := s.data()[id]
		rows := &roleTestRows{columns: []string{"id", "first_name", "roles"}}
		if ok {
			roles, _ := pq.Array(u.roles).Value()
			rows.values = [][]driver.Value{{int64(id), u.name, roles}}
		}
		return rows, nil
	}
	return nil, errors.New("unexpected synthetic query")
}
func (c *roleTestConn) exec(q string, args []driver.Value) (driver.Result, error) {
	if !strings.Contains(q, "WITH not_removed_roles AS") {
		return nil, errors.New("unexpected synthetic write")
	}
	c.state.writes++
	c.state.data()[int(args[0].(int64))] = roleTestUser{args[1].(string), roleTestNames(args[4])}
	if c.state.writeError {
		return nil, errors.New("SYNTHETIC_ROLE_PRIVATE update failure")
	}
	return driver.RowsAffected(1), nil
}

func roleTestManager(t *testing.T) (*Manager, *roleTestState, *bytes.Buffer) {
	t.Helper()
	state := &roleTestState{users: map[int]roleTestUser{101: {"Original", []string{"Agent"}}}}
	db := sqlx.NewDb(sql.OpenDB(roleTestConnector{state}), "synthetic_roles")
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	lang, err := i18n.New([]byte(`{"_.code":"en","_.name":"English","validation.invalidRole":"Invalid role","globals.messages.somethingWentWrong":"Operation failed"}`))
	if err != nil {
		t.Fatal(err)
	}
	logs := new(bytes.Buffer)
	lo := logf.New(logf.Opts{Writer: logs})
	m := &Manager{db: db, i18n: lang, lo: &lo}
	queries, err := efs.ReadFile("queries.sql")
	if err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]**sqlx.Stmt{"insert-agent": &m.q.InsertAgent, "update-agent": &m.q.UpdateAgent, "get-user": &m.q.GetUser} {
		parts := strings.SplitN(string(queries), "-- name: "+name+"\n", 2)
		if len(parts) != 2 {
			t.Fatal("missing actual agent query")
		}
		q := strings.TrimSpace(strings.SplitN(parts[1], "-- name:", 2)[0])
		*target, err = db.Preparex(q)
		if err != nil {
			t.Fatal(err)
		}
	}
	return m, state, logs
}

func TestAgentRoleValidationCreateAndUpdate(t *testing.T) {
	for _, update := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			roles []string
			valid bool
		}{
			{"missing", nil, false}, {"empty", []string{}, false}, {"single", []string{"Agent"}, true},
			{"multiple", []string{"Agent", "Admin"}, true}, {"unknown", []string{"SYNTHETIC_UNKNOWN_ROLE"}, false},
			{"mixed", []string{"Agent", "SYNTHETIC_UNKNOWN_ROLE"}, false},
		} {
			t.Run(tc.name+map[bool]string{true: " update", false: " create"}[update], func(t *testing.T) {
				m, state, _ := roleTestManager(t)
				var err error
				if update {
					err = m.UpdateAgent(101, "Changed", "", "synthetic@example.test", tc.roles, true, "", "")
				} else {
					_, err = m.CreateAgent("Created", "", "synthetic@example.test", tc.roles)
				}
				if tc.valid {
					id := 102
					if update {
						id = 101
					}
					if err != nil || state.commits != 1 || !reflect.DeepEqual(state.users[id].roles, tc.roles) {
						t.Fatal("valid agent roles did not commit together")
					}
				} else {
					var apiErr envelope.Error
					if !errors.As(err, &apiErr) || apiErr.Code != 400 || state.writes != 0 || state.commits != 0 {
						t.Fatal("invalid roles reached an agent write")
					}
					if len(state.users) != 1 || state.users[101].name != "Original" || !reflect.DeepEqual(state.users[101].roles, []string{"Agent"}) {
						t.Fatal("rejected request changed stored agent data")
					}
				}
			})
		}
	}
}

func TestAgentRoleValidationRollsBackOnFailure(t *testing.T) {
	for _, update := range []bool{false, true} {
		for _, failure := range []string{"read", "write", "commit"} {
			t.Run(failure+map[bool]string{true: " update", false: " create"}[update], func(t *testing.T) {
				m, state, logs := roleTestManager(t)
				state.readError = failure == "read"
				state.writeError = failure == "write"
				state.commitError = failure == "commit"
				var err error
				if update {
					err = m.UpdateAgent(101, "Changed", "", "synthetic@example.test", []string{"Admin"}, true, "", "")
				} else {
					_, err = m.CreateAgent("Created", "", "synthetic@example.test", []string{"Admin"})
				}
				if err == nil || len(state.users) != 1 || state.users[101].name != "Original" || !reflect.DeepEqual(state.users[101].roles, []string{"Agent"}) {
					t.Fatal("failed transaction left changed agent data")
				}
				if failure == "read" && strings.Contains(logs.String()+err.Error(), "SYNTHETIC_ROLE_PRIVATE") {
					t.Fatal("role lookup error leaked")
				}
				if failure != "commit" && state.rollbacks != 1 {
					t.Fatal("transaction was not rolled back")
				}
			})
		}
	}
}
