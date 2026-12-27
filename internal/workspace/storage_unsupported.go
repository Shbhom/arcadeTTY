//go:build !linux

package workspace

import "fmt"

func validateProductionStorage(string) error {
	return fmt.Errorf(
		"production workspace storage requires Linux",
	)
}
