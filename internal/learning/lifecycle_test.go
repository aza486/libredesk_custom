package learning

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLearningWorkersShutdownDuringProbeAndCloseOnce(t *testing.T) {
	started := make(chan struct{})
	var runs, closes atomic.Int32
	a := NewAvailability(func(ctx context.Context) error { close(started); <-ctx.Done(); return ctx.Err() }, nil)
	stop := StartWorkers(context.Background(), []func(context.Context){func(ctx context.Context) { runs.Add(1); _ = a.Check(ctx) }}, func() { closes.Add(1) })
	<-started
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); stop() }()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown stuck in probe")
	}
	if runs.Load() != 1 || closes.Load() != 1 {
		t.Fatal("duplicated worker or pool close")
	}
}

func TestLearningWorkersWaitForBothPools(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	var finished atomic.Int32
	workers := []func(context.Context){}
	for i := 0; i < 2; i++ {
		workers = append(workers, func(ctx context.Context) { <-ctx.Done(); finished.Add(1) })
	}
	stop := StartWorkers(parent, workers, func() {
		if finished.Load() != 2 {
			t.Error("pool closed before workers stopped")
		}
	})
	stop()
	stop()
}

func TestLearningWorkersRecoveryDoesNotRestartWorkers(t *testing.T) {
	var starts, closes atomic.Int32
	step, finished := make(chan bool), make(chan struct{})
	stop := StartWorkers(context.Background(), []func(context.Context){func(ctx context.Context) {
		starts.Add(1)
		now := time.Unix(1, 0)
		var failure error
		a := NewAvailability(func(context.Context) error { return failure }, nil)
		a.now = func() time.Time { return now }
		for {
			select {
			case <-ctx.Done():
				return
			case unavailable := <-step:
				failure = nil
				if unavailable {
					failure = syntheticSQLFailure("08006")
				}
				now = now.Add(availabilityErrorInterval)
				_ = a.Check(ctx)
				finished <- struct{}{}
			}
		}
	}}, func() { closes.Add(1) })
	for _, outage := range []bool{true, false, true, false} {
		step <- outage
		<-finished
	}
	stop()
	if starts.Load() != 1 || closes.Load() != 1 {
		t.Fatal("recovery restarted worker or leaked pool")
	}
}
