package arcade

import (
	"fmt"
	"strconv"
	"time"

	"github.com/shubhom/arcadeTTY/internal/admission"
)

type admissionState struct {
	sessions    *admission.Gate
	games       *admission.Gate
	waitTimeout time.Duration
}

func newAdmissionState() (*admissionState, error) {
	maxSessions, err := admissionInt(
		"ARCADE_MAX_SESSIONS",
		15,
		1,
	)
	if err != nil {
		return nil, err
	}

	maxGames, err := admissionInt(
		"ARCADE_MAX_GAMES",
		6,
		1,
	)
	if err != nil {
		return nil, err
	}

	maxWaiting, err := admissionInt(
		"ARCADE_MAX_WAITING_SESSIONS",
		30,
		0,
	)
	if err != nil {
		return nil, err
	}

	if maxGames > maxSessions {
		return nil, fmt.Errorf(
			"maximum games cannot exceed maximum sessions",
		)
	}

	waitTimeout, err := time.ParseDuration(
		env("ARCADE_QUEUE_TIMEOUT", "5m"),
	)
	if err != nil || waitTimeout <= 0 {
		return nil, fmt.Errorf(
			"ARCADE_QUEUE_TIMEOUT must be a positive duration",
		)
	}

	sessions, err := admission.NewQueuedGate(
		maxSessions,
		maxWaiting,
	)
	if err != nil {
		return nil, err
	}

	games, err := admission.NewQueuedGate(
		maxGames,
		maxSessions,
	)
	if err != nil {
		return nil, err
	}

	return &admissionState{
		sessions:    sessions,
		games:       games,
		waitTimeout: waitTimeout,
	}, nil
}

func admissionInt(
	key string,
	fallback, minimum int,
) (int, error) {
	value, err := strconv.Atoi(
		env(key, strconv.Itoa(fallback)),
	)

	if err != nil || value < minimum {
		return 0, fmt.Errorf(
			"%s must be an integer >= %d",
			key,
			minimum,
		)
	}

	return value, nil
}

func (a *admissionState) closeAdmission() {
	a.sessions.CloseAdmission()
	a.games.CloseAdmission()
}
