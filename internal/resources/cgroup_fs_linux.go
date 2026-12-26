//go:build linux

package resources

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func readCgroupFile(dir, name string) (string, error) {
	filename := filepath.Join(dir, name)

	content, err := os.ReadFile(filename)
	if err != nil {
		return "", fmt.Errorf(
			"read cgroup file %s: %w",
			filename,
			err,
		)
	}

	return strings.TrimSpace(string(content)), nil
}

func writeCgroupFile(dir, name, value string) error {
	filename := filepath.Join(dir, name)

	file, err := os.OpenFile(filename, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf(
			"open cgroup file %s: %w",
			filename,
			err,
		)
	}

	_, writeErr := file.WriteString(value)
	closeErr := file.Close()

	if writeErr != nil {
		return fmt.Errorf(
			"write cgroup file %s: %w",
			filename,
			writeErr,
		)
	}

	if closeErr != nil {
		return fmt.Errorf(
			"close cgroup file %s: %w",
			filename,
			closeErr,
		)
	}

	return nil
}
