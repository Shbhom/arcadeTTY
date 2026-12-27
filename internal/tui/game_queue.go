package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/shubhom/arcadeTTY/internal/admission"
)

type GameRequest struct {
	ticket   *admission.Ticket
	gameName string
	deadline time.Time
	command  tea.Cmd
	cancel   context.CancelFunc
}

func NewGameRequest(
	ticket *admission.Ticket,
	gameName string,
	deadline time.Time,
	command tea.Cmd,
	cancel context.CancelFunc,
) *GameRequest {
	return &GameRequest{
		ticket:   ticket,
		gameName: gameName,
		deadline: deadline,
		command:  command,
		cancel:   cancel,
	}
}

func (r *GameRequest) Cancel() {
	r.ticket.Cancel()
	r.cancel()
}

// Request identity prevents delayed messages from affecting
// a newer admission request.
type gameQueueReadyMsg struct {
	request *GameRequest
}

type gameQueueTickMsg struct {
	request *GameRequest
}

func waitForGameTicket(request *GameRequest) tea.Cmd {
	return func() tea.Msg {
		<-request.ticket.Ready()

		return gameQueueReadyMsg{
			request: request,
		}
	}
}

func tickGameQueue(request *GameRequest) tea.Cmd {
	return tea.Tick(
		250*time.Millisecond,
		func(time.Time) tea.Msg {
			return gameQueueTickMsg{
				request: request,
			}
		},
	)
}

func (m *menuModel) beginGameQueue(
	slug, gameName string,
) tea.Cmd {
	if m.pendingGame != nil || m.gameRunning {
		return nil
	}

	m.notice = ""

	if m.launch == nil {
		m.notice = "Game launcher unavailable."
		return nil
	}

	request, err := m.launch(
		*m.user,
		slug,
		gameName,
	)
	if err != nil {
		m.notice = gameQueueError(err)
		return nil
	}

	m.pendingGame = request

	// Avoid displaying the queue screen unnecessarily
	// when capacity is immediately available.
	select {
	case <-request.ticket.Ready():
		return m.acceptGameRequest(request)

	default:
		return tea.Batch(
			waitForGameTicket(request),
			tickGameQueue(request),
		)
	}
}

func (m *menuModel) acceptGameRequest(
	request *GameRequest,
) tea.Cmd {
	if m.pendingGame != request {
		return nil
	}

	m.pendingGame = nil

	if err := request.ticket.Err(); err != nil {
		request.Cancel()

		m.notice = gameQueueError(err)

		return nil
	}

	// Prevent another launch while tea.Exec is being
	// scheduled. The actual claim happens inside Run.
	m.gameRunning = true

	return request.command
}

func (m *menuModel) cancelGameQueue() {
	if m.pendingGame == nil {
		return
	}

	m.pendingGame.Cancel()
	m.pendingGame = nil
}

func (m *menuModel) handleGameQueueKey(key string) tea.Cmd {
	switch key {
	case "esc":
		m.cancelGameQueue()
		m.notice = "Game queue cancelled."

	case "ctrl+c":
		m.cancelGameQueue()

		return tea.Quit
	}

	return nil
}

func gameQueueError(err error) string {
	switch {
	case errors.Is(err, admission.ErrQueueFull):
		return "The game queue is full. Try again later."

	case errors.Is(err, admission.ErrAdmissionClosed):
		return "ArcadeTTY is shutting down."

	case errors.Is(err, context.DeadlineExceeded):
		return "Game queue timed out. Try again."

	case errors.Is(err, context.Canceled):
		return "Game queue cancelled."

	default:
		return "Could not launch game: " + err.Error()
	}
}

func (m *menuModel) gameQueueView() tea.View {
	request := m.pendingGame

	position, queued := request.ticket.Position()

	positionText := "Preparing game..."

	if queued {
		positionText = fmt.Sprintf("#%d", position)
	}

	remaining := time.Until(request.deadline)

	if remaining < 0 {
		remaining = 0
	}

	seconds := int64(remaining / time.Second)

	if remaining%time.Second != 0 {
		seconds++
	}

	countdown := fmt.Sprintf(
		"%02d:%02d",
		seconds/60,
		seconds%60,
	)

	content := lipgloss.JoinVertical(
		lipgloss.Center,

		renderBanner(),
		"",
		divider(),
		"",

		headingStyle.Render(
			strings.ToUpper(request.gameName),
		),

		"",
		mutedStyle.Render(
			"All game slots are currently occupied.",
		),

		"",
		subheadingStyle.Render("QUEUE POSITION"),
		warningStyle.Render(positionText),

		"",
		mutedStyle.Render(
			"Time remaining: "+countdown,
		),

		"",
		successStyle.Render(
			"Your game will launch automatically.",
		),

		"",
		divider(),
		keyHints(
			"esc", "cancel",
			"ctrl+c", "disconnect",
		),
	)

	return renderView(m.center(content))
}
