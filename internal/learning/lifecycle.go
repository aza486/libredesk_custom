package learning

import (
	"context"
	"sync"
)

// StartWorkers starts the fixed worker set once. Recovery reuses these workers
// and pools. The returned idempotent stop waits before closing either pool.
func StartWorkers(parent context.Context, workers []func(context.Context), closePools func()) func() {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	for _, run := range workers {
		wg.Add(1)
		go func() { defer wg.Done(); run(ctx) }()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			closePools()
		})
	}
}
