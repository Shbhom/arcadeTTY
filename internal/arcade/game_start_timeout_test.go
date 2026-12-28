package arcade

import (
	"context"
	"errors"
	"testing"

	"github.com/shubhom/arcadeTTY/internal/gamestart"
	"github.com/shubhom/arcadeTTY/internal/process"
)

func TestGameStartTimeoutResult(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("exit status 42")
	result := process.Result{
		ExitCode: gamestart.ExpiredExitCode,
		Err:      failure,
	}

	err := validateGameResult(ctx, result)
	if !errors.Is(err, gamestart.ErrStartTimeout) || !errors.Is(err, failure) {
		t.Fatalf("expected start timeout and underlying error, got %v", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := validateGameResult(canceled, result); !errors.Is(err, context.Canceled) ||
		errors.Is(err, gamestart.ErrStartTimeout) {
		t.Fatalf("parent cancellation must take precedence, got %v", err)
	}

	err = validateGameResult(ctx, process.Result{ExitCode: 1, Err: failure})
	if !errors.Is(err, failure) || errors.Is(err, gamestart.ErrStartTimeout) {
		t.Fatalf("ordinary process error misclassified: %v", err)
	}
}

func TestGameStartTimeoutSkipsScore(t *testing.T) {
	cleanupCalls := 0
	scoreReads := 0
	score, err := finalizeGame(
		func() error {
			return validateGameResult(context.Background(), process.Result{
				ExitCode: gamestart.ExpiredExitCode,
			})
		},
		func() error {
			cleanupCalls++
			return nil
		},
		func() (int, error) {
			scoreReads++
			return 12345, nil
		},
	)
	if !errors.Is(err, gamestart.ErrStartTimeout) {
		t.Fatalf("unexpected result: %v", err)
	}
	if cleanupCalls != 1 || scoreReads != 0 || score != 0 {
		t.Fatalf("cleanup calls=%d, score reads=%d, score=%d", cleanupCalls, scoreReads, score)
	}
}
