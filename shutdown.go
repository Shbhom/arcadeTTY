package main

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

type shutdownConfig struct {
	TotalTimeout   time.Duration
	GameTimeout    time.Duration
	SessionTimeout time.Duration
}

// func shutdownServer(server *ssh.Server) error {
// 	log.Println("[shutdown] initiated")
//
// 	ctx, cancel := context.WithTimeout(
// 		context.Background(),
// 		shutdownTimeout,
// 	)
// 	defer cancel()
//
// 	// Phase 1: Close admission.
// 	sessionLifecycle.CloseAdmission()
// 	appLifecycle.CloseAdmission()
//
// 	log.Println("[shutdown] session admission closed")
// 	log.Println("[shutdown] game admission closed")
//
// 	sshDone := make(chan error, 1)
//
// 	go func() {
// 		sshDone <- server.Shutdown(ctx)
// 	}()
//
// 	// Phase 2: Cancel and clean up active games.
// 	appLifecycle.BeginShutdown()
//
// 	log.Println("[shutdown] waiting for active games")
//
// 	gameCtx, cancelGames := context.WithTimeout(
// 		ctx,
// 		gameShutdownTimeout,
// 	)
//
// 	gameErr := appLifecycle.Wait(gameCtx)
// 	cancelGames()
//
// 	if gameErr != nil {
// 		log.Printf(
// 			"[shutdown] game cleanup failed: %v",
// 			gameErr,
// 		)
// 	} else {
// 		log.Println("[shutdown] all game executions cleaned up")
// 	}
//
// 	// Phase 3: Stop Bubble Tea programs and session handlers.
// 	sessionLifecycle.BeginShutdown()
//
// 	log.Println("[shutdown] waiting for active sessions")
//
// 	sessionCtx, cancelSessions := context.WithTimeout(
// 		ctx,
// 		sessionShutdownTimeout,
// 	)
//
// 	sessionErr := sessionLifecycle.Wait(sessionCtx)
// 	cancelSessions()
//
// 	if sessionErr != nil {
// 		log.Printf(
// 			"[shutdown] session cleanup failed: %v",
// 			sessionErr,
// 		)
// 	} else {
// 		log.Println("[shutdown] all session handlers cleaned up")
// 	}
//
// 	// Phase 4: Finalize SSH shutdown.
// 	log.Println("[shutdown] waiting for SSH connections")
//
// 	var sshErr error
// 	var closeErr error
//
// 	select {
// 	case sshErr = <-sshDone:
// 		if sshErr != nil &&
// 			!errors.Is(sshErr, net.ErrClosed) {
// 			log.Println("[shutdown] forcing SSH connections closed")
// 			closeErr = server.Close()
// 		}
//
// 	case <-ctx.Done():
// 		sshErr = ctx.Err()
//
// 		log.Println("[shutdown] deadline exceeded; forcing SSH connections closed")
//
// 		closeErr = server.Close()
// 	}
//
// 	if errors.Is(sshErr, net.ErrClosed) {
// 		sshErr = nil
// 	}
// 	err := errors.Join(
// 		gameErr,
// 		sessionErr,
// 		sshErr,
// 		closeErr,
// 	)
//
// 	if err != nil {
// 		return fmt.Errorf("server shutdown: %w", err)
// 	}
//
// 	log.Println("[shutdown] completed successfully")
//
// 	return nil
// }

func shutdownServer(server *ssh.Server) error {
	return coordinatedShutdown(
		server,
		appLifecycle,
		sessionLifecycle,
		shutdownConfig{
			TotalTimeout:   shutdownTimeout,
			GameTimeout:    gameShutdownTimeout,
			SessionTimeout: sessionShutdownTimeout,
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

	gameErr := games.Wait(gameCtx)
	cancelGames()

	if gameErr != nil {
		log.Printf(
			"[shutdown] game cleanup failed: %v",
			gameErr,
		)
	} else {
		log.Println("[shutdown] all game executions cleaned up")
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
