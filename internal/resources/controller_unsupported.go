//go:build !linux

package resources

import (
	"fmt"
	"runtime"
)

func newProductionController() (Controller, error) {
	return nil, fmt.Errorf(
		"%w: production requires Linux, current OS is %s",
		ErrUnsupported,
		runtime.GOOS,
	)
}
