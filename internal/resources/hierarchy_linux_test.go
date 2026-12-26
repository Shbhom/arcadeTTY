//go:build linux

package resources

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxHierarchyIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	root := os.Getenv("ARCADE_CGROUP_ROOT")
	if root == "" {
		t.Fatal("ARCADE_CGROUP_ROOT is required")
	}

	gamesPath, err := initializeHierarchy()
	if err != nil {
		t.Fatalf("initialize hierarchy: %v", err)
	}

	expectedGamesPath := filepath.Join(root, "games")
	expectedServerPath := filepath.Join(root, "server")

	if gamesPath != expectedGamesPath {
		t.Fatalf(
			"unexpected games path: got %q, want %q",
			gamesPath,
			expectedGamesPath,
		)
	}

	t.Run("server process migrated", func(t *testing.T) {
		actual, err := discoverCgroupPath()
		if err != nil {
			t.Fatal(err)
		}

		if actual != expectedServerPath {
			t.Fatalf(
				"unexpected process cgroup: %s",
				actual,
			)
		}
	})

	t.Run("root contains no processes", func(t *testing.T) {
		content, err := readCgroupFile(root, "cgroup.procs")
		if err != nil {
			t.Fatal(err)
		}

		if content != "" {
			t.Fatalf("unexpected root processes: %s", content)
		}
	})

	t.Run("server contains current process", func(t *testing.T) {
		content, err := readCgroupFile(
			expectedServerPath,
			"cgroup.procs",
		)
		if err != nil {
			t.Fatal(err)
		}

		if err := validateExclusiveProcess(
			content,
			os.Getpid(),
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("games contains no processes", func(t *testing.T) {
		content, err := readCgroupFile(
			gamesPath,
			"cgroup.procs",
		)
		if err != nil {
			t.Fatal(err)
		}

		if content != "" {
			t.Fatalf("unexpected game processes: %s", content)
		}
	})

	t.Run("controllers enabled", func(t *testing.T) {
		for _, dir := range []string{root, gamesPath} {
			content, err := readCgroupFile(
				dir,
				"cgroup.subtree_control",
			)
			if err != nil {
				t.Fatal(err)
			}

			if err := validateControllers(content); err != nil {
				t.Fatalf("%s: %v", dir, err)
			}
		}
	})

	t.Run("aggregate limits preserved", func(t *testing.T) {
		if err := verifyAggregateLimits(
			root,
			DefaultServerLimits(),
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Log("Linux cgroup hierarchy initialized successfully")
}
