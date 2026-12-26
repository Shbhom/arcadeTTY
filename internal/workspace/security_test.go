package workspace

import (
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestWorkspacePermissions(t *testing.T) {
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	info, err := os.Stat(w.Path())
	if err != nil {
		t.Fatal(err)
	}

	if !info.IsDir() {
		t.Fatal("workspace is not a directory")
	}

	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf(
			"workspace permissions: got %04o, want 0700",
			got,
		)
	}

	if err := w.WriteContext(map[string]string{
		"game": "dino",
	}); err != nil {
		t.Fatal(err)
	}

	info, err = os.Lstat(w.ContextPath())
	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() {
		t.Fatal("context is not a regular file")
	}

	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf(
			"context permissions: got %04o, want 0600",
			got,
		)
	}
}

func TestWorkspaceSeparation(t *testing.T) {
	const count = 15

	paths := make(map[string]struct{}, count)

	for i := 0; i < count; i++ {
		w, err := New()
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			if err := w.Close(); err != nil {
				t.Error(err)
			}
		})

		if _, exists := paths[w.Path()]; exists {
			t.Fatalf(
				"duplicate workspace: %s",
				w.Path(),
			)
		}

		paths[w.Path()] = struct{}{}

		if _, err := os.Lstat(w.ContextPath()); !os.IsNotExist(err) {
			t.Fatalf("expected absent context file, got %v", err)
		}

		if _, err := os.Lstat(w.ScorePath()); !os.IsNotExist(err) {
			t.Fatalf("expected absent score file, got %v", err)
		}
	}
}

func TestScoreFileValidation(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
		wantErr bool
	}{
		{"valid score", "1500", 1500, false},
		{"zero score", "0", 0, false},
		{"whitespace", " 1500\n", 1500, false},
		{"negative score", "-100", 0, true},
		{"empty file", "", 0, true},
		{"non-numeric score", "hello", 0, true},
		{"decimal score", "12.5", 0, true},
		{"multiple scores", "100\n200", 0, true},
		{"integer overflow", strings.Repeat("9", 32), 0, true},
		{"null byte", "100\x00", 0, true},
		{"maximum file size", "42" + strings.Repeat(" ", 62), 42, false},
		{"oversized file", "42" + strings.Repeat(" ", 63), 0, true},
		{"large file", strings.Repeat("9", 1024*1024), 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := New()
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				if err := w.Close(); err != nil {
					t.Error(err)
				}
			})

			if err := os.WriteFile(
				w.ScorePath(),
				[]byte(tt.content),
				0o600,
			); err != nil {
				t.Fatal(err)
			}

			score, err := w.ReadScore()

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected error: got %v, wantErr %v",
					err, tt.wantErr,
				)
			}

			if score != tt.want {
				t.Fatalf(
					"unexpected score: got %d, want %d",
					score, tt.want,
				)
			}
		})
	}
}

func TestScoreFileUnsafeObjects(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, w *Workspace)
	}{
		{
			name: "symbolic link outside workspace",
			setup: func(t *testing.T, w *Workspace) {
				target := t.TempDir() + "/external.txt"

				if err := os.WriteFile(
					target, []byte("9999"), 0o600,
				); err != nil {
					t.Fatal(err)
				}

				if err := os.Symlink(
					target, w.ScorePath(),
				); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "symbolic link inside workspace",
			setup: func(t *testing.T, w *Workspace) {
				target := w.Path() + "/other.txt"

				if err := os.WriteFile(
					target, []byte("9999"), 0o600,
				); err != nil {
					t.Fatal(err)
				}

				if err := os.Symlink(
					target, w.ScorePath(),
				); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "dangling symbolic link",
			setup: func(t *testing.T, w *Workspace) {
				if err := os.Symlink(
					w.Path()+"/missing.txt",
					w.ScorePath(),
				); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "directory",
			setup: func(t *testing.T, w *Workspace) {
				if err := os.Mkdir(
					w.ScorePath(), 0o700,
				); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "named pipe",
			setup: func(t *testing.T, w *Workspace) {
				if err := unix.Mkfifo(
					w.ScorePath(), 0o600,
				); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := New()
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				if err := w.Close(); err != nil {
					t.Error(err)
				}
			})

			tt.setup(t, w)

			type result struct {
				score int
				err   error
			}

			done := make(chan result, 1)

			go func() {
				score, err := w.ReadScore()
				done <- result{score: score, err: err}
			}()

			select {
			case got := <-done:
				if got.err == nil {
					t.Fatal("unsafe score file was accepted")
				}

				if got.score != 0 {
					t.Fatalf(
						"unexpected score: %d",
						got.score,
					)
				}

			case <-time.After(2 * time.Second):
				t.Fatal("reading unsafe score file blocked")
			}
		})
	}
}
