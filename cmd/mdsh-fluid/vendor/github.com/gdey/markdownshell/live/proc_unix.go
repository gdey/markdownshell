//go:build !windows

package live

import (
	"errors"
	"syscall"
)

// processAlive reports whether pid is a running process. A process of
// another user's that we may not signal still counts.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
