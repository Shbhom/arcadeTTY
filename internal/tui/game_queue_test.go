package tui

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/shubhom/arcadeTTY/internal/admission"
	dbstore "github.com/shubhom/arcadeTTY/internal/store"
)

type testGameLaunchMsg struct{}

func newGameQueueTestModel(
	t *testing.T,
	ctx context.Context,
	gate *admission.Gate,
) *menuModel {
	t.Helper()

	return &menuModel{
		user: &dbstore.User{},

		launch: func(
			user dbstore.User,
			slug, gameName string,
		) (*GameRequest, error) {
			waitCtx, cancel := context.WithTimeout(
				ctx,
				time.Minute,
			)

			ticket, err := gate.Request(waitCtx)
			if err != nil {
				cancel()

				return nil, err
			}

			deadline, _ := waitCtx.Deadline()

			request := NewGameRequest(
				ticket,
				gameName,
				deadline,
				func() tea.Msg {
					return testGameLaunchMsg{}
				},
				cancel,
			)

			t.Cleanup(request.Cancel)

			return request, nil
		},
	}
}

func newGameQueueTestGate(t *testing.T) *admission.Gate {
	t.Helper()

	gate, err := admission.NewQueuedGate(1, 2)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(gate.CloseAdmission)

	return gate
}

func occupyGameQueueSlot(
	t *testing.T,
	gate *admission.Gate,
) func() {
	t.Helper()

	release, err := gate.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(release)

	return release
}

func TestGameQueueImmediateLaunch(t *testing.T) {
	gate := newGameQueueTestGate(t)

	m := newGameQueueTestModel(
		t,
		context.Background(),
		gate,
	)

	cmd := m.beginGameQueue("dino", "Dino")

	if cmd == nil {
		t.Fatal("immediate game launch was not scheduled")
	}

	if m.pendingGame != nil || !m.gameRunning {
		t.Fatal("unexpected immediate launch state")
	}

	if _, ok := cmd().(testGameLaunchMsg); !ok {
		t.Fatal("unexpected launch command")
	}

	// A second launch must not be scheduled.
	if cmd := m.beginGameQueue(
		"sharpshooter",
		"Sharpshooter",
	); cmd != nil {
		t.Fatal("duplicate launch")
	}
}

func TestGameQueueAutomaticLaunch(t *testing.T) {
	gate := newGameQueueTestGate(t)
	release := occupyGameQueueSlot(t, gate)

	m := newGameQueueTestModel(
		t,
		context.Background(),
		gate,
	)

	m.beginGameQueue("dino", "Dino")

	request := m.pendingGame
	if request == nil {
		t.Fatal("game did not enter queue")
	}

	if position, queued := request.ticket.Position(); !queued || position != 1 {
		t.Fatalf("unexpected queue position: %d", position)
	}

	release()

	select {
	case <-request.ticket.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("reservation was not granted")
	}

	_, cmd := m.Update(gameQueueReadyMsg{
		request: request,
	})

	if cmd == nil || !m.gameRunning || m.pendingGame != nil {
		t.Fatal("queued game was not scheduled")
	}

	if _, ok := cmd().(testGameLaunchMsg); !ok {
		t.Fatal("unexpected launch command")
	}
}

func TestGameQueueCancellation(t *testing.T) {
	gate := newGameQueueTestGate(t)
	occupyGameQueueSlot(t, gate)

	m := newGameQueueTestModel(
		t,
		context.Background(),
		gate,
	)

	m.beginGameQueue("dino", "Dino")

	request := m.pendingGame
	if request == nil {
		t.Fatal("game did not enter queue")
	}

	m.handleGameQueueKey("esc")

	if m.pendingGame != nil || m.gameRunning {
		t.Fatal("queue cancellation did not restore menu")
	}

	if gate.Snapshot().Waiting != 0 {
		t.Fatal("cancelled request remains queued")
	}

	// A delayed message must never launch a cancelled game.
	_, cmd := m.Update(gameQueueReadyMsg{
		request: request,
	})

	if cmd != nil {
		t.Fatal("cancelled game was launched")
	}
}

func TestGameQueueStaleMessages(t *testing.T) {
	gate := newGameQueueTestGate(t)
	occupyGameQueueSlot(t, gate)

	m := newGameQueueTestModel(
		t,
		context.Background(),
		gate,
	)

	m.beginGameQueue("dino", "Dino")
	first := m.pendingGame

	m.cancelGameQueue()

	m.beginGameQueue("sharpshooter", "Sharpshooter")
	second := m.pendingGame

	if second == nil || second == first {
		t.Fatal("new request was not registered")
	}

	for _, msg := range []tea.Msg{
		gameQueueReadyMsg{request: first},
		gameQueueTickMsg{request: first},
	} {
		_, cmd := m.Update(msg)

		if cmd != nil {
			t.Fatal("stale message scheduled a command")
		}

		if m.pendingGame != second {
			t.Fatal("stale message modified current request")
		}
	}
}

func TestGameQueueSessionCancellation(t *testing.T) {
	gate := newGameQueueTestGate(t)
	occupyGameQueueSlot(t, gate)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m := newGameQueueTestModel(t, ctx, gate)

	m.beginGameQueue("dino", "Dino")

	request := m.pendingGame
	if request == nil {
		t.Fatal("game did not enter queue")
	}

	cancel()

	select {
	case <-request.ticket.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("session cancellation did not wake ticket")
	}

	_, cmd := m.Update(gameQueueReadyMsg{
		request: request,
	})

	if cmd != nil || m.pendingGame != nil || m.gameRunning {
		t.Fatal("cancelled session scheduled a game")
	}

	if gate.Snapshot().Waiting != 0 {
		t.Fatal("session cancellation leaked queued request")
	}
}

func TestGameQueueCancelAfterReservation(t *testing.T) {
	gate := newGameQueueTestGate(t)
	release := occupyGameQueueSlot(t, gate)

	m := newGameQueueTestModel(
		t,
		context.Background(),
		gate,
	)

	m.beginGameQueue("dino", "Dino")

	request := m.pendingGame
	if request == nil {
		t.Fatal("game did not enter queue")
	}

	release()

	// The reservation has been granted, but the ready
	// message has not yet been processed by the TUI.
	m.handleGameQueueKey("esc")

	_, cmd := m.Update(gameQueueReadyMsg{
		request: request,
	})

	if cmd != nil {
		t.Fatal("cancelled reservation launched a game")
	}

	snapshot := gate.Snapshot()

	if snapshot.Active != 0 || snapshot.Waiting != 0 {
		t.Fatalf("capacity leaked: %+v", snapshot)
	}
}
