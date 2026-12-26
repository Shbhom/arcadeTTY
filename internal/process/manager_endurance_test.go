package process

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"sync"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/testutil"
)

func TestManagerResourceLeaks(t *testing.T) {
	m := newTestManager(t)

	runCycle := func(i int) {
		t.Helper()

		ctx, cancel := context.WithCancel(
			context.Background(),
		)
		defer cancel()

		cfg := Config{
			ID:          fmt.Sprintf("game-%d", i),
			Binary:      "/bin/sleep",
			Args:        []string{"60"},
			GracePeriod: 200 * time.Millisecond,
		}

		// Normal process exit.
		if i%3 == 0 {
			cfg.Binary = "/bin/sh"
			cfg.Args = []string{"-c", "exit 0"}
		}

		p, err := m.Start(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}

		defer func() {
			if err := p.Close(); err != nil {
				t.Errorf("cleanup failed: %v", err)
			}
		}()

		switch i % 3 {
		case 0:
			// Wait for normal exit.
			waitCtx, stop := context.WithTimeout(
				context.Background(),
				3*time.Second,
			)
			defer stop()

			result, err := p.WaitContext(waitCtx)
			if err != nil {
				t.Fatal(err)
			}

			if result.Err != nil {
				t.Fatal(result.Err)
			}

		case 1:
			// Explicit termination.
			if err := p.Stop(); err != nil {
				t.Fatal(err)
			}

		case 2:
			// Context-triggered termination.
			cancel()

			select {
			case <-p.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("process cancellation timed out")
			}
		}

		if err := p.Close(); err != nil {
			t.Fatal(err)
		}

		waitForEmpty(t, m)
	}

	// Warm up all three execution paths.
	for i := 0; i < 3; i++ {
		runCycle(i)
	}
	runtime.GC()

	before := testutil.Snapshot(t)

	const cycles = 150

	for i := 0; i < cycles; i++ {
		runCycle(i)
	}

	// Allow asynchronous process watchers to finish.
	settled := testutil.WaitUntil(
		3*time.Second,
		func() bool {
			return runtime.NumGoroutine() <= before.Goroutines
		},
	)

	runtime.GC()

	after := testutil.Snapshot(t)

	t.Logf("execution cycles: %d", cycles)

	t.Logf(
		"descriptors: before=%d after=%d delta=%d",
		before.Descriptors,
		after.Descriptors,
		after.Descriptors-before.Descriptors,
	)

	t.Logf(
		"goroutines: before=%d after=%d delta=%d",
		before.Goroutines,
		after.Goroutines,
		after.Goroutines-before.Goroutines,
	)

	t.Logf(
		"heap allocation: before=%d after=%d delta=%d bytes",
		before.HeapAlloc,
		after.HeapAlloc,
		int64(after.HeapAlloc)-int64(before.HeapAlloc),
	)

	t.Logf(
		"heap objects: before=%d after=%d delta=%d",
		before.HeapObjects,
		after.HeapObjects,
		int64(after.HeapObjects)-int64(before.HeapObjects),
	)

	if after.Descriptors > before.Descriptors+2 {
		t.Errorf(
			"possible descriptor leak: before=%d after=%d",
			before.Descriptors,
			after.Descriptors,
		)
	}

	if !settled || after.Goroutines > before.Goroutines {
		// Dump goroutine stacks to identify blocked workers.
		if profile := pprof.Lookup("goroutine"); profile != nil {
			_ = profile.WriteTo(os.Stderr, 2)
		}

		t.Errorf(
			"possible goroutine leak: before=%d after=%d",
			before.Goroutines,
			after.Goroutines,
		)
	}

	if m.Count() != 0 {
		t.Error("registry contains stale processes")
	}
}

func TestManagerConcurrentResourceLeaks(t *testing.T) {
	m := newTestManager(t)

	const (
		players = 15
		batches = 30
	)

	runBatch := func(batch int) {
		t.Helper()

		ctx, cancel := context.WithCancel(
			context.Background(),
		)
		defer cancel()

		processes := make([]*Process, 0, players)

		// Ensure cleanup even if the test fails.
		defer func() {
			for _, p := range processes {
				if err := p.Close(); err != nil {
					t.Errorf("cleanup failed: %v", err)
				}
			}
		}()

		// Start 15 simultaneous game processes.
		for i := 0; i < players; i++ {
			p, err := m.Start(ctx, Config{
				ID: fmt.Sprintf(
					"batch-%d-player-%d",
					batch,
					i,
				),
				Binary:      "/bin/sleep",
				Args:        []string{"60"},
				GracePeriod: 200 * time.Millisecond,
			})

			if err != nil {
				t.Fatal(err)
			}

			processes = append(processes, p)
		}

		if count := m.Count(); count != players {
			t.Fatalf(
				"expected %d active processes, got %d",
				players,
				count,
			)
		}

		var wg sync.WaitGroup

		errs := make(chan error, players)

		// Simulate simultaneous game termination.
		for _, p := range processes {
			wg.Add(1)

			go func(p *Process) {
				defer wg.Done()

				if err := p.Close(); err != nil {
					errs <- fmt.Errorf(
						"process %s: %w",
						p.Info().ID,
						err,
					)
				}
			}(p)
		}

		// Alternate between explicit cleanup and
		// cleanup racing with context cancellation.
		if batch%2 == 0 {
			cancel()
		}

		wg.Wait()
		close(errs)

		for err := range errs {
			t.Error(err)
		}

		waitForEmpty(t, m)

		for _, p := range processes {
			select {
			case <-p.Done():
			default:
				t.Error("process was not reaped")
			}

			select {
			case <-p.CleanupDone():
			default:
				t.Error("process cleanup did not finish")
			}
		}
	}

	// Warm up both execution paths.
	runBatch(-2)
	runBatch(-1)

	runtime.GC()

	before := testutil.Snapshot(t)

	for batch := 0; batch < batches; batch++ {
		runBatch(batch)

		// Observe resource growth every five batches.
		if (batch+1)%5 == 0 {
			runtime.GC()

			current := testutil.Snapshot(t)

			t.Logf(
				"batch=%d executions=%d descriptors=%d "+
					"goroutines=%d heap=%d objects=%d",
				batch+1,
				(batch+1)*players,
				current.Descriptors,
				current.Goroutines,
				current.HeapAlloc,
				current.HeapObjects,
			)
		}
	}

	settled := testutil.WaitUntil(
		3*time.Second,
		func() bool {
			return runtime.NumGoroutine() <= before.Goroutines
		},
	)

	runtime.GC()

	after := testutil.Snapshot(t)

	t.Logf("total executions: %d", players*batches)

	t.Logf(
		"descriptors: before=%d after=%d delta=%d",
		before.Descriptors,
		after.Descriptors,
		after.Descriptors-before.Descriptors,
	)

	t.Logf(
		"goroutines: before=%d after=%d delta=%d",
		before.Goroutines,
		after.Goroutines,
		after.Goroutines-before.Goroutines,
	)

	t.Logf(
		"heap allocation: before=%d after=%d delta=%d bytes",
		before.HeapAlloc,
		after.HeapAlloc,
		int64(after.HeapAlloc)-int64(before.HeapAlloc),
	)

	t.Logf(
		"heap objects: before=%d after=%d delta=%d",
		before.HeapObjects,
		after.HeapObjects,
		int64(after.HeapObjects)-int64(before.HeapObjects),
	)

	if after.Descriptors > before.Descriptors+2 {
		t.Error("possible descriptor leak")
	}

	if !settled || after.Goroutines > before.Goroutines {
		if profile := pprof.Lookup("goroutine"); profile != nil {
			_ = profile.WriteTo(os.Stderr, 2)
		}

		t.Error("possible goroutine leak")
	}

	if m.Count() != 0 {
		t.Error("registry contains stale processes")
	}
}
