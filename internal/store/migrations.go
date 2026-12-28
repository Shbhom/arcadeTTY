package store

import (
	"context"
	"database/sql"
	"fmt"
)

const currentSchemaVersion = 3

// The triggers enforce the new constraints without rebuilding legacy tables.
const integrityGuards = `
CREATE TRIGGER arcade_scores_validate_insert
BEFORE INSERT ON scores
WHEN typeof(NEW.score) <> 'integer' OR NEW.score < 0
BEGIN
	SELECT RAISE(ABORT, 'score must be a non-negative integer');
END;

CREATE TRIGGER arcade_scores_validate_update
BEFORE UPDATE OF score ON scores
WHEN typeof(NEW.score) <> 'integer' OR NEW.score < 0
BEGIN
	SELECT RAISE(ABORT, 'score must be a non-negative integer');
END;

CREATE TRIGGER arcade_games_validate_insert
BEFORE INSERT ON games
WHEN typeof(NEW.slug) <> 'text'
	OR length(trim(NEW.slug)) = 0
	OR typeof(NEW.enabled) <> 'integer'
	OR NEW.enabled NOT IN (0, 1)
BEGIN
	SELECT RAISE(ABORT, 'invalid game slug or enabled flag');
END;

CREATE TRIGGER arcade_games_validate_update
BEFORE UPDATE OF slug, enabled ON games
WHEN typeof(NEW.slug) <> 'text'
	OR length(trim(NEW.slug)) = 0
	OR typeof(NEW.enabled) <> 'integer'
	OR NEW.enabled NOT IN (0, 1)
BEGIN
	SELECT RAISE(ABORT, 'invalid game slug or enabled flag');
END;
`

// migrateDatabase runs all pending migrations in one transaction. The
// SQLite connection is configured to begin write transactions immediately.
func migrateDatabase(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema migration: %w", err)
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	if version < 0 || version > currentSchemaVersion {
		return fmt.Errorf(
			"unsupported schema version %d; supported versions are 0 through %d",
			version,
			currentSchemaVersion,
		)
	}

	for version < currentSchemaVersion {
		next := version + 1

		switch next {
		case 1:
			// Keep the original schema and seed for fresh and legacy databases.
			err = execBaselineMigration(ctx, tx)
		case 2:
			err = migrateIntegrityGuards(ctx, tx)
		case 3:
			err = migrateUsernameGuards(ctx, tx)
		default:
			return fmt.Errorf("missing schema migration %d", next)
		}

		if err != nil {
			return fmt.Errorf("schema migration %d: %w", next, err)
		}

		// SQLite PRAGMA assignments do not accept bound parameters.
		// next is an internal migration number, never user input.
		if _, err := tx.ExecContext(
			ctx,
			fmt.Sprintf("PRAGMA user_version = %d", next),
		); err != nil {
			return fmt.Errorf("record schema version %d: %w", next, err)
		}

		version = next
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema migration: %w", err)
	}

	return nil
}

func execBaselineMigration(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("initialize baseline schema: %w", err)
	}

	return nil
}

func migrateIntegrityGuards(ctx context.Context, tx *sql.Tx) error {
	// Never silently discard or rewrite invalid existing data.
	checks := []struct {
		name  string
		query string
	}{
		{
			name: "foreign key violations",
			query: `SELECT EXISTS (
				SELECT 1 FROM pragma_foreign_key_check
			)`,
		},
		{
			name: "invalid scores",
			query: `SELECT EXISTS (
				SELECT 1 FROM scores
				WHERE typeof(score) <> 'integer' OR score < 0
			)`,
		},
		{
			name: "invalid games",
			query: `SELECT EXISTS (
				SELECT 1 FROM games
				WHERE typeof(slug) <> 'text'
					OR length(trim(slug)) = 0
					OR typeof(enabled) <> 'integer'
					OR enabled NOT IN (0, 1)
			)`,
		},
	}

	for _, check := range checks {
		var invalid bool

		if err := tx.QueryRowContext(ctx, check.query).Scan(&invalid); err != nil {
			return fmt.Errorf("check %s: %w", check.name, err)
		}

		if invalid {
			return fmt.Errorf("database contains %s; repair required before migration", check.name)
		}
	}

	if _, err := tx.ExecContext(ctx, integrityGuards); err != nil {
		return fmt.Errorf("install integrity guards: %w", err)
	}

	return nil
}

// Username validity is enforced for direct database writes as well as
// Store API calls. instr explicitly rejects embedded NUL bytes, which
// SQLite string pattern operations can otherwise treat as terminators.
const usernameGuards = `
CREATE TRIGGER arcade_users_validate_insert
BEFORE INSERT ON users
WHEN typeof(NEW.username) <> 'text'
	OR length(CAST(NEW.username AS BLOB)) NOT BETWEEN 3 AND 20
	OR instr(NEW.username, char(0)) > 0
	OR NEW.username GLOB '*[^A-Za-z0-9_-]*'
BEGIN
	SELECT RAISE(ABORT, 'invalid username');
END;

CREATE TRIGGER arcade_users_validate_update
BEFORE UPDATE OF username ON users
WHEN typeof(NEW.username) <> 'text'
	OR length(CAST(NEW.username AS BLOB)) NOT BETWEEN 3 AND 20
	OR instr(NEW.username, char(0)) > 0
	OR NEW.username GLOB '*[^A-Za-z0-9_-]*'
BEGIN
	SELECT RAISE(ABORT, 'invalid username');
END;
`

func migrateUsernameGuards(ctx context.Context, tx *sql.Tx) error {
	var invalid bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users
			WHERE typeof(username) <> 'text'
				OR length(CAST(username AS BLOB)) NOT BETWEEN 3 AND 20
				OR instr(username, char(0)) > 0
				OR username GLOB '*[^A-Za-z0-9_-]*'
		)
	`).Scan(&invalid); err != nil {
		return fmt.Errorf("check existing usernames: %w", err)
	}

	if invalid {
		return fmt.Errorf("database contains invalid usernames; repair required before migration")
	}

	if _, err := tx.ExecContext(ctx, usernameGuards); err != nil {
		return fmt.Errorf("install username guards: %w", err)
	}

	return nil
}
