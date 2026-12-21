package cmd

import "os"

// createNoFollow creates or truncates name for writing; Windows has no O_NOFOLLOW.
func createNoFollow(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}
