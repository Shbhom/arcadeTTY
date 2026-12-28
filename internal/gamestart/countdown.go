// Package gamestart implements the initial game start-screen countdown.
// Server-owned game and SSH session limits remain independent.
package gamestart

import (
	"errors"
	"time"
)

const (
	WarnAfter   = time.Minute
	WarningTime = 30 * time.Second

	// ExpiredExitCode is reserved for games that leave their initial
	// start screen without beginning a round. No score may be submitted.
	ExpiredExitCode = 42
)

var ErrStartTimeout = errors.New("game start-screen time limit reached")

type Phase uint8

const (
	Waiting Phase = iota
	Warning
	Started
	Expired
)

type Status struct {
	Phase            Phase
	RemainingSeconds int
}

// Countdown is owned by the game's update/render loop. Its zero value is
// ready to use. The clock begins on the first start-screen update, not
// while the executable is being prepared or waiting for admission.
type Countdown struct {
	begun  bool
	since  time.Time
	result Phase
}

// Step returns the current status and permanently accepts either a start
// request before the deadline or expiry at/after the deadline. Other input
// must be supplied as startRequested=false and cannot reset the clock.
func (c *Countdown) Step(now time.Time, startRequested bool) Status {
	if !c.begun {
		c.begun = true
		c.since = now
	}

	status := c.Status(now)
	switch status.Phase {
	case Started, Expired:
		c.result = status.Phase
		return status
	default:
		if startRequested {
			c.result = Started
			return Status{Phase: Started}
		}
		return status
	}
}

// Status lets a renderer observe the current countdown without changing
// its outcome. Only Step commits a start or expiry.
func (c *Countdown) Status(now time.Time) Status {
	if c.result == Started || c.result == Expired {
		return Status{Phase: c.result}
	}
	if !c.begun {
		return Status{Phase: Waiting}
	}
	elapsed := now.Sub(c.since)
	if elapsed >= WarnAfter+WarningTime {
		return Status{Phase: Expired}
	}
	if elapsed < WarnAfter {
		return Status{Phase: Waiting}
	}

	remaining := WarnAfter + WarningTime - elapsed
	// Ceiling division keeps the final positive fraction at 00:01
	// rather than displaying 00:00 before actual expiry.
	seconds := int((remaining + time.Second - 1) / time.Second)
	return Status{Phase: Warning, RemainingSeconds: seconds}
}

func (c *Countdown) TimedOut() bool {
	return c.result == Expired
}
