package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"charm.land/ssh"
)

const shutdownTimeout = 15 * time.Second

func shutdownServer(server *ssh.Server) error {
	log.Println("[shutdown] initiated")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		shutdownTimeout,
	)
	defer cancel()

	appLifecycle.BeginShutdown()

	log.Println("[shutdown] game admission closed")
	log.Println("[shutdown] application context cancelled")

	sshDone := make(chan error, 1)

	go func() {
		sshDone <- server.Shutdown(ctx)
	}()

	log.Println("[shutdown] waiting for active games")

	gameErr := appLifecycle.Wait(ctx)

	if gameErr != nil {
		log.Printf(
			"[shutdown] game cleanup failed: %v",
			gameErr,
		)
	} else {
		log.Println("[shutdown] all game executions cleaned up")
	}

	log.Println("[shutdown] closing remaining SSH connections")

	closeErr := server.Close()

	var sshErr error

	select {
	case sshErr = <-sshDone:
	case <-ctx.Done():
		sshErr = ctx.Err()
	}

	err := errors.Join(gameErr, closeErr, sshErr)

	if err != nil {
		return fmt.Errorf("server shutdown: %w", err)
	}

	log.Println("[shutdown] completed successfully")

	return nil
}
