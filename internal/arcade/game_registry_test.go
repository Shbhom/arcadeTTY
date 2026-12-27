package arcade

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

			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}

			t.Setenv("ARCADE_ENV", "development")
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

func TestValidateGamesDirectory(t *testing.T) {
	tests := []struct {
		name    string
		mode    os.FileMode
		wantErr bool
	}{
		{"private directory", 0o700, false},
		{"standard directory", 0o755, false},
		{"group writable", 0o775, true},
		{"world writable", 0o757, true},
		{"fully writable", 0o777, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			if err := os.Chmod(dir, tt.mode); err != nil {
				t.Fatal(err)
			}

			err := validateGamesDirectory(dir, false)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected validation result: %v",
					err,
				)
			}
		})
	}
}

func TestValidateProductionOwnership(t *testing.T) {
	dir := t.TempDir()

	err := validateGamesDirectory(dir, true)

	if os.Geteuid() == 0 {
		if err != nil {
			t.Fatal(err)
		}
	} else if err == nil {
		t.Fatal("production accepted non-root ownership")
	}
}

func TestValidateGamesDirectoryChain(t *testing.T) {
	t.Run("trusted root", func(t *testing.T) {
		if err := validateGamesDirectoryChain(
			"/", true,
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("relative path", func(t *testing.T) {
		if err := validateGamesDirectoryChain(
			"bin", false,
		); err == nil {
			t.Fatal("relative directory was accepted")
		}
	})

	t.Run("writable ancestor", func(t *testing.T) {
		parent := t.TempDir()
		child := filepath.Join(parent, "games")

		if err := os.Mkdir(child, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Chmod(parent, 0o777); err != nil {
			t.Fatal(err)
		}

		if err := validateGamesDirectory(
			child, false,
		); err != nil {
			t.Fatal(err)
		}

		if err := validateGamesDirectoryChain(
			child, false,
		); err == nil {
			t.Fatal("writable ancestor was accepted")
		}
	})
}

func TestProductionOwnershipPolicy(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		want    bool
		wantErr bool
	}{
		{"default", "", false, false},
		{"development", "development", false, false},
		{"production", "production", true, false},
		{"invalid", "invalid", false, true},
		{"production typo", "prodution", false, true},
		{"uppercase", "PRODUCTION", false, true},
		{"whitespace", "production ", false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ARCADE_ENV", tt.env)

			got, err := requireProductionOwnership()

			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}

			if got != tt.want {
				t.Fatalf(
					"unexpected policy: got %v, want %v",
					got, tt.want,
				)
			}
		})
	}
}

func TestResolveGameBinaryOwnershipPolicy(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		dirMode os.FileMode
		wantErr bool
	}{
		{
			"development private directory",
			"development", 0o700, false,
		},
		{
			"development standard directory",
			"development", 0o755, false,
		},
		{
			"development group writable directory",
			"development", 0o775, true,
		},
		{
			"development world writable directory",
			"development", 0o757, true,
		},
		{
			"default environment",
			"", 0o700, false,
		},
		{
			"production untrusted directory chain",
			"production", 0o755, true,
		},
		{
			"invalid environment",
			"invalid", 0o755, true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			t.Setenv("ARCADE_ENV", tt.env)
			t.Setenv("ARCADE_GAMES_DIR", dir)

			if err := os.Chmod(
				dir, tt.dirMode,
			); err != nil {
				t.Fatal(err)
			}

			binary := filepath.Join(
				dir, gameBinaries["dino"],
			)

			if err := os.WriteFile(
				binary, []byte("test binary"), 0o600,
			); err != nil {
				t.Fatal(err)
			}

			if err := os.Chmod(
				binary, 0o755,
			); err != nil {
				t.Fatal(err)
			}

			if tt.env == "production" &&
				os.Geteuid() == 0 {
				t.Skip("requires non-root test user")
			}

			got, err := resolveGameBinary("dino")

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected resolution result: path=%q err=%v",
					got, err,
				)
			}

			if tt.wantErr {
				if got != "" {
					t.Fatalf(
						"rejected binary returned a path: %q",
						got,
					)
				}
				return
			}

			expected, err := filepath.EvalSymlinks(binary)
			if err != nil {
				t.Fatal(err)
			}

			if got != expected {
				t.Fatalf(
					"unexpected path: got %q, want %q",
					got, expected,
				)
			}
		})
	}
}
