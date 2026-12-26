package resources

import "testing"

func TestDefaultLimits(t *testing.T) {
	tests := []struct {
		name   string
		limits Limits
	}{
		{"game", DefaultGameLimits()},
		{"server", DefaultServerLimits()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.limits.Validate(); err != nil {
				t.Fatalf("invalid default limits: %v", err)
			}
		})
	}
}

func TestLimitsValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Limits)
	}{
		{
			"zero CPU quota",
			func(l *Limits) { l.CPUQuotaPercent = 0 },
		},
		{
			"negative CPU quota",
			func(l *Limits) { l.CPUQuotaPercent = -1 },
		},
		{
			"zero memory high",
			func(l *Limits) { l.MemoryHighBytes = 0 },
		},
		{
			"negative memory high",
			func(l *Limits) { l.MemoryHighBytes = -1 },
		},
		{
			"zero memory max",
			func(l *Limits) { l.MemoryMaxBytes = 0 },
		},
		{
			"negative memory max",
			func(l *Limits) { l.MemoryMaxBytes = -1 },
		},
		{
			"memory high exceeds max",
			func(l *Limits) {
				l.MemoryHighBytes = l.MemoryMaxBytes + 1
			},
		},
		{
			"negative swap max",
			func(l *Limits) { l.SwapMaxBytes = -1 },
		},
		{
			"zero tasks max",
			func(l *Limits) { l.TasksMax = 0 },
		},
		{
			"negative tasks max",
			func(l *Limits) { l.TasksMax = -1 },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limits := DefaultGameLimits()
			tt.mutate(&limits)

			if err := limits.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestLimitsValidBoundaries(t *testing.T) {
	limits := DefaultGameLimits()

	limits.MemoryHighBytes = limits.MemoryMaxBytes
	limits.SwapMaxBytes = 0

	if err := limits.Validate(); err != nil {
		t.Fatalf("expected valid limits: %v", err)
	}
}

func TestZeroValueLimits(t *testing.T) {
	var limits Limits

	if err := limits.Validate(); err == nil {
		t.Fatal("zero-value limits must be rejected")
	}
}
