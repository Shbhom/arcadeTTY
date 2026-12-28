package arcade

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/admission"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

func TestGameTimeoutConfiguration(t *testing.T) {
	t.Setenv(gameExecutionTimeoutEnv, "")
	if err := os.Unsetenv(gameExecutionTimeoutEnv); err != nil {
		t.Fatal(err)
	}
	got, err := configuredGameExecutionTimeout()
	if err != nil || got != 30*time.Minute {
		t.Fatalf("default timeout = %s, error = %v", got, err)
	}

	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"45m", 45 * time.Minute},
		{"250ms", 250 * time.Millisecond},
		{"1h15m", 75 * time.Minute},
		{"", 0},
		{"0s", 0},
		{"-1s", 0},
		{"30", 0},
		{"invalid", 0},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(gameExecutionTimeoutEnv, tc.value)
			got, err := configuredGameExecutionTimeout()
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatalf("got %s, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestGameTimeoutCause(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()

	ctx, cancel := newGameExecutionContext(parent, time.Nanosecond)
	defer cancel()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("game deadline not reached")
	}

	cleanupErr := errors.New("cleanup error")
	err := gameExecutionError(ctx, cleanupErr)
	for _, want := range []error{
		lifecycle.ErrGameExecutionTimeout,
		context.DeadlineExceeded,
		cleanupErr,
	} {
		if !errors.Is(err, want) {
			t.Fatalf("missing error %v in %v", want, err)
		}
	}
	if parent.Err() != nil {
		t.Fatal("game timeout canceled parent session")
	}
}

func TestGameTimeoutParentCancellation(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := newGameExecutionContext(parent, time.Hour)
	defer cancel()
	cancelParent()

	err := gameExecutionError(ctx, nil)
	if !errors.Is(err, context.Canceled) ||
		errors.Is(err, lifecycle.ErrGameExecutionTimeout) {
		t.Fatalf("wrong parent cancellation result: %v", err)
	}
}

func TestGameTimeoutParentDeadline(t *testing.T) {
	parent, cancelParent := context.WithDeadline(
		context.Background(), time.Now().Add(-time.Second),
	)
	defer cancelParent()
	ctx, cancel := newGameExecutionContext(parent, time.Hour)
	defer cancel()
	err := gameExecutionError(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, lifecycle.ErrGameExecutionTimeout) {
		t.Fatalf("wrong parent deadline result: %v", err)
	}
}

func TestGameTimeoutNormalCompletion(t *testing.T) {
	ctx, cancel := newGameExecutionContext(context.Background(), time.Hour)
	defer cancel()
	if err := gameExecutionError(ctx, nil); err != nil {
		t.Fatal(err)
	}
	runErr := errors.New("run failed")
	if err := gameExecutionError(ctx, runErr); err != runErr {
		t.Fatalf("normal error changed: %v", err)
	}
}

// Exercise the real development-mode process supervisor and the same
// finalization and workspace-cleanup helpers used by managedGameCommand.
func TestGameTimeoutProcessCleanup(t *testing.T) {
	t.Setenv("ARCADE_ENV", "development")

	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()

	gate, err := admission.NewQueuedGate(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.CloseAdmission()

	ticket, err := gate.Request(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.Cancel()

	release, err := ticket.Claim()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	waiting, err := gate.Request(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer waiting.Cancel()
	select {
	case <-waiting.Ready():
		t.Fatal("waiting player admitted too early")
	default:
	}

	ctx, cancel := newGameExecutionContext(parent, 500*time.Millisecond)
	defer cancel()

	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	binary := "/bin/sleep"
	if _, err := os.Stat(binary); err != nil {
		t.Fatal(err)
	}

	p, err := process.Start(ctx, process.Config{
		ID:          "game-timeout-test",
		Binary:      binary,
		Args:        []string{"30"},
		WorkingDir:  w.Path(),
		Rows:        24,
		Cols:        80,
		GracePeriod: 100 * time.Millisecond,
	})
	if p != nil {
		defer func() {
			if err := p.Close(); err != nil {
				t.Errorf("process cleanup: %v", err)
			}
		}()
	}
	if err != nil {
		t.Fatal(err)
	}

	// Even if the game has written a valid-looking score, timeout must
	// prevent score ingestion.
	if err := os.WriteFile(w.ScorePath(), []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	read := false
	score, runErr := finalizeGame(
		func() error {
			result, err := p.WaitContext(ctx)
			if err != nil {
				return err
			}
			return validateGameResult(ctx, result)
		},
		p.Close,
		func() (int, error) {
			read = true
			return w.ReadScore()
		},
	)
	runErr = gameExecutionError(ctx, runErr)
	if !errors.Is(runErr, lifecycle.ErrGameExecutionTimeout) || score != 0 || read {
		t.Fatalf("timeout result=%v, score=%d, score read=%t", runErr, score, read)
	}
	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("process cleanup not completed")
	}
	select {
	case <-waiting.Ready():
		t.Fatal("capacity released before workspace cleanup")
	default:
	}
	transferred, err := finishGameWorkspace(w, p.CleanupSucceeded(), release)
	if err != nil || transferred {
		t.Fatalf("workspace cleanup: transferred=%t err=%v", transferred, err)
	}
	if _, err := os.Stat(w.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace remains: %v", err)
	}
	release()
	select {
	case <-waiting.Ready():
	case <-time.After(time.Second):
		t.Fatal("capacity not transferred to waiting player")
	}
	nextRelease, err := waiting.Claim()
	if err != nil {
		t.Fatal(err)
	}
	nextRelease()
	if parent.Err() != nil {
		t.Fatal("game timeout canceled SSH session")
	}
}
