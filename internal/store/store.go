package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	databaseBusyTimeout      = 2000
	databaseOperationTimeout = 5 * time.Second
	databaseStartupTimeout   = 10 * time.Second
)

var ErrUsernameTaken = errors.New("username already taken")

type Store struct {
	db *sql.DB
}

type User struct {
	ID          int64
	Username    string
	Fingerprint string
	PublicKey   string
	CreatedAt   string
	UpdatedAt   string
}

type GameRow struct {
	Slug        string
	Name        string
	Description string
}

type ScoreRow struct {
	Game     string
	Username string
	Score    int
	At       string
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL COLLATE NOCASE UNIQUE,
	fingerprint TEXT NOT NULL UNIQUE,
	public_key TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT (datetime('now')),
	updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS games (
	slug TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS scores (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	game_slug TEXT NOT NULL REFERENCES games(slug) ON DELETE CASCADE,
	score INTEGER NOT NULL,
	created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_scores_game_score
	ON scores(game_slug, score DESC);

INSERT OR IGNORE INTO games (slug, name, description)
VALUES ('demo', 'Demo Game', 'Placeholder game. Replace with a real game.');
`

func OpenStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}

	if path == ":memory:" {
		return nil, errors.New("a persistent database path is required")
	}

	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	params := url.Values{}
	params.Set("_txlock", "immediate")

	params.Add("_pragma", fmt.Sprintf(
		"busy_timeout(%d)",
		databaseBusyTimeout,
	))

	params.Add("_pragma", "journal_mode(WAL)")
	params.Add("_pragma", "foreign_keys(1)")
	params.Add("_pragma", "synchronous(FULL)")

	uri := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(absolutePath),
		RawQuery: params.Encode(),
	}

	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}

	initialized := false

	defer func() {
		if !initialized {
			_ = db.Close()
		}
	}()

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		databaseStartupTimeout,
	)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("connect to SQLite: %w", err)
	}

	if err := verifyDatabaseSettings(ctx, db); err != nil {
		return nil, fmt.Errorf("verify SQLite configuration: %w", err)
	}

	if err := migrateDatabase(ctx, db); err != nil {
		return nil, fmt.Errorf("migrate database: %w", err)
	}

	initialized = true

	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) UserByFingerprint(
	ctx context.Context,
	fingerprint string,
) (*User, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, fingerprint, public_key, created_at, updated_at
		FROM users
		WHERE fingerprint = ?
	`, fingerprint)

	var u User
	err := row.Scan(
		&u.ID,
		&u.Username,
		&u.Fingerprint,
		&u.PublicKey,
		&u.CreatedAt,
		&u.UpdatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) CreateUser(
	ctx context.Context,
	fingerprint string,
	publicKey string,
	username string,
) (*User, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	// Only a username conflict is ignored. A duplicate fingerprint
	// remains a distinct unique-constraint error.
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO users (username, fingerprint, public_key)
		VALUES (?, ?, ?)
		ON CONFLICT(username) DO NOTHING
	`, username, fingerprint, publicKey)
	if err != nil {
		if isUniqueConstraint(err) {
			return nil, ErrIdentityRegistered
		}
		return nil, err
	}

	count, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrUsernameTaken
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	return &User{
		ID:          id,
		Username:    username,
		Fingerprint: fingerprint,
		PublicKey:   publicKey,
	}, nil
}

func (s *Store) UpdateUsername(
	ctx context.Context,
	userID int64,
	username string,
) error {
	if err := ValidateUsername(username); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	res, err := s.db.ExecContext(ctx, `
		UPDATE users
		SET username = ?, updated_at = datetime('now')
		WHERE id = ?
	`, username, userID)
	if err != nil {
		// The username is the only unique column this operation modifies.
		if isUniqueConstraint(err) {
			return ErrUsernameTaken
		}
		return err
	}

	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrUserNotFound
	}

	return nil
}

func (s *Store) ListGames(ctx context.Context) ([]GameRow, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT slug, name, description
		FROM games
		WHERE enabled = 1
		ORDER BY name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var games []GameRow
	for rows.Next() {
		var g GameRow
		if err := rows.Scan(&g.Slug, &g.Name, &g.Description); err != nil {
			return nil, err
		}
		games = append(games, g)
	}
	return games, rows.Err()
}

func verifyDatabaseSettings(
	ctx context.Context,
	db *sql.DB,
) error {
	var journalMode string

	if err := db.QueryRowContext(
		ctx,
		"PRAGMA journal_mode",
	).Scan(&journalMode); err != nil {
		return fmt.Errorf("read journal mode: %w", err)
	}

	if !strings.EqualFold(journalMode, "wal") {
		return fmt.Errorf(
			"expected WAL journal mode, got %q",
			journalMode,
		)
	}

	checks := []struct {
		pragma string
		want   int
	}{
		{"PRAGMA foreign_keys", 1},
		{"PRAGMA synchronous", 2},
		{"PRAGMA busy_timeout", databaseBusyTimeout},
	}

	for _, check := range checks {
		var value int

		if err := db.QueryRowContext(
			ctx,
			check.pragma,
		).Scan(&value); err != nil {
			return fmt.Errorf("read %s: %w", check.pragma, err)
		}

		if value != check.want {
			return fmt.Errorf(
				"%s: expected %d, got %d",
				check.pragma,
				check.want,
				value,
			)
		}
	}

	return nil
}
