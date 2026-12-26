package resources

import "fmt"

const MiB int64 = 1024 * 1024

type Limits struct {
	CPUQuotaPercent int64
	MemoryHighBytes int64
	MemoryMaxBytes  int64
	SwapMaxBytes    int64
	TasksMax        int64
}

// DefaultGameLimits returns the default resource
// budget for an individual game instance.
func DefaultGameLimits() Limits {
	return Limits{
		CPUQuotaPercent: 25,
		MemoryHighBytes: 32 * MiB,
		MemoryMaxBytes:  64 * MiB,
		SwapMaxBytes:    0,
		TasksMax:        32,
	}
}

// DefaultServerLimits returns the aggregate resource
// budget for the server and all its game processes.
func DefaultServerLimits() Limits {
	return Limits{
		CPUQuotaPercent: 200,
		MemoryHighBytes: 512 * MiB,
		MemoryMaxBytes:  1024 * MiB,
		SwapMaxBytes:    0,
		TasksMax:        768,
	}
}

func (l Limits) Validate() error {
	if l.CPUQuotaPercent <= 0 {
		return fmt.Errorf("CPU quota must be positive")
	}

	if l.MemoryHighBytes <= 0 {
		return fmt.Errorf("memory high must be positive")
	}

	if l.MemoryMaxBytes <= 0 {
		return fmt.Errorf("memory max must be positive")
	}

	if l.MemoryHighBytes > l.MemoryMaxBytes {
		return fmt.Errorf("memory high cannot exceed memory max")
	}

	if l.SwapMaxBytes < 0 {
		return fmt.Errorf("swap max cannot be negative")
	}

	if l.TasksMax <= 0 {
		return fmt.Errorf("tasks max must be positive")
	}

	return nil
}
