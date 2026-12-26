//go:build linux

package resources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxGameCgroupIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	gamesPath, err := initializeHierarchy()
	if err != nil {
		t.Fatalf("initialize hierarchy: %v", err)
	}

	ctx := context.Background()
	limits := DefaultGameLimits()

	createGroup := func(id string) string {
		t.Helper()

		group, err := createGameCgroup(
			ctx,
			gamesPath,
			id,
			limits,
		)

		if err != nil {
			t.Fatalf("create game cgroup %s: %v", id, err)
		}

		t.Cleanup(func() {
			if err := os.Remove(group); err != nil &&
				!errors.Is(err, os.ErrNotExist) {
				t.Errorf("remove group %s: %v", id, err)
			}
		})

		return group
	}

	first := createGroup("game-001")
	second := createGroup("game-002")

	t.Run("independent groups", func(t *testing.T) {
		if first == second {
			t.Fatal("game cgroups must be independent")
		}

		for _, group := range []string{first, second} {
			info, err := os.Stat(group)
			if err != nil {
				t.Fatal(err)
			}

			if !info.IsDir() {
				t.Fatalf("not a directory: %s", group)
			}

			if filepath.Dir(group) != gamesPath {
				t.Fatalf("unexpected group location: %s", group)
			}
		}
	})

	t.Run("resource limits applied", func(t *testing.T) {
		expected := map[string]string{
			"cpu.max":          "25000 100000",
			"memory.high":      "33554432",
			"memory.max":       "67108864",
			"memory.swap.max":  "0",
			"pids.max":         "32",
			"memory.oom.group": "1",
		}

		for _, group := range []string{first, second} {
			for name, want := range expected {
				got, err := readCgroupFile(group, name)
				if err != nil {
					t.Fatal(err)
				}

				if got != want {
					t.Errorf(
						"%s/%s: got %q, want %q",
						group, name, got, want,
					)
				}
			}
		}
	})

	t.Run("groups initially empty", func(t *testing.T) {
		for _, group := range []string{first, second} {
			content, err := readCgroupFile(
				group,
				"cgroup.procs",
			)

			if err != nil {
				t.Fatal(err)
			}

			if content != "" {
				t.Fatalf("unexpected processes: %s", content)
			}
		}
	})

	t.Run("duplicate group rejected", func(t *testing.T) {
		group, err := createGameCgroup(
			ctx,
			gamesPath,
			"game-001",
			limits,
		)

		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("unexpected error: %v", err)
		}

		if group != "" {
			t.Fatalf("unexpected group: %s", group)
		}
	})

	t.Run("independent resource configuration", func(t *testing.T) {
		if err := writeCgroupFile(
			first,
			"pids.max",
			"16",
		); err != nil {
			t.Fatal(err)
		}

		firstLimit, err := readCgroupFile(first, "pids.max")
		if err != nil {
			t.Fatal(err)
		}

		secondLimit, err := readCgroupFile(second, "pids.max")
		if err != nil {
			t.Fatal(err)
		}

		if firstLimit != "16" || secondLimit != "32" {
			t.Fatalf(
				"unexpected limits: first=%s second=%s",
				firstLimit,
				secondLimit,
			)
		}
	})

	t.Run("aggregate limits preserved", func(t *testing.T) {
		if err := verifyAggregateLimits(
			filepath.Dir(gamesPath),
			DefaultServerLimits(),
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("independent group removal", func(t *testing.T) {
		if err := os.Remove(first); err != nil {
			t.Fatal(err)
		}

		if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("first group still exists: %v", err)
		}

		if _, err := os.Stat(second); err != nil {
			t.Fatalf("second group affected by removal: %v", err)
		}

		if err := os.Remove(second); err != nil {
			t.Fatal(err)
		}

		entries, err := os.ReadDir(gamesPath)
		if err != nil {
			t.Fatal(err)
		}

		for _, entry := range entries {
			if entry.IsDir() {
				t.Errorf("unexpected remaining group: %s", entry.Name())
			}
		}
	})

	t.Log("Individual game cgroup integration successful")
}
