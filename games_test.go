package main

import (
	"errors"
	"slices"
	"testing"
)

func TestFinalizeGame(t *testing.T) {
	exitErr := errors.New("game exited unsuccessfully")
	bridgeErr := errors.New("terminal bridge failed")
	cleanupErr := errors.New("process cleanup failed")
	scoreErr := errors.New("score reading failed")

	tests := []struct {
		name       string
		runErr     error
		cleanupErr error
		scoreErr   error

		wantScore int
		wantErrs  []error
		wantCalls []string
	}{
		{
			name:      "successful_game",
			wantScore: 150,
			wantCalls: []string{
				"run",
				"cleanup",
				"score",
			},
		},
		{
			name:       "cleanup_failure",
			cleanupErr: cleanupErr,
			wantErrs:   []error{cleanupErr},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
		{
			name:     "abnormal_game_exit",
			runErr:   exitErr,
			wantErrs: []error{exitErr},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
		{
			name:     "terminal_bridge_failure",
			runErr:   bridgeErr,
			wantErrs: []error{bridgeErr},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
		{
			name:     "score_reading_failure",
			scoreErr: scoreErr,
			wantErrs: []error{scoreErr},
			wantCalls: []string{
				"run",
				"cleanup",
				"score",
			},
		},
		{
			name:       "execution_and_cleanup_failure",
			runErr:     exitErr,
			cleanupErr: cleanupErr,
			wantErrs: []error{
				exitErr,
				cleanupErr,
			},
			wantCalls: []string{
				"run",
				"cleanup",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string

			score, err := finalizeGame(
				func() error {
					calls = append(calls, "run")
					return tt.runErr
				},
				func() error {
					calls = append(calls, "cleanup")
					return tt.cleanupErr
				},
				func() (int, error) {
					calls = append(calls, "score")
					return 150, tt.scoreErr
				},
			)

			if score != tt.wantScore {
				t.Fatalf(
					"expected score %d, got %d",
					tt.wantScore,
					score,
				)
			}

			if len(tt.wantErrs) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				for _, expected := range tt.wantErrs {
					if !errors.Is(err, expected) {
						t.Errorf(
							"expected error %v, got %v",
							expected,
							err,
						)
					}
				}
			}

			if !slices.Equal(calls, tt.wantCalls) {
				t.Fatalf(
					"expected call order %v, got %v",
					tt.wantCalls,
					calls,
				)
			}
		})
	}
}

func TestFinalizeGameCleanupErrorNotDuplicated(t *testing.T) {
	expectedErr := errors.New("process cleanup failed")

	cleanupCalls := 0
	scoreCalls := 0

	score, err := finalizeGame(
		func() error {
			return nil
		},
		func() error {
			cleanupCalls++
			return expectedErr
		},
		func() (int, error) {
			scoreCalls++
			return 150, nil
		},
	)

	if err != expectedErr {
		t.Fatalf(
			"expected original cleanup error, got %v",
			err,
		)
	}

	if cleanupCalls != 1 {
		t.Fatalf(
			"expected one cleanup call, got %d",
			cleanupCalls,
		)
	}

	if scoreCalls != 0 {
		t.Fatal("score was read despite cleanup failure")
	}

	if score != 0 {
		t.Fatal("score was returned despite cleanup failure")
	}
}
