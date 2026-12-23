package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// secureDestPath resolves dest to an absolute path that stays inside baseDir even after resolving symlinks.
func secureDestPath(baseDir, dest string) (string, error) {
	if dest == "" {
		return "", errors.New("empty destination")
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("cannot resolve base directory: %w", err)
	}
	// The base may itself be a symlink, e.g. /tmp on macOS.
	if resolvedBase, err := filepath.EvalSymlinks(absBase); err == nil {
		absBase = resolvedBase
	}
	full := dest
	if filepath.IsAbs(full) {
		full = filepath.Clean(full)
	} else {
		full = filepath.Join(absBase, full)
	}
	if !pathContained(absBase, full) {
		return "", fmt.Errorf("destination %q escapes the base directory %q", dest, absBase)
	}
	resolvedFull, err := resolveSymlinkedPath(full)
	if err != nil {
		return "", fmt.Errorf("cannot resolve destination %q: %w", dest, err)
	}
	if !pathContained(absBase, resolvedFull) {
		return "", fmt.Errorf("destination %q resolves through a symlink to %q, outside the base directory %q", dest, resolvedFull, absBase)
	}
	return full, nil
}

// pathContained reports whether the absolute, resolved target is base or lies beneath it.
func pathContained(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// resolveSymlinkedPath resolves symlinks in the deepest existing ancestor of p and keeps the rest.
func resolveSymlinkedPath(p string) (string, error) {
	cur := filepath.Clean(p)
	rest := ""
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if rest == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, rest), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", fmt.Errorf("%s is a dangling symlink", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			// Walked up to the root without finding an existing ancestor.
			return filepath.Clean(p), nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// isPlainFileName reports whether name is a single local path component.
func isPlainFileName(name string) bool {
	return name != "." && filepath.IsLocal(name) && filepath.Base(name) == name
}
