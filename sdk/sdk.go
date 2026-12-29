// Package sdk provides the public API for ArcadeTTY games.
package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shubhom/arcadeTTY/internal/gamestart"
	"github.com/shubhom/arcadeTTY/internal/gametemplate"
)

type Control = gametemplate.Control
type Statistic = gametemplate.Statistic
type GameInfo = gametemplate.GameInfo
type StartScreen = gametemplate.StartScreen
type HUD = gametemplate.HUD
type ScoreSummary = gametemplate.ScoreSummary
type ResultScreen = gametemplate.ResultScreen
type LeaderboardEntry = gametemplate.LeaderboardEntry
type StartContext = gametemplate.StartContext

type Context struct {
	Game         string             `json:"game"`
	GameName     string             `json:"gameName"`
	Player       string             `json:"user"`
	Leaderboard  []LeaderboardEntry `json:"topScores"`
	PersonalBest *int               `json:"-"`
	UserBest     int                `json:"userBest"`
}

func LoadContext() (*Context, error) {
	path := os.Getenv("ARCADE_CONTEXT_FILE")
	if path == "" {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat arcade context: %w", err)
	}
	if info.Size() > 64<<10 {
		return nil, errors.New("arcade context exceeds maximum size")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read arcade context: %w", err)
	}
	var raw struct {
		Game            string             `json:"game"`
		GameName        string             `json:"gameName"`
		Player          string             `json:"user"`
		Leaderboard     []LeaderboardEntry `json:"topScores"`
		UserBest        int                `json:"userBest"`
		UserBestPresent *bool              `json:"userBestPresent"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode arcade context: %w", err)
	}
	if len(raw.Leaderboard) > 10 {
		raw.Leaderboard = raw.Leaderboard[:10]
	}
	ctx := &Context{Game: raw.Game, GameName: raw.GameName, Player: raw.Player, Leaderboard: raw.Leaderboard, UserBest: raw.UserBest}
	if raw.UserBestPresent == nil || *raw.UserBestPresent || raw.UserBest > 0 {
		ctx.PersonalBest = &ctx.UserBest
	}
	return ctx, nil
}

func (c *Context) StartContext() *StartContext {
	if c == nil {
		return nil
	}
	return &StartContext{Player: c.Player, Leaderboard: c.Leaderboard, PersonalBest: c.PersonalBest}
}

func SubmitScore(score int) error {
	if score < 0 {
		return errors.New("score must not be negative")
	}
	if score == 0 {
		return nil
	}
	path := os.Getenv("ARCADE_SCORE_FILE")
	if path == "" {
		return nil
	}
	if err := os.WriteFile(filepath.Clean(path), []byte(fmt.Sprintf("%d", score)), 0o600); err != nil {
		return fmt.Errorf("write arcade score: %w", err)
	}
	return nil
}

type Countdown = gamestart.Countdown
type Status = gamestart.Status

const (
	Waiting         = gamestart.Waiting
	Warning         = gamestart.Warning
	Started         = gamestart.Started
	Expired         = gamestart.Expired
	ExpiredExitCode = gamestart.ExpiredExitCode
)
