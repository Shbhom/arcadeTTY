//go:build !linux

package sandbox

import (
	"fmt"
	"runtime"
)

func newProductionLauncher() (Launcher, error) {
	return nil, fmt.Errorf(
		"%w: production requires Linux, current OS is %s",
		ErrUnsupported,
		runtime.GOOS,
	)
}
