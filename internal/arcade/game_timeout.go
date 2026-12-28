package arcade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/shubhom/arcadeTTY/internal/lifecycle"
)

const (
	gameExecutionTimeoutEnv     = "ARCADE_GAME_TIMEOUT"
	defaultGameExecutionTimeout = 30 * time.Minute
)

func configuredGameExecutionTimeout() (time.Duration, error) {
	raw, exists := os.LookupEnv(gameExecutionTimeoutEnv)
	if !exists {
		return defaultGameExecutionTimeout, nil
	}

	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return 0, fmt.Errorf("%s must be a positive Go duration", gameExecutionTimeoutEnv)
	}
	return timeout, nil
}

// newGameExecutionContext is called only after admission has been claimed.
// It inherits cancellation from the session and server shutdown.
func newGameExecutionContext(
	parent context.Context,
	timeout time.Duration,
) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(parent, timeout, lifecycle.ErrGameExecutionTimeout)
}

// gameExecutionError preserves the original failure (including cleanup
// errors), and distinguishes a game timeout from a parent cancellation.
func gameExecutionError(ctx context.Context, runErr error) error {
	if errors.Is(context.Cause(ctx), lifecycle.ErrGameExecutionTimeout) {
		return errors.Join(lifecycle.ErrGameExecutionTimeout, ctx.Err(), runErr)
	}

	if err := ctx.Err(); err != nil {
		return errors.Join(err, runErr)
	}

	return runErr
}
