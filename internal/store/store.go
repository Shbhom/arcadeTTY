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

func (s *Store) AddScore(
	ctx context.Context,
	userID int64,
	gameSlug string,
	score int,
) error {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO scores (user_id, game_slug, score)
		VALUES (?, ?, ?)
	`, userID, gameSlug, score)
	return err
}

func (s *Store) TopScores(ctx context.Context, limit int) ([]ScoreRow, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT g.name, u.username, s.score, s.created_at
		FROM scores s
		JOIN users u ON u.id = s.user_id
		JOIN games g ON g.slug = s.game_slug
		ORDER BY s.score DESC, s.created_at ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var scores []ScoreRow
	for rows.Next() {
		var r ScoreRow
		if err := rows.Scan(&r.Game, &r.Username, &r.Score, &r.At); err != nil {
			return nil, err
		}
		scores = append(scores, r)
	}
	return scores, rows.Err()
}

// AddScoreIfTop10 inserts a score if it makes the top 10 for the given game.
// If the game already has 10 scores and this one doesn't beat the current
// #10, nothing is inserted and inserted is false.
//
// After a successful insert, the game's score list is pruned to 10 rows.
//
// Returns:
//   - inserted: true if the score was recorded
//   - rank:     the score's rank in the top 10 (1 = best), 0 if not inserted
//   - err:      any database error
func (s *Store) AddScoreIfTop10(
	ctx context.Context,
	userID int64,
	gameSlug string,
	score int,
) (inserted bool, rank int, err error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()

	// How many scores exist for this game right now?
	var count int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM scores WHERE game_slug = ?
	`, gameSlug).Scan(&count); err != nil {
		return false, 0, err
	}

	// If we already have a full top 10, check the current #10.
	if count >= 10 {
		var tenthScore int
		err := tx.QueryRowContext(ctx, `
			SELECT score FROM scores
			WHERE game_slug = ?
			ORDER BY score DESC, created_at ASC
			LIMIT 1 OFFSET 9
		`, gameSlug).Scan(&tenthScore)
		if err != nil {
			return false, 0, err
		}
		if score <= tenthScore {
			return false, 0, nil
		}
	}

	// Insert.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO scores (user_id, game_slug, score)
		VALUES (?, ?, ?)
	`, userID, gameSlug, score); err != nil {
		return false, 0, err
	}

	// Rank = number of scores strictly higher, + 1.
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) + 1 FROM scores
		WHERE game_slug = ? AND score > ?
	`, gameSlug, score).Scan(&rank); err != nil {
		return false, 0, err
	}

	// Prune: keep only top 10.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM scores
		WHERE game_slug = ? AND id NOT IN (
			SELECT id FROM scores
			WHERE game_slug = ?
			ORDER BY score DESC, created_at ASC
			LIMIT 10
		)
	`, gameSlug, gameSlug); err != nil {
		return false, 0, err
	}

	if err := tx.Commit(); err != nil {
		return false, 0, err
	}
	return true, rank, nil
}

// ScoreWithName is a score entry with the player's display name attached.
type ScoreWithName struct {
	Username string
	Score    int
}

// TopScoresWithNames returns the top N scores for a game with usernames,
// ordered by score descending then creation time ascending.
func (s *Store) TopScoresWithNames(
	ctx context.Context,
	gameSlug string,
	limit int,
) ([]ScoreWithName, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT u.username, s.score
		FROM scores s
		JOIN users u ON u.id = s.user_id
		WHERE s.game_slug = ?
		ORDER BY s.score DESC, s.created_at ASC
		LIMIT ?
	`, gameSlug, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []ScoreWithName
	for rows.Next() {
		var r ScoreWithName
		if err := rows.Scan(&r.Username, &r.Score); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// UserBestForGame returns the user's highest score for a specific game,
// or 0 if they have not played it.
func (s *Store) UserBestForGame(
	ctx context.Context,
	userID int64,
	gameSlug string,
) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	var best sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT MAX(score) FROM scores
		WHERE user_id = ? AND game_slug = ?
	`, userID, gameSlug).Scan(&best)
	if err != nil {
		return 0, err
	}
	if !best.Valid {
		return 0, nil
	}
	return int(best.Int64), nil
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
