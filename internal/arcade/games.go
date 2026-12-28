package arcade

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/shubhom/arcadeTTY/internal/admission"
	dbstore "github.com/shubhom/arcadeTTY/internal/store"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"github.com/creack/pty"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/terminal"
	"github.com/shubhom/arcadeTTY/internal/tui"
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

// ----- arcade context: handed to the game at launch -----
//
// The game binary has no DB access, so we write a JSON snapshot with the
// current top 10 and the user's personal best. The game uses it to show a
// leaderboard on its start screen, a live rank/target in the HUD, and an
// achievement line on game-over. The server computes the final personal
// best and rank on submission; the launch snapshot is provisional.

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
	store *dbstore.Store,
	user *dbstore.User,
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

	gameSlug string
	gameName string

	store *dbstore.Store
	user  dbstore.User

	score int

	stdin            io.Reader
	stdout           io.Writer
	sessionCtx       context.Context
	executionTimeout time.Duration
	gameTicket       *admission.Ticket
	cancelWait       context.CancelFunc
}

func (c *managedGameCommand) SetStdin(r io.Reader) {
	c.stdin = r
}

func (c *managedGameCommand) SetStdout(w io.Writer) {
	c.stdout = w
}

func (c *managedGameCommand) SetStderr(io.Writer) {}

func finalizeGame(
	run func() error,
	closeProcess func() error,
	readScore func() (int, error),
) (score int, runErr error) {
	cleanupAttempted := false

	defer func() {
		if cleanupAttempted {
			return
		}

		runErr = errors.Join(runErr, closeProcess())
	}()

	if err := run(); err != nil {
		return 0, err
	}

	cleanupAttempted = true

	if err := closeProcess(); err != nil {
		return 0, err
	}

	score, err := readScore()
	if err != nil {
		return 0, fmt.Errorf(
			"read final game score: %w",
			err,
		)
	}

	return score, nil
}

func (c *managedGameCommand) Run() (runErr error) {
	if c.gameTicket == nil || c.cancelWait == nil ||
		c.sessionCtx == nil || c.executionTimeout <= 0 {
		return errors.New("game admission is not initialized")
	}

	defer c.cancelWait()
	defer c.gameTicket.Cancel()
	release, err := appLifecycle.Acquire()
	if err != nil {
		return err
	}
	releaseTransferred := false

	defer func() {
		if !releaseTransferred {
			release()
		}
	}()

	ctx, cancel := context.WithCancel(c.sessionCtx)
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

	binary, err := resolveGameBinary(c.gameSlug)
	if err != nil {
		return fmt.Errorf("validate game executable: %w", err)
	}

	releaseGame, err := c.gameTicket.Claim()
	if err != nil {
		return err
	}

	// Execution now owns the game slot.
	// The queue deadline must no longer affect execution.
	c.cancelWait()

	// Combine capacity ownership with the existing game
	// lifecycle ownership. Both must remain reserved until
	// the existing deferred cleanup mechanism releases them.
	releaseLifecycle := release

	release = func() {
		releaseGame()
		releaseLifecycle()
	}

	// The execution deadline starts only after claiming a game slot.
	// It covers preparation, process execution and score extraction.
	// Cleanup still uses the process manager's independent deadlines.
	ctx, cancelExecution := newGameExecutionContext(ctx, c.executionTimeout)
	defer cancelExecution()
	defer func() {
		runErr = gameExecutionError(ctx, runErr)
		if runErr != nil {
			c.score = 0
		}
	}()

	// Create execution-owned workspace.
	w, err := workspace.New()
	if err != nil {
		return err
	}

	log.Printf("workspace created: path=%s", w.Path())

	var managedProcess *process.Process

	defer func() {
		var cleanupSucceeded <-chan struct{}

		if managedProcess != nil {
			cleanupSucceeded = managedProcess.CleanupSucceeded()
		}

		transferred, err := finishGameWorkspace(
			w,
			cleanupSucceeded,
			release,
		)

		releaseTransferred = transferred

		if err != nil {
			runErr = errors.Join(runErr, err)
		}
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

	// Prepare restricted game environment.
	term := "xterm-256color"

	if spty, _, ok := c.sess.Pty(); ok {
		term = spty.Term
	}

	id := rand.Text()

	cfg, err := prepareGameProcessConfig(
		gameSandboxLauncher,
		id,
		binary,
		term,
		w,
		size.Rows,
		size.Cols,
	)
	if err != nil {
		return err
	}

	p, err := gameProcessManager.StartTracked(
		ctx,
		cfg,
	)

	managedProcess = p
	if err != nil {
		return fmt.Errorf("start game: %w", err)
	}

	log.Printf(
		"game started: id=%s pid=%d binary=%s launcher=%s",
		id,
		p.Info().PID,
		binary,
		cfg.Binary,
	)
	score, err := finalizeGame(
		func() error {
			bridge, err := terminal.NewBridge(sessionPTY, p)
			if err != nil {
				return fmt.Errorf(
					"create terminal bridge: %w",
					err,
				)
			}

			if err := bridge.Run(ctx); err != nil {
				return fmt.Errorf(
					"terminal bridge: %w",
					err,
				)
			}

			result, err := p.WaitContext(ctx)
			if err != nil {
				return err
			}

			log.Printf(
				"game exited: id=%s code=%d duration=%s",
				id,
				result.ExitCode,
				result.Duration,
			)

			return validateGameResult(ctx, result)
		},
		func() error {
			if err := p.Close(); err != nil {
				return fmt.Errorf(
					"cleanup game process %s: %w",
					p.Info().ID,
					err,
				)
			}

			return nil
		},
		func() (int, error) {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return w.ReadScore()
		},
	)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	c.score = score

	log.Printf(
		"game score received: id=%s score=%d",
		id,
		score,
	)

	return nil
}

func launchGame(
	ctx context.Context,
	sess ssh.Session,
	store *dbstore.Store,
	user dbstore.User,
	slug, gameName string,
	gameGate *admission.Gate,
	waitTimeout time.Duration,
	executionTimeout time.Duration,
) (*tui.GameRequest, error) {
	if appLifecycle.IsShuttingDown() {
		return nil, lifecycle.ErrShuttingDown
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if gameGate == nil {
		return nil, errors.New(
			"game admission is not initialized",
		)
	}

	if executionTimeout <= 0 {
		return nil, errors.New("game execution timeout must be positive")
	}

	if _, err := resolveGameBinary(slug); err != nil {
		return nil, err
	}

	waitCtx, cancelWait := context.WithTimeout(
		ctx,
		waitTimeout,
	)

	ticket, err := gameGate.Request(waitCtx)
	if err != nil {
		cancelWait()

		return nil, err
	}

	deadline, _ := waitCtx.Deadline()

	cmd := &managedGameCommand{
		sess:             sess,
		sessionCtx:       ctx,
		executionTimeout: executionTimeout,
		gameSlug:         slug,
		gameName:         gameName,
		store:            store,
		user:             user,
		gameTicket:       ticket,
		cancelWait:       cancelWait,
	}

	command := tea.Exec(cmd, func(err error) tea.Msg {
		// Also handles terminal handoff failures that
		// prevent managedGameCommand.Run from executing.
		ticket.Cancel()
		cancelWait()

		return tui.GameFinishedMsg{
			Err:      err,
			GameSlug: slug,
			Score:    cmd.score,
		}
	})

	return tui.NewGameRequest(
		ticket,
		gameName,
		deadline,
		command,
		cancelWait,
	), nil
}

func closeGameWorkspace(w *workspace.Workspace) error {
	if err := w.Close(); err != nil {
		log.Printf(
			"workspace cleanup failed: path=%s error=%v",
			w.Path(),
			err,
		)

		return err
	}

	log.Printf(
		"workspace cleaned up: path=%s",
		w.Path(),
	)

	return nil
}

// finishGameWorkspace removes a workspace only when
// process cleanup has succeeded.
//
// A true return value transfers lifecycle release
// responsibility to the deferred cleanup worker.
func finishGameWorkspace(
	w *workspace.Workspace,
	cleanupSucceeded <-chan struct{},
	release func(),
) (bool, error) {
	if cleanupSucceeded == nil {
		return false, closeGameWorkspace(w)
	}

	select {
	case <-cleanupSucceeded:
		return false, closeGameWorkspace(w)

	default:
		log.Printf(
			"workspace retained pending process cleanup: path=%s",
			w.Path(),
		)

		go func() {
			defer release()

			<-cleanupSucceeded

			_ = closeGameWorkspace(w)
		}()

		return true, nil
	}
}
