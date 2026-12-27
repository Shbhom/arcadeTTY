package arcade

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/admission"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

func TestAdmissionConfiguration(t *testing.T) {
	t.Setenv("ARCADE_MAX_SESSIONS", "4")
	t.Setenv("ARCADE_MAX_GAMES", "2")
	t.Setenv("ARCADE_MAX_WAITING_SESSIONS", "8")
	t.Setenv("ARCADE_QUEUE_TIMEOUT", "30s")

	a, err := newAdmissionState()
	if err != nil {
		t.Fatal(err)
	}
	defer a.closeAdmission()

	if a.sessions.Snapshot().Limit != 4 {
		t.Fatal("incorrect session capacity")
	}

	if a.games.Snapshot().Limit != 2 {
		t.Fatal("incorrect game capacity")
	}

	if a.sessions.Snapshot().MaxWaiting != 8 {
		t.Fatal("incorrect waiting capacity")
	}

	if a.waitTimeout != 30*time.Second {
		t.Fatal("incorrect waiting timeout")
	}

	a.closeAdmission()

	if !a.sessions.Snapshot().Closed ||
		!a.games.Snapshot().Closed {
		t.Fatal("admission remained open")
	}
}

func TestAdmissionInvalidConfiguration(t *testing.T) {
	t.Setenv("ARCADE_MAX_SESSIONS", "15")
	t.Setenv("ARCADE_MAX_GAMES", "6")
	t.Setenv("ARCADE_MAX_WAITING_SESSIONS", "30")
	t.Setenv("ARCADE_QUEUE_TIMEOUT", "5m")

	tests := []struct {
		key   string
		value string
	}{
		{"ARCADE_MAX_SESSIONS", "0"},
		{"ARCADE_MAX_GAMES", "-1"},
		{"ARCADE_MAX_GAMES", "16"},
		{"ARCADE_MAX_WAITING_SESSIONS", "-1"},
		{"ARCADE_QUEUE_TIMEOUT", "0s"},
		{"ARCADE_QUEUE_TIMEOUT", "invalid"},
	}

	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)

			if _, err := newAdmissionState(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestGameAdmissionRetainedThroughCleanup(t *testing.T) {
	t.Setenv("ARCADE_ENV", "development")

	g, err := admission.NewGate(1)
	if err != nil {
		t.Fatal(err)
	}

	release, err := g.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	w, err := workspace.New()
	if err != nil {
		release()
		t.Fatal(err)
	}
	defer w.Close()

	cleanupSucceeded := make(chan struct{})
	releaseDone := make(chan struct{})

	transferred, err := finishGameWorkspace(
		w,
		cleanupSucceeded,
		func() {
			release()
			close(releaseDone)
		},
	)

	// Ensure the deferred cleanup can complete even
	// if an assertion fails below.
	defer func() {
		select {
		case <-cleanupSucceeded:
		default:
			close(cleanupSucceeded)
		}
	}()

	if err != nil {
		t.Fatal(err)
	}

	if !transferred {
		t.Fatal("cleanup ownership was not transferred")
	}

	if g.Snapshot().Active != 1 {
		t.Fatal("game slot released before cleanup")
	}

	if next, err := g.TryAcquire(
		context.Background(),
	); !errors.Is(err, admission.ErrCapacityReached) {
		if next != nil {
			next()
		}
		t.Fatalf("unexpected admission result: %v", err)
	}

	close(cleanupSucceeded)

	select {
	case <-releaseDone:
	case <-time.After(3 * time.Second):
		t.Fatal("game reservation was not released")
	}

	if g.Snapshot().Active != 0 {
		t.Fatal("game admission slot leaked")
	}
}
