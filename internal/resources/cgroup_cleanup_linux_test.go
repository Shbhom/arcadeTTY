//go:build linux

package resources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWaitCgroupEmpty(t *testing.T) {
	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "cgroup.events"),
		[]byte("populated 0\nfrozen 0\n"),
		0600,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := waitCgroupEmpty(
		context.Background(),
		dir,
	); err != nil {
		t.Fatal(err)
	}
}

func TestWaitCgroupEmptyTimeout(t *testing.T) {
	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "cgroup.events"),
		[]byte("populated 1\nfrozen 0\n"),
		0600,
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Millisecond,
	)
	defer cancel()

	err = waitCgroupEmpty(ctx, dir)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWaitCgroupEmptyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	err := waitCgroupEmpty(ctx, t.TempDir())

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWaitCgroupEmptyInvalidEvents(t *testing.T) {
	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "cgroup.events"),
		[]byte("populated invalid\n"),
		0600,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := waitCgroupEmpty(
		context.Background(),
		dir,
	); err == nil {
		t.Fatal("expected invalid event error")
	}
}

func TestCgroupCleanupMissingGroup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")

	for i := 0; i < 10; i++ {
		if err := killCgroup(dir); err != nil {
			t.Fatal(err)
		}

		if err := removeCgroup(
			context.Background(),
			dir,
		); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCgroupCleanupMissingControlFiles(t *testing.T) {
	dir := t.TempDir()

	if err := killCgroup(dir); err == nil {
		t.Fatal("expected missing cgroup.kill error")
	}

	if err := waitCgroupEmpty(
		context.Background(),
		dir,
	); err == nil {
		t.Fatal("expected missing cgroup.events error")
	}
}

func TestRemovePopulatedCgroup(t *testing.T) {
	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "cgroup.events"),
		[]byte("populated 1\n"),
		0600,
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Millisecond,
	)
	defer cancel()

	err = removeCgroup(ctx, dir)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("group should still exist: %v", err)
	}
}
