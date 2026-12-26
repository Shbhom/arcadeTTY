package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestLifecycleAcquireRelease(t *testing.T) {
	l := New()

	release, err := l.Acquire()
	if err != nil {
		t.Fatal(err)
	}

	release()

	l.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := l.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleRejectAfterShutdown(t *testing.T) {
	l := New()

	l.BeginShutdown()

	_, err := l.Acquire()

	if !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("expected ErrShuttingDown, got %v", err)
	}
}

func TestLifecycleContextCancellation(t *testing.T) {
	l := New()

	l.BeginShutdown()

	select {
	case <-l.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("application context was not cancelled")
	}
}

func TestLifecycleWaitForActiveExecution(t *testing.T) {
	l := New()

	release, err := l.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	l.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		100*time.Millisecond,
	)
	defer cancel()

	if err := l.Wait(ctx); !errors.Is(
		err,
		context.DeadlineExceeded,
	) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}

	release()

	ctx2, cancel2 := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel2()

	if err := l.Wait(ctx2); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleConcurrentExecutions(t *testing.T) {
	l := New()

	const executions = 100

	var wg sync.WaitGroup

	for i := 0; i < executions; i++ {
		release, err := l.Acquire()
		if err != nil {
			t.Fatal(err)
		}

		wg.Add(1)

		go func(release func()) {
			defer wg.Done()
			defer release()

			<-l.Context().Done()
		}(release)
	}

	l.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	if err := l.Wait(ctx); err != nil {
		t.Fatal(err)
	}

	wg.Wait()
}

func TestLifecycleIdempotentShutdown(t *testing.T) {
	l := New()

	release, err := l.Acquire()
	if err != nil {
		t.Fatal(err)
	}

	release()
	release()

	l.BeginShutdown()
	l.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := l.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleConcurrentShutdownAndAcquire(t *testing.T) {
	l := New()

	var wg sync.WaitGroup

	start := make(chan struct{})

	for i := 0; i < 100; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			release, err := l.Acquire()
			if errors.Is(err, ErrShuttingDown) {
				return
			}

			if err != nil {
				t.Error(err)
				return
			}

			defer release()

			<-l.Context().Done()
		}()
	}

	close(start)

	l.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	if err := l.Wait(ctx); err != nil {
		t.Fatal(err)
	}

	wg.Wait()
}

func TestLifecycleCloseAdmission(t *testing.T) {
	l := New()

	release, err := l.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	defer l.BeginShutdown()

	l.CloseAdmission()

	if !l.IsShuttingDown() {
		t.Fatal("expected admission to be closed")
	}

	if _, err := l.Acquire(); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("expected ErrShuttingDown, got %v", err)
	}

	if err := l.Context().Err(); err != nil {
		t.Fatalf("context cancelled prematurely: %v", err)
	}

	l.BeginShutdown()

	if !errors.Is(l.Context().Err(), context.Canceled) {
		t.Fatal("expected context cancellation")
	}

	release()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := l.Wait(ctx); err != nil {
		t.Fatalf("lifecycle shutdown failed: %v", err)
	}
}
