//go:build linux

package resources

import "fmt"

func newProductionController() (Controller, error) {
	return nil, fmt.Errorf(
		"%w: Linux cgroup controller is not implemented yet",
		ErrUnsupported,
	)
}
