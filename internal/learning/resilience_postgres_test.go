package learning

import (
	"context"
	"testing"
	"time"
)

// Future isolated CI only. isolated() already refuses any target except the
// explicitly supplied learning_test database on 127.0.0.1:55437. Never run here.
func TestPostgresLearningPoolRevalidatesAfterOwnedConnectionLoss(t *testing.T) {
	m := isolated(t)
	m.DB.MustExec(CaseV11Schema)
	m.DB.MustExec(CasePublisherV11Schema)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	now := time.Now()
	a := NewAvailability(func(ctx context.Context) error { return CheckLearningDatabase(ctx, m.DB) }, nil)
	a.now = func() time.Time { return now }
	if a.Check(ctx) != nil {
		t.Fatal("isolated initialized database not ready")
	}
	conn, err := m.DB.Connx(ctx)
	if err != nil {
		t.Fatal("isolated connection unavailable")
	}
	defer conn.Close()
	var pid int
	if conn.GetContext(ctx, &pid, `SELECT pg_backend_pid()`) != nil {
		t.Fatal("owned backend unavailable")
	}
	var terminated bool
	if m.DB.GetContext(ctx, &terminated, `SELECT pg_terminate_backend($1)`, pid) != nil || !terminated {
		t.Fatal("could not terminate owned test connection")
	}
	_, err = conn.ExecContext(ctx, `SELECT 1`)
	if err == nil {
		t.Fatal("terminated connection reported success")
	}
	conn.Close()
	a.ObserveDatabaseError(err)
	now = now.Add(availabilityErrorInterval)
	if a.Check(ctx) != nil || a.State() != Available {
		t.Fatal("pool did not reconnect and revalidate")
	}
}

func TestPostgresLearningBlocksMissingGuardUntilRepaired(t *testing.T) {
	m := isolated(t)
	m.DB.MustExec(CaseV11Schema)
	m.DB.MustExec(CasePublisherV11Schema)
	now := time.Now()
	a := NewAvailability(func(ctx context.Context) error { return CheckLearningDatabase(ctx, m.DB) }, nil)
	a.now = func() time.Time { return now }
	m.DB.MustExec(`ALTER TABLE public.rag_items DISABLE TRIGGER learning_review_activation_guard`)
	defer m.DB.Exec(`ALTER TABLE public.rag_items ENABLE TRIGGER learning_review_activation_guard`)
	if a.Check(context.Background()) == nil || a.State() != InitializationError {
		t.Fatal("missing security guard accepted")
	}
	m.DB.MustExec(`ALTER TABLE public.rag_items ENABLE TRIGGER learning_review_activation_guard`)
	now = now.Add(availabilityErrorInterval)
	if a.Check(context.Background()) != nil {
		t.Fatal("repaired schema did not recover")
	}
}
