package arcade

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

func TestFinalizeGame(t *testing.T) {
	exitErr := errors.New("game exited unsuccessfully")
	bridgeErr := errors.New("terminal bridge failed")
	cleanupErr := errors.New("process cleanup failed")
	scoreErr := errors.New("score reading failed")

	tests := []struct {
		name       string
		runErr     error
		cleanupErr error
		scoreErr   error

		wantScore int
		wantErrs  []error
		wantCalls []string
	}{
		{
			name:      "successful_game",
			wantScore: 150,
			wantCalls: []string{
				"run",
				"cleanup",
				"score",
			},
		},
		{
			name:       "cleanup_failure",
			cleanupErr: cleanupErr,
			wantErrs:   []error{cleanupErr},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
		{
			name:     "abnormal_game_exit",
			runErr:   exitErr,
			wantErrs: []error{exitErr},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
		{
			name:     "terminal_bridge_failure",
			runErr:   bridgeErr,
			wantErrs: []error{bridgeErr},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
		{
			name:     "score_reading_failure",
			scoreErr: scoreErr,
			wantErrs: []error{scoreErr},
			wantCalls: []string{
				"run",
				"cleanup",
				"score",
			},
		},
		{
			name:       "execution_and_cleanup_failure",
			runErr:     exitErr,
			cleanupErr: cleanupErr,
			wantErrs: []error{
				exitErr,
				cleanupErr,
			},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string

			score, err := finalizeGame(
				func() error {
					calls = append(calls, "run")
					return tt.runErr
				},
				func() error {
					calls = append(calls, "cleanup")
					return tt.cleanupErr
				},
				func() (int, error) {
					calls = append(calls, "score")
					return 150, tt.scoreErr
				},
			)

			if score != tt.wantScore {
				t.Fatalf(
					"expected score %d, got %d",
					tt.wantScore,
					score,
				)
			}

			if len(tt.wantErrs) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				for _, expected := range tt.wantErrs {
					if !errors.Is(err, expected) {
						t.Errorf(
							"expected error %v, got %v",
							expected,
							err,
						)
					}
				}
			}

			if !slices.Equal(calls, tt.wantCalls) {
				t.Fatalf(
					"expected call order %v, got %v",
					tt.wantCalls,
					calls,
				)
			}
		})
	}
}

func TestFinalizeGameCleanupErrorNotDuplicated(t *testing.T) {
	expectedErr := errors.New("process cleanup failed")

	cleanupCalls := 0
	scoreCalls := 0

	score, err := finalizeGame(
		func() error {
			return nil
		},
		func() error {
			cleanupCalls++
			return expectedErr
		},
		func() (int, error) {
			scoreCalls++
			return 150, nil
		},
	)

	if err != expectedErr {
		t.Fatalf(
			"expected original cleanup error, got %v",
			err,
		)
	}

	if cleanupCalls != 1 {
		t.Fatalf(
			"expected one cleanup call, got %d",
			cleanupCalls,
		)
	}

	if scoreCalls != 0 {
		t.Fatal("score was read despite cleanup failure")
	}

	if score != 0 {
		t.Fatal("score was returned despite cleanup failure")
	}
}

func TestGameWorkspaceImmediateCleanup(t *testing.T) {
	for _, completed := range []bool{false, true} {
		w, err := workspace.New()
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = w.Close()
		})

		var signal chan struct{}

		if completed {
			signal = make(chan struct{})
			close(signal)
		}

		transferred, err := finishGameWorkspace(
			w,
			signal,
			func() {
				t.Error("unexpected lifecycle ownership transfer")
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if transferred {
			t.Fatal("immediate cleanup transferred ownership")
		}

		if _, err := os.Stat(w.Path()); !errors.Is(
			err,
			os.ErrNotExist,
		) {
			t.Fatal("workspace was not removed")
		}
	}
}

func TestGameWorkspaceDeferredCleanup(t *testing.T) {
	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	succeeded := make(chan struct{})
	released := make(chan struct{})

	var once sync.Once

	complete := func() {
		once.Do(func() {
			close(succeeded)
		})
	}

	defer complete()

	transferred, err := finishGameWorkspace(
		w,
		succeeded,
		func() {
			close(released)
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if !transferred {
		t.Fatal("workspace ownership was not transferred")
	}

	if _, err := os.Stat(w.Path()); err != nil {
		t.Fatal("workspace removed before process cleanup")
	}

	select {
	case <-released:
		t.Fatal("lifecycle ownership released prematurely")
	default:
	}

	// Simulate successful automatic process recovery.
	complete()

	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("deferred workspace cleanup did not finish")
	}

	if _, err := os.Stat(w.Path()); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatal("workspace remains after successful recovery")
	}
}

func TestGameWorkspaceLifecycleShutdown(t *testing.T) {
	l := lifecycle.New()

	release, err := l.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	succeeded := make(chan struct{})

	var once sync.Once

	complete := func() {
		once.Do(func() {
			close(succeeded)
		})
	}
	defer complete()

	transferred, err := finishGameWorkspace(
		w,
		succeeded,
		release,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !transferred {
		t.Fatal("lifecycle ownership was not transferred")
	}

	l.BeginShutdown()

	// Shutdown must wait while resources remain unresolved.
	ctx, cancel := context.WithTimeout(
		context.Background(),
		20*time.Millisecond,
	)

	err = l.Wait(ctx)
	cancel()

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown completed prematurely: %v", err)
	}

	if _, err := os.Stat(w.Path()); err != nil {
		t.Fatal("workspace removed prematurely")
	}

	// Simulate successful process cleanup.
	complete()

	ctx, cancel = context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if err := l.Wait(ctx); err != nil {
		t.Fatalf("shutdown did not complete: %v", err)
	}

	if _, err := os.Stat(w.Path()); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatal("workspace remains after lifecycle shutdown")
	}
}
