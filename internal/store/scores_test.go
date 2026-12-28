package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestScorePersonalBest(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "score-player-key", "key", "score-player")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		score, best int
		improved    bool
	}{
		{100, 100, true},
		{50, 100, false},
		{100, 100, false},
		{200, 200, true},
	} {
		got, err := s.SubmitScore(ctx, u.ID, "demo", tc.score)
		if err != nil {
			t.Fatal(err)
		}
		if got.PersonalBest != tc.best || got.NewPersonalBest != tc.improved ||
			got.Rank != 1 || !got.InTop10 {
			t.Fatalf("score %d: unexpected result %+v", tc.score, got)
		}
	}
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM personal_bests", 1)
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM scores", 0)
}

func TestScoreLeaderboardDistinctPlayers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	var last *User
	for i := 0; i < 12; i++ {
		u, err := s.CreateUser(ctx, fmt.Sprintf("key-%d", i), "key", fmt.Sprintf("player-%02d", i))
		if err != nil {
			t.Fatal(err)
		}
		last = u
		result, err := s.SubmitScore(ctx, u.ID, "demo", 1000-i*10)
		if err != nil {
			t.Fatal(err)
		}
		if result.Rank != i+1 || result.InTop10 != (i < 10) || !result.NewPersonalBest {
			t.Fatalf("unexpected submission: %+v", result)
		}
	}
	best, err := s.UserBestForGame(ctx, last.ID, "demo")
	if err != nil || best != 890 {
		t.Fatalf("outside-top-ten best: %d, %v", best, err)
	}
	for _, score := range []int{2000, 3000, 4000} {
		if _, err := s.SubmitScore(ctx, last.ID, "demo", score); err != nil {
			t.Fatal(err)
		}
	}
	top, err := s.TopScoresWithNames(ctx, "demo", 20)
	if err != nil || len(top) != 10 {
		t.Fatalf("top scores: %v, %v", top, err)
	}
	if top[0].Username != last.Username || top[0].Score != 4000 {
		t.Fatalf("unexpected first player: %+v", top[0])
	}
	seen := make(map[string]bool)
	for _, row := range top {
		if seen[row.Username] {
			t.Fatalf("duplicate player: %s", row.Username)
		}
		seen[row.Username] = true
	}
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM personal_bests", 12)
}

func TestScoreValidation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "score-key", "key", "valid-player")
	if err != nil {
		t.Fatal(err)
	}
	migrationExec(t, s.db, "INSERT INTO games (slug, name, enabled) VALUES ('disabled', 'Disabled', 0)")
	for _, tc := range []struct {
		id    int64
		game  string
		score int
		want  error
	}{
		{u.ID, "demo", -1, ErrInvalidScore},
		{u.ID, "demo", 0, ErrInvalidScore},
		{999999, "demo", 10, ErrUserNotFound},
		{u.ID, "missing", 10, ErrGameUnavailable},
		{u.ID, "disabled", 10, ErrGameUnavailable},
	} {
		if _, err := s.SubmitScore(ctx, tc.id, tc.game, tc.score); !errors.Is(err, tc.want) {
			t.Fatalf("submission %+v: got %v", tc, err)
		}
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.SubmitScore(cancelCtx, u.ID, "demo", 123); err == nil {
		t.Fatal("canceled score submission succeeded")
	}
	if _, err := s.TopScoresWithNames(ctx, "demo", -1); !errors.Is(err, ErrInvalidLeaderboardLimit) {
		t.Fatalf("negative limit: %v", err)
	}
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM personal_bests", 0)
}

func TestScoreConcurrentSubmissions(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "score-concurrent", "key", "concurrent")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 1; i <= 20; i++ {
		wg.Add(1)
		go func(score int) {
			defer wg.Done()
			if _, err := s.SubmitScore(ctx, u.ID, "demo", score); err != nil {
				t.Errorf("submit %d: %v", score, err)
			}
		}(i)
	}
	wg.Wait()
	best, err := s.UserBestForGame(ctx, u.ID, "demo")
	if err != nil || best != 20 {
		t.Fatalf("concurrent best = %d, %v", best, err)
	}
	assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM personal_bests", 1)
}

func TestScoreMigrationVersionThree(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v3.db")
	db := openRawMigrationDB(t, path)
	migrationExec(t, db, schema)
	migrationExec(t, db, integrityGuards)
	migrationExec(t, db, usernameGuards)
	migrationExec(t, db, "PRAGMA user_version = 3")
	migrationExec(t, db, `INSERT INTO users (id, username, fingerprint, public_key)
		VALUES (1, 'player-one', 'key-one', 'key'), (2, 'player-two', 'key-two', 'key')`)
	migrationExec(t, db, `INSERT INTO scores (user_id, game_slug, score, created_at)
		VALUES (1, 'demo', 25, '2026-01-01 12:00:00'),
		(1, 'demo', 100, '2026-01-02 12:00:00'),
		(1, 'demo', 100, '2026-01-03 12:00:00'),
		(2, 'demo', 100, '2026-01-02 12:00:00')`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		assertMigrationInt(t, s.db, "PRAGMA user_version", currentSchemaVersion)
		assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM scores", 4)
		assertMigrationInt(t, s.db, "SELECT seq FROM sqlite_sequence WHERE name = 'scores'", 4)
		assertMigrationInt(t, s.db, "SELECT COUNT(*) FROM personal_bests", 2)
		assertMigrationInt(t, s.db, `SELECT COUNT(*) FROM personal_bests WHERE user_id=1
			AND score=100 AND achieved_at='2026-01-02 12:00:00'`, 1)
		rows, err := s.TopScoresWithNames(ctx, "demo", 10)
		if err != nil || len(rows) != 2 || rows[0].Username != "player-one" {
			t.Fatalf("migration tie ordering: %v, %v", rows, err)
		}
		result, err := s.SubmitScore(ctx, 2, "demo", 100)
		if err != nil || result.NewPersonalBest || result.Rank != 2 {
			t.Fatalf("equal score changed rank: %+v, %v", result, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScoreGameIsolation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "game-isolation", "key", "game-player")
	if err != nil {
		t.Fatal(err)
	}
	migrationExec(t, s.db, "INSERT INTO games (slug, name) VALUES ('second', 'Second')")
	for game, score := range map[string]int{"demo": 100, "second": 250} {
		if _, err := s.SubmitScore(ctx, u.ID, game, score); err != nil {
			t.Fatal(err)
		}
	}
	for game, want := range map[string]int{"demo": 100, "second": 250} {
		got, err := s.UserBestForGame(ctx, u.ID, game)
		if err != nil || got != want {
			t.Fatalf("game %s: best %d, err %v", game, got, err)
		}
	}
	migrationExec(t, s.db, "UPDATE games SET enabled=0 WHERE slug='second'")
	if _, err := s.SubmitScore(ctx, u.ID, "second", 500); !errors.Is(err, ErrGameUnavailable) {
		t.Fatalf("disabled game accepted: %v", err)
	}
	best, err := s.UserBestForGame(ctx, u.ID, "second")
	if err != nil || best != 250 {
		t.Fatalf("disabled game lost personal best: %d, %v", best, err)
	}
}
