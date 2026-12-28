package arcade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	sessionLifetimeEnv        = "ARCADE_SESSION_TIMEOUT"
	defaultSessionLifetime    = 60 * time.Minute
	sessionLifetimeCloseGrace = 2 * time.Second
)

var errSessionLifetimeExceeded = errors.New("admitted SSH session time limit reached")

func configuredSessionLifetime() (time.Duration, error) {
	raw, exists := os.LookupEnv(sessionLifetimeEnv)
	if !exists {
		return defaultSessionLifetime, nil
	}
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return 0, fmt.Errorf("%s must be a positive Go duration", sessionLifetimeEnv)
	}
	return timeout, nil
}

// newSessionLifetimeContext must be called after admission succeeds.
func newSessionLifetimeContext(
	parent context.Context,
	timeout time.Duration,
) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(parent, timeout, errSessionLifetimeExceeded)
}

func sessionLifetimeExpired(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errSessionLifetimeExceeded)
}

// watchSessionLifetime is started once for each admitted session. Ordinary
// cancellation or parent expiry does not trigger a forced connection close.
// Only the session's own lifetime deadline arms the transport fallback.
// No timer is created for the fallback until that deadline actually expires.
func watchSessionLifetime(
	ctx context.Context,
	transportCtx context.Context,
	grace time.Duration,
	closeConnection func() error,
) {
	<-ctx.Done()

	if !sessionLifetimeExpired(ctx) {
		return
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()

	select {
	case <-transportCtx.Done():
		return
	case <-timer.C:
		// The normal connection teardown may have raced the timer.
		if transportCtx.Err() == nil {
			_ = closeConnection()
		}
	}
}
