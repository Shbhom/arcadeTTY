package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"github.com/creack/pty"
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

func writeGameContext(
	ctx context.Context,
	store *Store,
	user *User,
	gameSlug, gameName string,
) (string, error) {
	top, err := store.TopScoresWithNames(ctx, gameSlug, 10)
	if err != nil {
		return "", err
	}
	best, err := store.UserBestForGame(ctx, user.ID, gameSlug)
	if err != nil {
		return "", err
	}

	scores := make([]gameContextScore, 0, len(top))
	for _, s := range top {
		scores = append(scores, gameContextScore{
			Username: s.Username,
			Score:    s.Score,
		})
	}

	payload := gameContextJSON{
		Game:      gameSlug,
		GameName:  gameName,
		User:      user.Username,
		TopScores: scores,
		UserBest:  best,
	}

	f, err := os.CreateTemp("", "arcade-ctx-*.json")
	if err != nil {
		return "", err
	}
	path := f.Name()

	if err := json.NewEncoder(f).Encode(payload); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// ----- PTY exec -----
//
// We open a PTY and explicitly assign the slave to cmd.Stdin/Stdout/Stderr
// rather than using pty.Start. pty.Start silently leaves those fields as
// pipes if tea.Exec has already set them, which is what caused the
// "input and output are not both terminals" error from glonk.

type ptyExecCommand struct {
	sess        ssh.Session
	binary      string
	scoreFile   string
	contextFile string
}

func (c *ptyExecCommand) SetStdin(io.Reader)  {}
func (c *ptyExecCommand) SetStdout(io.Writer) {}
func (c *ptyExecCommand) SetStderr(io.Writer) {}

func (c *ptyExecCommand) Run() error {
	cmd := exec.Command(c.binary)

	env := os.Environ()
	env = append(env, c.sess.Environ()...)
	if spty, _, ok := c.sess.Pty(); ok {
		env = append(env, "TERM="+spty.Term)
	}
	if c.scoreFile != "" {
		env = append(env, "ARCADE_SCORE_FILE="+c.scoreFile)
	}
	if c.contextFile != "" {
		env = append(env, "ARCADE_CONTEXT_FILE="+c.contextFile)
	}
	cmd.Env = env

	ptmx, tty, err := pty.Open()
	if err != nil {
		return err
	}
	defer ptmx.Close()
	defer tty.Close()

	cmd.Stdin = tty
	cmd.Stdout = tty
	cmd.Stderr = tty

	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}

	if spty, _, ok := c.sess.Pty(); ok {
		_ = pty.Setsize(ptmx, &pty.Winsize{
			Rows: uint16(spty.Window.Height),
			Cols: uint16(spty.Window.Width),
		})
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	go func() {
		_, _ = io.Copy(ptmx, c.sess)
	}()

	_, copyErr := io.Copy(c.sess, ptmx)
	if copyErr != nil {
		ptmx.Close()
	}

	return cmd.Wait()
}

// launchGame is a method on menuModel because it needs the store, user,
// and session. It builds the context file, sets up the PTY exec, and
// cleans up both temp files after the game exits.
func (m *menuModel) launchGame(slug, gameName string) tea.Cmd {
	name, ok := gameBinaries[slug]
	if !ok {
		return func() tea.Msg {
			return gameFinishedMsg{
				err:      errors.New("no game binary registered for slug: " + slug),
				gameSlug: slug,
			}
		}
	}

	binary := gameBinaryPath(name)
	if _, err := os.Stat(binary); err != nil {
		return func() tea.Msg {
			return gameFinishedMsg{
				err:      errors.New("game binary not found: " + binary),
				gameSlug: slug,
			}
		}
	}

	contextFile, ctxErr := writeGameContext(
		context.Background(),
		m.store,
		m.user,
		slug,
		gameName,
	)
	if ctxErr != nil {
		log.Printf("could not write game context: %v", ctxErr)
		contextFile = ""
	}

	scoreFile := ""
	if f, err := os.CreateTemp("", "arcade-score-*"); err == nil {
		scoreFile = f.Name()
		f.Close()
		os.Remove(scoreFile)
	}

	cmd := &ptyExecCommand{
		sess:        m.session,
		binary:      binary,
		scoreFile:   scoreFile,
		contextFile: contextFile,
	}
	return tea.Exec(cmd, func(err error) tea.Msg {
		score := 0
		if scoreFile != "" {
			if data, rerr := os.ReadFile(scoreFile); rerr == nil {
				if v, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil {
					score = v
				}
				os.Remove(scoreFile)
			}
		}
		if contextFile != "" {
			os.Remove(contextFile)
		}
		return gameFinishedMsg{
			err:      err,
			gameSlug: slug,
			score:    score,
		}
	})
}
