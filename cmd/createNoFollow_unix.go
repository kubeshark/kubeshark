//go:build !windows

package cmd

import (
	"os"
	"syscall"
)

// createNoFollow creates or truncates name for writing, refusing a symlink as the final component.
func createNoFollow(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o644)
}
