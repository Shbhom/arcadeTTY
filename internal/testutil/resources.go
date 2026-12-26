package testutil

import (
	"os"
	"runtime"
	"testing"
	"time"
)

// CountOpenDescriptors returns the number of open
// file descriptors in the current process.
func CountOpenDescriptors(t testing.TB) int {
	t.Helper()

	// Linux.
	entries, err := os.ReadDir("/proc/self/fd")
	if err == nil {
		return len(entries)
	}

	// macOS.
	entries, err = os.ReadDir("/dev/fd")
	if err == nil {
		return len(entries)
	}

	t.Skip("descriptor enumeration is unavailable")

	return 0
}

// ResourceSnapshot represents resource usage at
// a particular point in time.
type ResourceSnapshot struct {
	Descriptors int
	Goroutines  int
	HeapAlloc   uint64
	HeapObjects uint64
}

// Snapshot captures the current resource usage.
func Snapshot(t testing.TB) ResourceSnapshot {
	t.Helper()

	descriptors := CountOpenDescriptors(t)

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	return ResourceSnapshot{
		Descriptors: descriptors,
		Goroutines:  runtime.NumGoroutine(),
		HeapAlloc:   mem.HeapAlloc,
		HeapObjects: mem.HeapObjects,
	}
}

// WaitUntil waits for a condition to become true
// within the specified timeout.
func WaitUntil(
	timeout time.Duration,
	condition func() bool,
) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		if condition() {
			return true
		}

		select {
		case <-timer.C:
			return condition()

		case <-ticker.C:
		}
	}
}
