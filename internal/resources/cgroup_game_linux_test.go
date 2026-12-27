//go:build linux

package resources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateGameCgroupInvalidID(t *testing.T) {
	root := t.TempDir()

	group, err := createGameCgroup(
		context.Background(),
		root,
		"../invalid",
		DefaultGameLimits(),
	)

	if !errors.Is(err, ErrInvalidGroupID) {
		t.Fatalf("unexpected error: %v", err)
	}

	if group != "" {
		t.Fatalf("unexpected group: %s", group)
	}
}

func TestCreateGameCgroupInvalidLimits(t *testing.T) {
	root := t.TempDir()

	group, err := createGameCgroup(
		context.Background(),
		root,
		"test-game",
		Limits{},
	)

	if err == nil {
		t.Fatal("expected invalid limits error")
	}

	if group != "" {
		t.Fatalf("unexpected group: %s", group)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatal("unexpected cgroup directory created")
	}
}

func TestCreateGameCgroupCancelledContext(t *testing.T) {
	root := t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	group, err := createGameCgroup(
		ctx,
		root,
		"test-game",
		DefaultGameLimits(),
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}

	if group != "" {
		t.Fatalf("unexpected group: %s", group)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatal("unexpected cgroup directory created")
	}
}

func TestCreateGameCgroupDuplicate(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "test-game")

	if err := os.Mkdir(existing, 0755); err != nil {
		t.Fatal(err)
	}

	group, err := createGameCgroup(
		context.Background(),
		root,
		"test-game",
		DefaultGameLimits(),
	)

	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("unexpected error: %v", err)
	}

	if group != "" {
		t.Fatalf("unexpected group: %s", group)
	}

	if _, err := os.Stat(existing); err != nil {
		t.Fatalf("existing group was modified: %v", err)
	}
}

func TestCreateGameCgroupRollback(t *testing.T) {
	root := t.TempDir()

	// An ordinary filesystem does not automatically
	// provide kernel cgroup control files.
	group, err := createGameCgroup(
		context.Background(),
		root,
		"test-game",
		DefaultGameLimits(),
	)

	if err == nil {
		t.Fatal("expected resource configuration failure")
	}

	if group != "" {
		t.Fatalf("unexpected group: %s", group)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatal("failed cgroup creation was not rolled back")
	}
}

func TestCreateGameCgroupRollbackRetainsPath(t *testing.T) {
	root := t.TempDir()

	expectedErr := errors.New("resource configuration failed")

	applyLimits := func(path string, limits Limits) error {
		// Make the directory non-empty so os.Remove
		// cannot roll back its creation.
		if err := os.WriteFile(
			filepath.Join(path, "test-marker"),
			[]byte("test"),
			0600,
		); err != nil {
			return err
		}

		return expectedErr
	}

	path, err := createGameCgroupWithLimits(
		context.Background(),
		root,
		"test-game",
		DefaultGameLimits(),
		applyLimits,
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("configuration error was lost: %v", err)
	}

	if path != filepath.Join(root, "test-game") {
		t.Fatalf("resource ownership path was lost: %q", path)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected retained directory: %v", err)
	}
}
