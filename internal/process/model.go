package process

import "time"

type State string

const (
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateStopping State = "stopping"
	StateExited   State = "exited"
	StateFailed   State = "failed"
)

// Config defines how a game process should be launched.
type Config struct {
	ID          string
	Binary      string
	Args        []string
	Env         []string
	WorkingDir  string
	Rows        uint16
	Cols        uint16
	GracePeriod time.Duration
}

// Info represents a read-only snapshot of a managed process.
type Info struct {
	ID           string
	PID          int
	State        State
	CleanupState CleanupState
	StartedAt    time.Time
	ExitedAt     time.Time
	ExitCode     int
}

// Result represents the outcome of a process execution.
type Result struct {
	ExitCode int
	Duration time.Duration
	Err      error
}

type CleanupState string

const (
	CleanupPending   CleanupState = "pending"
	CleanupRunning   CleanupState = "running"
	CleanupFailed    CleanupState = "failed"
	CleanupSucceeded CleanupState = "succeeded"
)
