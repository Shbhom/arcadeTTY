package gamestart

import (
	"testing"
	"time"
)

func TestCountdownBoundaries(t *testing.T) {
	var countdown Countdown
	now := time.Unix(100, 0)
	if got := countdown.Status(now); got.Phase != Waiting {
		t.Fatalf("uninitialized status: %+v", got)
	}

	for _, tc := range []struct {
		elapsed time.Duration
		want    Status
	}{
		{0, Status{Phase: Waiting}},
		{WarnAfter - time.Nanosecond, Status{Phase: Waiting}},
		{WarnAfter, Status{Phase: Warning, RemainingSeconds: 30}},
		{WarnAfter + time.Nanosecond, Status{Phase: Warning, RemainingSeconds: 30}},
		{WarnAfter + time.Second, Status{Phase: Warning, RemainingSeconds: 29}},
		{WarnAfter + WarningTime - time.Nanosecond, Status{Phase: Warning, RemainingSeconds: 1}},
		{WarnAfter + WarningTime, Status{Phase: Expired}},
	} {
		got := countdown.Step(now.Add(tc.elapsed), false)
		if got != tc.want {
			t.Fatalf("at %v: got %+v, want %+v", tc.elapsed, got, tc.want)
		}
	}
	if !countdown.TimedOut() {
		t.Fatal("expiry was not committed")
	}
}

func TestCountdownStartDisablesTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		elapsed time.Duration
	}{
		{"immediate", 0},
		{"before warning", WarnAfter - time.Second},
		{"during warning", WarnAfter + time.Second},
		{"just before expiry", WarnAfter + WarningTime - time.Nanosecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var countdown Countdown
			now := time.Unix(100, 0)
			countdown.Step(now, false)
			if got := countdown.Step(now.Add(tc.elapsed), true); got.Phase != Started {
				t.Fatalf("start rejected: %+v", got)
			}
			if got := countdown.Step(now.Add(time.Hour), false); got.Phase != Started {
				t.Fatalf("started game expired: %+v", got)
			}
			if countdown.TimedOut() {
				t.Fatal("started game must never time out on the start screen")
			}
		})
	}
}

func TestCountdownExpiryPrecedesLateStart(t *testing.T) {
	var countdown Countdown
	now := time.Unix(100, 0)
	countdown.Step(now, false)

	deadline := now.Add(WarnAfter + WarningTime)
	if got := countdown.Step(deadline, true); got.Phase != Expired {
		t.Fatalf("late start accepted: %+v", got)
	}
	if got := countdown.Step(deadline.Add(time.Second), true); got.Phase != Expired {
		t.Fatalf("expired countdown restarted: %+v", got)
	}
	if !countdown.TimedOut() {
		t.Fatal("expected committed expiry")
	}
}

func TestCountdownStatusDoesNotCommitOutcome(t *testing.T) {
	var countdown Countdown
	now := time.Unix(100, 0)
	countdown.Step(now, false)
	deadline := now.Add(WarnAfter + WarningTime)

	if got := countdown.Status(deadline); got.Phase != Expired {
		t.Fatalf("expected observed expiry: %+v", got)
	}
	if countdown.TimedOut() {
		t.Fatal("render-only observation committed expiry")
	}
	countdown.Step(deadline, false)
	if !countdown.TimedOut() {
		t.Fatal("update did not commit expiry")
	}
}
