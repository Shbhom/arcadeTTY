package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const leaderboardSize = 10

var (
	ErrInvalidScore            = errors.New("score must be a positive integer")
	ErrGameUnavailable         = errors.New("game does not exist or is disabled")
	ErrInvalidLeaderboardLimit = errors.New("leaderboard limit cannot be negative")
)

// ScoreSubmission describes the player's current personal best and its
// rank at the time of the committed transaction, not the submitted score's
// hypothetical rank if it is lower than the player's best.
type ScoreSubmission struct {
	NewPersonalBest bool
	PersonalBest    int
	Rank            int
	InTop10         bool
}

// SubmitScore records a positive score only if it improves the player's
// personal best. The legacy scores table is never pruned or appended to.
func (s *Store) SubmitScore(
	ctx context.Context,
	userID int64,
	gameSlug string,
	score int,
) (ScoreSubmission, error) {
	if score <= 0 {
		return ScoreSubmission{}, ErrInvalidScore
	}

	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ScoreSubmission{}, fmt.Errorf("begin score submission: %w", err)
	}
	defer tx.Rollback()

	var exists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)
	`, userID).Scan(&exists); err != nil {
		return ScoreSubmission{}, err
	}
	if !exists {
		return ScoreSubmission{}, fmt.Errorf("score foreign key: %w", ErrUserNotFound)
	}

	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM games WHERE slug = ? AND enabled = 1)
	`, gameSlug).Scan(&exists); err != nil {
		return ScoreSubmission{}, err
	}
	if !exists {
		return ScoreSubmission{}, ErrGameUnavailable
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO personal_bests (user_id, game_slug, score)
		VALUES (?, ?, ?)
		ON CONFLICT(user_id, game_slug) DO UPDATE SET
			score = excluded.score,
			achieved_at = excluded.achieved_at
		WHERE excluded.score > personal_bests.score
	`, userID, gameSlug, score)
	if err != nil {
		return ScoreSubmission{}, fmt.Errorf("update personal best: %w", err)
	}
	count, err := res.RowsAffected()
	if err != nil {
		return ScoreSubmission{}, err
	}

	result := ScoreSubmission{NewPersonalBest: count == 1}
	if err := tx.QueryRowContext(ctx, `
		SELECT score, position
		FROM (
			SELECT user_id, score,
				ROW_NUMBER() OVER (
					ORDER BY score DESC, achieved_at ASC, user_id ASC
				) AS position
			FROM personal_bests WHERE game_slug = ?
		)
		WHERE user_id = ?
	`, gameSlug, userID).Scan(&result.PersonalBest, &result.Rank); err != nil {
		return ScoreSubmission{}, fmt.Errorf("calculate personal best rank: %w", err)
	}
	result.InTop10 = result.Rank <= leaderboardSize

	if err := tx.Commit(); err != nil {
		return ScoreSubmission{}, fmt.Errorf("commit score submission: %w", err)
	}
	return result, nil
}

// AddScore is a compatibility wrapper. It now records only personal bests.
func (s *Store) AddScore(ctx context.Context, userID int64, gameSlug string, score int) error {
	_, err := s.SubmitScore(ctx, userID, gameSlug, score)
	return err
}

// AddScoreIfTop10 is a compatibility wrapper. All improved personal bests
// are saved, but the return values describe only new top-ten entries.
// New callers should use SubmitScore.
func (s *Store) AddScoreIfTop10(
	ctx context.Context,
	userID int64,
	gameSlug string,
	score int,
) (bool, int, error) {
	result, err := s.SubmitScore(ctx, userID, gameSlug, score)
	if err != nil {
		return false, 0, err
	}
	if !result.NewPersonalBest || !result.InTop10 {
		return false, 0, nil
	}
	return true, result.Rank, nil
}

func boundedLeaderboardLimit(limit int) (int, error) {
	if limit < 0 {
		return 0, ErrInvalidLeaderboardLimit
	}
	return min(limit, leaderboardSize), nil
}

// TopScores lists the highest personal bests across enabled games.
func (s *Store) TopScores(ctx context.Context, limit int) ([]ScoreRow, error) {
	limit, err := boundedLeaderboardLimit(limit)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT g.name, u.username, p.score, p.achieved_at
		FROM personal_bests p
		JOIN users u ON u.id = p.user_id
		JOIN games g ON g.slug = p.game_slug
		WHERE g.enabled = 1
		ORDER BY p.score DESC, p.achieved_at ASC, p.user_id ASC, p.game_slug ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []ScoreRow
	for rows.Next() {
		var r ScoreRow
		if err := rows.Scan(&r.Game, &r.Username, &r.Score, &r.At); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

type ScoreWithName struct {
	Username string
	Score    int
}

// TopScoresWithNames returns at most ten distinct players for a game.
func (s *Store) TopScoresWithNames(
	ctx context.Context,
	gameSlug string,
	limit int,
) ([]ScoreWithName, error) {
	limit, err := boundedLeaderboardLimit(limit)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT u.username, p.score
		FROM personal_bests p
		JOIN users u ON u.id = p.user_id
		JOIN games g ON g.slug = p.game_slug
		WHERE p.game_slug = ? AND g.enabled = 1
		ORDER BY p.score DESC, p.achieved_at ASC, p.user_id ASC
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

// UserBestForGame returns the persisted personal best, even if the player
// is not in the leaderboard or the game is currently disabled.
func (s *Store) UserBestForGame(
	ctx context.Context,
	userID int64,
	gameSlug string,
) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseOperationTimeout)
	defer cancel()

	var score int
	err := s.db.QueryRowContext(ctx, `
		SELECT score FROM personal_bests
		WHERE user_id = ? AND game_slug = ?
	`, userID, gameSlug).Scan(&score)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return score, err
}
