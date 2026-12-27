package workspace

import (
	"fmt"
	"os"
)

const (
	ProductionRoot = "/run/arcadetty-workspaces"

	maxStorageBytes  = 128 * 1024 * 1024
	maxStorageInodes = 4096
)

// ValidateStorage verifies that the configured execution
// environment has an appropriate workspace filesystem.
func ValidateStorage() error {
	_, err := storageRoot()

	return err
}

func storageRoot() (string, error) {
	switch mode := os.Getenv("ARCADE_ENV"); mode {
	case "", "development":
		return "", nil

	case "production":
		if err := validateProductionStorage(
			ProductionRoot,
		); err != nil {
			return "", fmt.Errorf(
				"production workspace storage: %w",
				err,
			)
		}

		return ProductionRoot, nil

	default:
		return "", fmt.Errorf(
			"invalid workspace environment: %q",
			mode,
		)
	}
}
