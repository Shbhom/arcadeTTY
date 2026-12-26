package resources

import (
	"fmt"
	"os"
)

// NewController selects a resource controller
// based on the configured application environment.
func NewController() (Controller, error) {
	return selectController(
		os.Getenv("ARCADE_ENV"),
		newProductionController,
	)
}

func selectController(
	env string,
	productionFactory func() (Controller, error),
) (Controller, error) {
	switch env {
	case "", "development":
		return NewDevelopmentController(), nil

	case "production":
		controller, err := productionFactory()
		if err != nil {
			return nil, fmt.Errorf(
				"initialize production resource controller: %w",
				err,
			)
		}

		if controller == nil {
			return nil, fmt.Errorf(
				"production resource controller is unavailable",
			)
		}

		return controller, nil

	default:
		return nil, fmt.Errorf(
			"invalid ARCADE_ENV value: %q",
			env,
		)
	}
}
