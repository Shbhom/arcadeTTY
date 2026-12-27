package arcade

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"charm.land/ssh"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
)

const (
	shutdownTimeout        = 15 * time.Second
	gameShutdownTimeout    = 8 * time.Second
	sessionShutdownTimeout = 5 * time.Second
)

type shutdownTransport interface {
	Shutdown(context.Context) error
	Close() error
}

type shutdownProcessManager interface {
	Shutdown(context.Context) error
}

type shutdownConfig struct {
	TotalTimeout   time.Duration
	GameTimeout    time.Duration
	SessionTimeout time.Duration

	ProcessManager shutdownProcessManager
}

func shutdownServer(server *ssh.Server) error {
	return coordinatedShutdown(
		server,
		appLifecycle,
		sessionLifecycle,
		shutdownConfig{
			TotalTimeout:   shutdownTimeout,
			GameTimeout:    gameShutdownTimeout,
			SessionTimeout: sessionShutdownTimeout,
			ProcessManager: gameProcessManager,
		},
	)
}

func coordinatedShutdown(
	server shutdownTransport,
	games *lifecycle.Lifecycle,
	sessions *lifecycle.Lifecycle,
	cfg shutdownConfig,
) error {
	log.Println("[shutdown] initiated")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		cfg.TotalTimeout,
	)
	defer cancel()

	// Phase 1: Close admission.
	sessions.CloseAdmission()
	games.CloseAdmission()

	log.Println("[shutdown] session admission closed")
	log.Println("[shutdown] game admission closed")

	sshDone := make(chan error, 1)

	go func() {
		sshDone <- server.Shutdown(ctx)
	}()

	// Phase 2: Cancel and clean up active games.
	games.BeginShutdown()

	log.Println("[shutdown] waiting for active games")

	gameCtx, cancelGames := context.WithTimeout(
		ctx,
		cfg.GameTimeout,
	)

	// Shut down managed processes concurrently with
	// waiting for game lifecycle completion.
	var processDone <-chan error

	if cfg.ProcessManager != nil {
		results := make(chan error, 1)
		processDone = results

		go func() {
			results <- cfg.ProcessManager.Shutdown(gameCtx)
		}()
	}

	gameErr := games.Wait(gameCtx)

	var processErr error

	if processDone != nil {
		select {
		case processErr = <-processDone:

		case <-gameCtx.Done():
			select {
			case processErr = <-processDone:
			default:
				processErr = gameCtx.Err()
			}
		}
	}

	cancelGames()

	if processErr != nil {
		log.Printf(
			"[shutdown] process cleanup failed: %v",
			processErr,
		)
	}

	if gameErr != nil {
		log.Printf(
			"[shutdown] game lifecycle cleanup failed: %v",
			gameErr,
		)
	}

	if gameErr == nil && processErr == nil {
		log.Println(
			"[shutdown] all game resources cleaned up",
		)
	}
	// Phase 3: Stop Bubble Tea programs and session handlers.
	sessions.BeginShutdown()

	log.Println("[shutdown] waiting for active sessions")

	sessionCtx, cancelSessions := context.WithTimeout(
		ctx,
		cfg.SessionTimeout,
	)

	sessionErr := sessions.Wait(sessionCtx)
	cancelSessions()

	if sessionErr != nil {
		log.Printf(
			"[shutdown] session cleanup failed: %v",
			sessionErr,
		)
	} else {
		log.Println("[shutdown] all session handlers cleaned up")
	}

	// Phase 4: Finalize SSH shutdown.
	log.Println("[shutdown] waiting for SSH connections")

	var sshErr error
	var closeErr error

	select {
	case sshErr = <-sshDone:
		if sshErr != nil &&
			!errors.Is(sshErr, net.ErrClosed) {
			log.Println("[shutdown] forcing SSH connections closed")
			closeErr = server.Close()
		}

	case <-ctx.Done():
		sshErr = ctx.Err()

		log.Println("[shutdown] deadline exceeded; forcing SSH connections closed")

		closeErr = server.Close()
	}

	if errors.Is(sshErr, net.ErrClosed) {
		sshErr = nil
	}
	err := errors.Join(
		gameErr,
		processErr,
		sessionErr,
		sshErr,
		closeErr,
	)

	if err != nil {
		return fmt.Errorf("server shutdown: %w", err)
	}

	log.Println("[shutdown] completed successfully")

	return nil
}
