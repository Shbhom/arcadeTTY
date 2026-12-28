package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func openRawMigrationDB(t *testing.T, path string) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close raw database: %v", err)
		}
	})

	return db
}

func migrationExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()

	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func assertMigrationInt(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()

	var got int
	if err := db.QueryRowContext(context.Background(), query).Scan(&got); err != nil {
		t.Fatal(err)
	}

	if got != want {
		t.Fatalf("%s: got %d, want %d", query, got, want)
	}
}

func TestSchemaMigrationFresh(t *testing.T) {
	s := newTestStore(t)

	assertMigrationInt(t, s.db, "PRAGMA user_version", currentSchemaVersion)
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM games WHERE slug = 'demo'", 1)
	assertMigrationInt(t, s.db,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name IN ('arcade_scores_validate_insert', 'arcade_scores_validate_update', 'arcade_games_validate_insert', 'arcade_games_validate_update')", 4)
}

func TestSchemaMigrationLegacyPreserved(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db := openRawMigrationDB(t, path)

	migrationExec(t, db, schema)
	migrationExec(t, db, `INSERT INTO users
		(id, username, fingerprint, public_key, created_at, updated_at)
		VALUES (42, 'legacy-player', 'legacy-fingerprint', 'legacy-key',
			'2026-01-01 12:00:00', '2026-01-02 12:00:00')`)
	migrationExec(t, db, `INSERT INTO games
		(slug, name, description, enabled)
		VALUES ('legacy-game', 'Legacy Game', 'Keep me', 1)`)
	migrationExec(t, db, `INSERT INTO scores
		(id, user_id, game_slug, score, created_at)
		VALUES (100, 42, 'legacy-game', 1234, '2026-01-03 12:00:00')`)
	assertMigrationInt(t, db, "PRAGMA user_version", 0)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Open twice: the second startup must not reapply migrations.
	for i := 0; i < 2; i++ {
		s, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })

		assertMigrationInt(t, s.db, "PRAGMA user_version", currentSchemaVersion)
		assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM users", 1)
		assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM games", 2)
		assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM scores", 1)

		user, err := s.UserByFingerprint(ctx, "legacy-fingerprint")
		if err != nil {
			t.Fatal(err)
		}
		if user == nil || user.ID != 42 || user.Username != "legacy-player" ||
			user.PublicKey != "legacy-key" ||
			user.CreatedAt != "2026-01-01 12:00:00" ||
			user.UpdatedAt != "2026-01-02 12:00:00" {
			t.Fatalf("legacy user changed: %+v", user)
		}

		assertMigrationInt(t, s.db, `SELECT COUNT(*) FROM scores
			WHERE id = 100 AND user_id = 42 AND game_slug = 'legacy-game'
			AND score = 1234 AND created_at = '2026-01-03 12:00:00'`, 1)
		assertMigrationInt(t, s.db, `SELECT COUNT(*) FROM games
			WHERE slug = 'legacy-game' AND name = 'Legacy Game'
			AND description = 'Keep me' AND enabled = 1`, 1)
		assertMigrationInt(t, s.db,
			"SELECT seq FROM sqlite_sequence WHERE name = 'users'", 42)
		assertMigrationInt(t, s.db,
			"SELECT seq FROM sqlite_sequence WHERE name = 'scores'", 100)

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSchemaMigrationVersionOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version1.db")
	db := openRawMigrationDB(t, path)
	migrationExec(t, db, schema)
	migrationExec(t, db, "PRAGMA user_version = 1")

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	assertMigrationInt(t, s.db, "PRAGMA user_version", currentSchemaVersion)
	assertMigrationInt(t, s.db,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name = 'arcade_scores_validate_insert'", 1)
}

func TestSchemaMigrationRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid-legacy.db")
	db := openRawMigrationDB(t, path)

	migrationExec(t, db, schema)
	migrationExec(t, db, "DELETE FROM games WHERE slug = 'demo'")
	migrationExec(t, db, `INSERT INTO users (id, username, fingerprint, public_key)
		VALUES (1, 'legacy', 'legacy-key', 'key')`)
	migrationExec(t, db, "INSERT INTO games (slug, name) VALUES ('legacy', 'Legacy')")
	migrationExec(t, db, "INSERT INTO scores (user_id, game_slug, score) VALUES (1, 'legacy', -5)")

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenStore(path)
	if s != nil {
		_ = s.Close()
		t.Fatal("invalid legacy database opened")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid scores") {
		t.Fatalf("expected invalid-score migration error, got %v", err)
	}

	db = openRawMigrationDB(t, path)
	assertMigrationInt(t, db, "PRAGMA user_version", 0)
	// Version 1 would have seeded demo. Its absence proves rollback.
	assertMigrationInt(t, db, "SELECT COUNT(*) FROM games WHERE slug = 'demo'", 0)
	assertMigrationInt(t, db, "SELECT COUNT(*) FROM scores WHERE score = -5", 1)
	assertMigrationInt(t, db, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger'", 0)
}

func TestSchemaMigrationFutureVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	db := openRawMigrationDB(t, path)
	migrationExec(t, db, "PRAGMA user_version = 999")

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenStore(path)
	if s != nil {
		_ = s.Close()
		t.Fatal("unsupported future schema opened")
	}
	if err == nil || !strings.Contains(err.Error(), "unsupported schema version") {
		t.Fatalf("expected unsupported version error, got %v", err)
	}

	db = openRawMigrationDB(t, path)
	assertMigrationInt(t, db, "PRAGMA user_version", 999)
	assertMigrationInt(t, db, "SELECT COUNT(*) FROM sqlite_master WHERE name = 'users'", 0)
}

func TestSchemaIntegrityGuards(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	user, err := s.CreateUser(ctx, "guard-fingerprint", "guard-key", "guard-player")
	if err != nil {
		t.Fatal(err)
	}

	// Zero is valid at the database layer.
	migrationExec(t, s.db,
		"INSERT INTO scores (user_id, game_slug, score) VALUES (?, 'demo', 0)", user.ID)

	checks := []struct {
		name  string
		query string
		args  []any
		want  string
	}{
		{"negative score", "INSERT INTO scores (user_id, game_slug, score) VALUES (?, 'demo', -1)", []any{user.ID}, "score must be"},
		{"fractional score", "INSERT INTO scores (user_id, game_slug, score) VALUES (?, 'demo', 1.5)", []any{user.ID}, "score must be"},
		{"text score", "INSERT INTO scores (user_id, game_slug, score) VALUES (?, 'demo', 'abc')", []any{user.ID}, "score must be"},
		{"score update", "UPDATE scores SET score = -9", nil, "score must be"},
		{"null slug", "INSERT INTO games (slug, name) VALUES (NULL, 'Invalid')", nil, "invalid game"},
		{"empty slug", "INSERT INTO games (slug, name) VALUES ('', 'Invalid')", nil, "invalid game"},
		{"invalid enabled", "INSERT INTO games (slug, name, enabled) VALUES ('invalid', 'Invalid', 2)", nil, "invalid game"},
		{"enabled update", "UPDATE games SET enabled = 2 WHERE slug = 'demo'", nil, "invalid game"},
		{"slug update", "UPDATE games SET slug = '' WHERE slug = 'demo'", nil, "invalid game"},
	}

	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			_, err := s.db.ExecContext(ctx, check.query, check.args...)
			if err == nil || !strings.Contains(err.Error(), check.want) {
				t.Fatalf("expected integrity guard rejection %q, got %v", check.want, err)
			}
		})
	}

	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM scores WHERE score = 0", 1)
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM games WHERE slug = 'demo' AND enabled = 1", 1)

	// Normal updates remain permitted.
	migrationExec(t, s.db, "UPDATE games SET enabled = 0 WHERE slug = 'demo'")
	migrationExec(t, s.db, "UPDATE scores SET score = 20")
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM games WHERE enabled = 0", 1)
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM scores WHERE score = 20", 1)
}
