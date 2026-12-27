package arcade

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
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

	requireRoot, err := requireProductionOwnership()
	if err != nil {
		return "", err
	}

	if requireRoot {
		if err := validateGamesDirectoryChain(
			root, true,
		); err != nil {
			return "", err
		}
	} else {
		if err := validateGamesDirectory(
			root, false,
		); err != nil {
			return "", err
		}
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

	if err := validateTrustedOwnership(
		info, binary, requireRoot,
	); err != nil {
		return "", err
	}

	return binary, nil
}

func validateTrustedOwnership(
	info os.FileInfo,
	path string,
	requireRoot bool,
) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf(
			"cannot determine ownership: %s", path,
		)
	}

	uid := stat.Uid

	if requireRoot {
		if uid != 0 {
			return fmt.Errorf(
				"production path must be root-owned: %s",
				path,
			)
		}
	} else if uid != 0 && uid != uint32(os.Geteuid()) {
		return fmt.Errorf(
			"untrusted path owner: %s (uid=%d)",
			path, uid,
		)
	}

	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf(
			"path is group or world writable: %s",
			path,
		)
	}

	return nil
}

func validateGamesDirectory(
	path string,
	requireRoot bool,
) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf(
			"inspect games directory: %w", err,
		)
	}

	if !info.IsDir() {
		return fmt.Errorf(
			"games path is not a directory: %s",
			path,
		)
	}

	return validateTrustedOwnership(
		info, path, requireRoot,
	)
}

func validateGamesDirectoryChain(
	path string,
	requireRoot bool,
) error {
	current := filepath.Clean(path)

	if !filepath.IsAbs(current) {
		return fmt.Errorf(
			"games directory must be absolute: %s",
			current,
		)
	}

	for {
		if err := validateGamesDirectory(
			current, requireRoot,
		); err != nil {
			return err
		}

		parent := filepath.Dir(current)

		if parent == current {
			break
		}

		current = parent
	}

	return nil
}

func requireProductionOwnership() (bool, error) {
	switch env := os.Getenv("ARCADE_ENV"); env {
	case "", "development":
		return false, nil
	case "production":
		return true, nil
	default:
		return false, fmt.Errorf(
			"invalid ARCADE_ENV value: %q", env,
		)
	}
}
