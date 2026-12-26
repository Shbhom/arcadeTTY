package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"github.com/creack/pty"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/terminal"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

var gameBinaries = map[string]string{
	"sharpshooter": "sharpshooter",
	"dino":         "dino",
}

type gameFinishedMsg struct {
	err      error
	gameSlug string
	score    int
}

func gameBinaryPath(name string) string {
	dir := os.Getenv("ARCADE_GAMES_DIR")
	if dir == "" {
		dir = "bin"
	}
	return filepath.Join(dir, name)
}

// ----- arcade context: handed to the game at launch -----
//
// The game binary has no DB access, so we write a JSON snapshot with the
// current top 10 and the user's personal best. The game uses it to show a
// leaderboard on its start screen, a live rank/target in the HUD, and an
// achievement line on game-over. The arcade still verifies the score with
// AddScoreIfTop10 on exit — the game's verdict is provisional.

type gameContextScore struct {
	Username string `json:"username"`
	Score    int    `json:"score"`
}

type gameContextJSON struct {
	Game      string             `json:"game"`
	GameName  string             `json:"gameName"`
	User      string             `json:"user"`
	TopScores []gameContextScore `json:"topScores"`
	UserBest  int                `json:"userBest"`
}

func buildGameContext(
	ctx context.Context,
	store *Store,
	user *User,
	gameSlug, gameName string,
) (gameContextJSON, error) {
	top, err := store.TopScoresWithNames(ctx, gameSlug, 10)
	if err != nil {
		return gameContextJSON{}, fmt.Errorf(
			"fetch top scores: %w", err,
		)
	}

	best, err := store.UserBestForGame(ctx, user.ID, gameSlug)
	if err != nil {
		return gameContextJSON{}, fmt.Errorf(
			"fetch personal best: %w", err,
		)
	}

	scores := make([]gameContextScore, 0, len(top))

	for _, s := range top {
		scores = append(scores, gameContextScore{
			Username: s.Username,
			Score:    s.Score,
		})
	}

	return gameContextJSON{
		Game:      gameSlug,
		GameName:  gameName,
		User:      user.Username,
		TopScores: scores,
		UserBest:  best,
	}, nil
}

type managedGameCommand struct {
	sess ssh.Session

	binary   string
	gameSlug string
	gameName string

	store *Store
	user  User

	score int

	stdin  io.Reader
	stdout io.Writer
}

func (c *managedGameCommand) SetStdin(r io.Reader) {
	c.stdin = r
}

func (c *managedGameCommand) SetStdout(w io.Writer) {
	c.stdout = w
}

func (c *managedGameCommand) SetStderr(io.Writer) {}

func (c *managedGameCommand) Run() (runErr error) {
	release, err := appLifecycle.Acquire()
	if err != nil {
		return err
	}
	defer release()

	ctx, cancel := context.WithCancel(c.sess.Context())
	defer cancel()

	stopShutdownWatcher := context.AfterFunc(
		appLifecycle.Context(),
		cancel,
	)
	defer stopShutdownWatcher()

	if err := appLifecycle.Context().Err(); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	sessionPTY, ok := c.stdin.(*os.File)
	if !ok {
		return errors.New("native terminal input is required")
	}

	outputPTY, ok := c.stdout.(*os.File)
	if !ok || outputPTY != sessionPTY {
		return errors.New("shared native terminal is required")
	}

	if c.sess.EmulatedPty() {
		return errors.New("emulated PTY is not supported")
	}

	size, err := pty.GetsizeFull(sessionPTY)
	if err != nil {
		return fmt.Errorf("read terminal size: %w", err)
	}

	binary, err := filepath.Abs(c.binary)
	if err != nil {
		return fmt.Errorf("resolve game binary: %w", err)
	}

	// Create execution-owned workspace.
	w, err := workspace.New()
	if err != nil {
		return err
	}

	log.Printf("workspace created: path=%s", w.Path())

	defer func() {
		if err := w.Close(); err != nil {
			runErr = errors.Join(runErr, err)

			log.Printf(
				"workspace cleanup failed: path=%s error=%v",
				w.Path(),
				err,
			)

			return
		}

		log.Printf("workspace cleaned up: path=%s", w.Path())
	}()

	// Prepare game context.
	gameContext, err := buildGameContext(
		ctx,
		c.store,
		&c.user,
		c.gameSlug,
		c.gameName,
	)
	if err != nil {
		return fmt.Errorf("build game context: %w", err)
	}

	if err := w.WriteContext(gameContext); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	// Prepare game environment.
	env := os.Environ()

	if spty, _, ok := c.sess.Pty(); ok {
		env = append(env, "TERM="+spty.Term)
	}

	env = append(
		env,
		"ARCADE_SCORE_FILE="+w.ScorePath(),
		"ARCADE_CONTEXT_FILE="+w.ContextPath(),
	)

	id := rand.Text()

	p, err := gameProcessManager.Start(
		ctx,
		process.Config{
			ID:          id,
			Binary:      binary,
			Env:         env,
			Rows:        size.Rows,
			Cols:        size.Cols,
			GracePeriod: 3 * time.Second,
		},
	)
	if err != nil {
		return fmt.Errorf("start game: %w", err)
	}

	log.Printf(
		"game started: id=%s pid=%d binary=%s",
		id,
		p.Info().PID,
		binary,
	)

	defer func() {
		if err := p.Close(); err != nil {
			runErr = errors.Join(
				runErr,
				fmt.Errorf(
					"cleanup game process %s: %w",
					p.Info().ID,
					err,
				),
			)
		}
	}()

	bridge, err := terminal.NewBridge(sessionPTY, p)
	if err != nil {
		return fmt.Errorf("create terminal bridge: %w", err)
	}

	if err := bridge.Run(ctx); err != nil {
		return fmt.Errorf("terminal bridge: %w", err)
	}

	result := p.Wait()

	log.Printf(
		"game exited: id=%s code=%d duration=%s",
		id,
		result.ExitCode,
		result.Duration,
	)

	if result.Err != nil {
		return result.Err
	}

	// Process has exited and finished writing its score.
	score, err := w.ReadScore()
	if err != nil {
		return fmt.Errorf("read final game score: %w", err)
	}

	c.score = score

	log.Printf(
		"game score received: id=%s score=%d",
		id,
		score,
	)

	return nil
}

func (m *menuModel) launchGame(
	slug, gameName string,
) tea.Cmd {
	if appLifecycle.IsShuttingDown() {
		return func() tea.Msg {
			return gameFinishedMsg{
				err:      lifecycle.ErrShuttingDown,
				gameSlug: slug,
			}
		}
	}

	name, ok := gameBinaries[slug]
	if !ok {
		return func() tea.Msg {
			return gameFinishedMsg{
				err: errors.New(
					"no game binary registered for slug: " + slug,
				),
				gameSlug: slug,
			}
		}
	}

	binary := gameBinaryPath(name)

	if _, err := os.Stat(binary); err != nil {
		return func() tea.Msg {
			return gameFinishedMsg{
				err: errors.New(
					"game binary not found: " + binary,
				),
				gameSlug: slug,
			}
		}
	}

	cmd := &managedGameCommand{
		sess:     m.session,
		binary:   binary,
		gameSlug: slug,
		gameName: gameName,
		store:    m.store,
		user:     *m.user,
	}

	return tea.Exec(cmd, func(err error) tea.Msg {
		return gameFinishedMsg{
			err:      err,
			gameSlug: slug,
			score:    cmd.score,
		}
	})
}
