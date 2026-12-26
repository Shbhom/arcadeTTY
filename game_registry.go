package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func resolveGameBinary(slug string) (string, error) {
	name, ok := gameBinaries[slug]
	if !ok {
		return "", fmt.Errorf(
			"unregistered game: %q", slug,
		)
	}

	if name == "" ||
		name == "." ||
		name == ".." ||
		filepath.Base(name) != name {
		return "", fmt.Errorf(
			"invalid registered binary name: %q", name,
		)
	}

	dir := os.Getenv("ARCADE_GAMES_DIR")
	if dir == "" {
		dir = "bin"
	}

	root, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf(
			"resolve games directory: %w", err,
		)
	}

	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf(
			"resolve games directory symlinks: %w", err,
		)
	}

	binary := filepath.Join(root, name)

	info, err := os.Lstat(binary)
	if err != nil {
		return "", fmt.Errorf(
			"inspect game executable: %w", err,
		)
	}

	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf(
			"game executable cannot be a symbolic link",
		)
	}

	if !info.Mode().IsRegular() {
		return "", fmt.Errorf(
			"game executable must be a regular file",
		)
	}

	if info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf(
			"game binary is not executable",
		)
	}

	if info.Mode().Perm()&0o022 != 0 {
		return "", fmt.Errorf(
			"game executable is group or world writable",
		)
	}

	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return "", fmt.Errorf(
			"privileged game executables are not allowed",
		)
	}

	return binary, nil
}
