package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveGameBinary(t *testing.T) {
	tests := []struct {
		name    string
		slug    string
		setup   func(t *testing.T, path string)
		wantErr bool
	}{
		{
			name: "valid executable",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				createTestBinary(t, path, 0o755)
			},
		},
		{
			name:    "unregistered game",
			slug:    "unknown",
			wantErr: true,
		},
		{
			name:    "path traversal",
			slug:    "../../bin/sh",
			wantErr: true,
		},
		{
			name:    "missing executable",
			slug:    "dino",
			wantErr: true,
		},
		{
			name: "non executable file",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				createTestBinary(t, path, 0o644)
			},
			wantErr: true,
		},
		{
			name: "directory instead of executable",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: true,
		},
		{
			name: "symbolic link outside games directory",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				target := filepath.Join(t.TempDir(), "external")
				createTestBinary(t, target, 0o755)

				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: true,
		},
		{
			name: "symbolic link inside games directory",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				target := filepath.Join(
					filepath.Dir(path), "other",
				)
				createTestBinary(t, target, 0o755)

				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: true,
		},
		{
			name: "group writable executable",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				createTestBinary(t, path, 0o775)
			},
			wantErr: true,
		},
		{
			name: "world writable executable",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				createTestBinary(t, path, 0o757)
			},
			wantErr: true,
		},
		{
			name: "setuid executable",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				createTestBinary(t, path, 0o755|os.ModeSetuid)
			},
			wantErr: true,
		},
		{
			name: "setgid executable",
			slug: "dino",
			setup: func(t *testing.T, path string) {
				createTestBinary(t, path, 0o755|os.ModeSetgid)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("ARCADE_GAMES_DIR", dir)

			path := filepath.Join(dir, "dino")

			if tt.setup != nil {
				tt.setup(t, path)
			}

			got, err := resolveGameBinary(tt.slug)

			if tt.wantErr {
				if err == nil {
					t.Fatalf(
						"expected rejection, got %q", got,
					)
				}

				if got != "" {
					t.Fatalf(
						"rejected binary returned path: %q", got,
					)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			expected, err := filepath.EvalSymlinks(path)
			if err != nil {
				t.Fatal(err)
			}

			if got != expected {
				t.Fatalf("got %q, want %q", got, expected)
			}

			if !filepath.IsAbs(got) {
				t.Fatal("resolved path must be absolute")
			}
		})
	}
}

func createTestBinary(
	t *testing.T,
	path string,
	mode os.FileMode,
) {
	t.Helper()

	if err := os.WriteFile(path, []byte("test binary"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Apply permissions explicitly to avoid umask interference.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	mask := os.ModePerm | os.ModeSetuid | os.ModeSetgid

	if info.Mode()&mask != mode&mask {
		t.Fatalf(
			"filesystem did not preserve requested mode: got %v, want %v",
			info.Mode()&mask,
			mode&mask,
		)
	}
}
