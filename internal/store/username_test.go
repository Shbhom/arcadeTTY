package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestUsernameValidation(t *testing.T) {
	for _, name := range []string{
		"abc", "Shubhom", "A_b-9", strings.Repeat("a", 20),
	} {
		if err := ValidateUsername(name); err != nil {
			t.Errorf("valid username %q rejected: %v", name, err)
		}
	}
	for _, name := range []string{
		"", "ab", strings.Repeat("a", 21), " a-b", "a-b ",
		"a b", "a.b", "a/b", "a@b", "a\nb", "a\tb",
		"a\x00b", "\x1b[31mred", "café", "玩家",
		string([]byte{'a', 0xff, 'b'}),
	} {
		if err := ValidateUsername(name); !errors.Is(err, ErrInvalidUsername) {
			t.Errorf("invalid username %q: got %v", name, err)
		}
	}
}

func TestUsernameStoreEnforcement(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, name := range []string{"ab", "bad name", "bad\x00name", "\x1b[31mred", strings.Repeat("x", 21)} {
		if _, err := s.CreateUser(ctx, "bad-key", "key", name); !errors.Is(err, ErrInvalidUsername) {
			t.Errorf("invalid registration %q: %v", name, err)
		}
	}
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users", 0)

	u, err := s.CreateUser(ctx, "key-1", "key", "PlayerOne")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateUser(ctx, "key-2", "key", "playerone"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("expected username conflict, got %v", err)
	}
	if _, err := s.CreateUser(ctx, "key-1", "key", "OtherPlayer"); !errors.Is(err, ErrIdentityRegistered) {
		t.Fatalf("expected identity conflict, got %v", err)
	}
	v, err := s.CreateUser(ctx, "key-2", "key", "SecondPlayer")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.UpdateUsername(ctx, v.ID, "playerone"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("expected rename conflict, got %v", err)
	}
	if err := s.UpdateUsername(ctx, u.ID, "bad\nname"); !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("expected invalid username error, got %v", err)
	}
	if err := s.UpdateUsername(ctx, 999999, "valid-name"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("expected missing user error, got %v", err)
	}

	// Renaming to a different capitalization of one's own name is legal.
	if err := s.UpdateUsername(ctx, u.ID, "PLAYERONE"); err != nil {
		t.Fatal(err)
	}
	// Submitting the existing name is legal as well.
	if err := s.UpdateUsername(ctx, u.ID, "PLAYERONE"); err != nil {
		t.Fatal(err)
	}
	got, err := s.UserByFingerprint(ctx, "key-1")
	if err != nil || got == nil || got.ID != u.ID || got.Username != "PLAYERONE" {
		t.Fatalf("unexpected saved user: %+v, %v", got, err)
	}
	got, err = s.UserByFingerprint(ctx, "key-2")
	if err != nil || got == nil || got.Username != "SecondPlayer" {
		t.Fatalf("failed rename changed the user: %+v, %v", got, err)
	}
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users", 2)
}

func TestUsernameConcurrentRegistration(t *testing.T) {
	for _, sameIdentity := range []bool{false, true} {
		name := "username"
		want := ErrUsernameTaken
		if sameIdentity {
			name = "identity"
			want = ErrIdentityRegistered
		}

		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			const workers = 12
			results := make(chan error, workers)
			var wg sync.WaitGroup

			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					fingerprint := fmt.Sprintf("identity-%d", i)
					username := "SharedName"
					if i%2 == 0 {
						username = "sharedname"
					}
					if sameIdentity {
						fingerprint = "same-identity"
						username = fmt.Sprintf("player-%d", i)
					}
					_, err := s.CreateUser(ctx, fingerprint, "key", username)
					results <- err
				}(i)
			}

			wg.Wait()
			close(results)

			success := 0
			for err := range results {
				if err == nil {
					success++
				} else if !errors.Is(err, want) {
					t.Errorf("expected %v, got %v", want, err)
				}
			}
			if success != 1 {
				t.Fatalf("expected one successful registration, got %d", success)
			}
			assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users", 1)
		})
	}
}

func TestUsernameDatabaseGuards(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, "valid-key", "key", "valid-user")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ab", "bad name", "a\x00b", "a\nb", "\x1b[31mred", "café", strings.Repeat("x", 21)} {
		_, err := s.db.ExecContext(ctx,
			"INSERT INTO users (username, fingerprint, public_key) VALUES (?, 'other', 'key')", name)
		if err == nil || !strings.Contains(err.Error(), "invalid username") {
			t.Errorf("database accepted or misclassified insert %q: %v", name, err)
		}
		_, err = s.db.ExecContext(ctx, "UPDATE users SET username = ? WHERE id = ?", name, u.ID)
		if err == nil || !strings.Contains(err.Error(), "invalid username") {
			t.Errorf("database accepted or misclassified update %q: %v", name, err)
		}
	}

	// Assert the existing account is unchanged after rejected writes.
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users WHERE username = 'valid-user'", 1)
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users", 1)
}

func TestUsernameMigrationFromVersionTwo(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		name := "valid"
		if invalid {
			name = "invalid"
		}

		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "v2.db")
			db := openRawMigrationDB(t, path)
			migrationExec(t, db, schema)
			migrationExec(t, db, integrityGuards)
			migrationExec(t, db, "PRAGMA user_version = 2")

			username := "LegacyName"
			if invalid {
				username = "bad\x00name"
			}
			migrationExec(t, db,
				"INSERT INTO users (id, username, fingerprint, public_key) VALUES (42, ?, 'legacy', 'key')", username)

			if err := db.Close(); err != nil {
				t.Fatal(err)
			}

			s, err := OpenStore(path)
			if invalid {
				if s != nil {
					_ = s.Close()
					t.Fatal("invalid legacy database opened")
				}
				if err == nil || !strings.Contains(err.Error(), "invalid usernames") {
					t.Fatalf("expected invalid username migration error, got %v", err)
				}
				db = openRawMigrationDB(t, path)
				assertMigrationInt(t, db, "PRAGMA user_version", 2)
				assertMigrationInt(t, db, "SELECT COUNT(*) FROM users WHERE id = 42 AND instr(username, char(0)) > 0", 1)
				assertMigrationInt(t, db, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger'", 4)
				return
			}

			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			assertMigrationInt(t, s.db, "PRAGMA user_version", currentSchemaVersion)
			assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users WHERE id = 42 AND username = 'LegacyName'", 1)
			assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger'", 6)
		})
	}
}
