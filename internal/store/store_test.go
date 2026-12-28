package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()

	s, err := OpenStore(
		filepath.Join(t.TempDir(), "arcade.db"),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})

	return s
}

func TestStoreConnectionSettings(t *testing.T) {
	s := newTestStore(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	if err := verifyDatabaseSettings(ctx, s.db); err != nil {
		t.Fatal(err)
	}

	stats := s.db.Stats()

	if stats.MaxOpenConnections != 1 {
		t.Fatalf(
			"expected one maximum connection, got %d",
			stats.MaxOpenConnections,
		)
	}

	if stats.OpenConnections != 1 || stats.Idle != 1 {
		t.Fatalf("unexpected pool state: %+v", stats)
	}

	// Force physical connections to close when returned
	// to the pool and verify replacement connections.
	s.db.SetMaxIdleConns(0)

	if err := verifyDatabaseSettings(ctx, s.db); err != nil {
		t.Fatalf("replacement connection: %v", err)
	}

	s.db.SetMaxIdleConns(1)

	t.Log("database connection settings verified")
}

func TestStoreDatabasePath(t *testing.T) {
	path := filepath.Join(
		t.TempDir(),
		"arcade test?#&+.db",
	)

	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() {
		t.Fatal("database must be a regular file")
	}

	t.Log("database filename preserved correctly")
}

func TestStoreInvalidPath(t *testing.T) {
	for _, path := range []string{
		"",
		":memory:",
		t.TempDir(),
	} {
		s, err := OpenStore(path)

		if s != nil {
			_ = s.Close()
		}

		if err == nil {
			t.Errorf(
				"expected database initialization failure for %q",
				path,
			)
		}
	}
}

func TestStoreConnectionCancellation(t *testing.T) {
	s := newTestStore(t)

	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// The only available database connection is occupied.
	ctx, cancel := context.WithTimeout(
		context.Background(),
		50*time.Millisecond,
	)
	defer cancel()

	_, err = s.UserByFingerprint(ctx, "missing-user")

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}

	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	// Ensure the pool remains usable after cancellation.
	_, err = s.ListGames(context.Background())
	if err != nil {
		t.Fatalf("connection did not recover: %v", err)
	}

	t.Log("connection cancellation and recovery verified")
}

func TestStoreForeignKeyEnforcement(t *testing.T) {
	s := newTestStore(t)

	err := s.AddScore(
		context.Background(),
		999999,
		"demo",
		100,
	)

	if err == nil {
		t.Fatal("score accepted for nonexistent user")
	}

	t.Log("foreign key enforcement verified")
}

func TestStoreConcurrentOperations(t *testing.T) {
	s := newTestStore(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		15*time.Second,
	)
	defer cancel()

	const workers = 20

	var wg sync.WaitGroup

	failures := make(chan error, workers)

	for i := 1; i <= workers; i++ {
		wg.Add(1)

		go func(i int) {
			defer wg.Done()

			fingerprint := fmt.Sprintf("fingerprint-%d", i)
			username := fmt.Sprintf("player-%d", i)

			user, err := s.CreateUser(
				ctx,
				fingerprint,
				"test-public-key",
				username,
			)
			if err != nil {
				failures <- fmt.Errorf("create user %d: %w", i, err)
				return
			}

			found, err := s.UserByFingerprint(ctx, fingerprint)
			if err != nil {
				failures <- err
				return
			}

			if found == nil || found.ID != user.ID {
				failures <- fmt.Errorf("user %d lookup mismatch", i)
				return
			}

			_, _, err = s.AddScoreIfTop10(
				ctx,
				user.ID,
				"demo",
				i,
			)
			if err != nil {
				failures <- fmt.Errorf("insert score %d: %w", i, err)
				return
			}
		}(i)
	}

	wg.Wait()
	close(failures)

	for err := range failures {
		t.Error(err)
	}

	if t.Failed() {
		return
	}

	scores, err := s.TopScoresWithNames(
		ctx,
		"demo",
		20,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(scores) != 10 {
		t.Fatalf("expected 10 scores, got %d", len(scores))
	}

	for i, score := range scores {
		want := workers - i

		if score.Score != want {
			t.Fatalf(
				"rank %d: expected score %d, got %d",
				i+1,
				want,
				score.Score,
			)
		}
	}

	stats := s.db.Stats()

	if stats.InUse != 0 {
		t.Fatalf("database connections remain in use: %+v", stats)
	}

	if stats.OpenConnections > 1 {
		t.Fatalf("connection limit exceeded: %+v", stats)
	}

	t.Log("concurrent database operations verified")
}
