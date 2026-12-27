package sandbox

import (
	"fmt"
	"os"
)

// NewLauncher selects a sandbox launcher based on
// the configured application environment.
func NewLauncher() (Launcher, error) {
	return selectLauncher(
		os.Getenv("ARCADE_ENV"),
		newProductionLauncher,
	)
}

func selectLauncher(
	env string,
	productionFactory func() (Launcher, error),
) (Launcher, error) {
	switch env {
	case "", "development":
		return NewDevelopmentLauncher(), nil

	case "production":
		launcher, err := productionFactory()
		if err != nil {
			return nil, fmt.Errorf(
				"initialize production sandbox launcher: %w",
				err,
			)
		}

		if launcher == nil {
			return nil, fmt.Errorf(
				"production sandbox launcher is unavailable",
			)
		}

		return launcher, nil

	default:
		return nil, fmt.Errorf(
			"invalid ARCADE_ENV value: %q",
			env,
		)
	}
}
