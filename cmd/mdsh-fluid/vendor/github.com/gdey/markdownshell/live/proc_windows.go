//go:build windows

package live

import "os"

// processAlive reports whether pid is a running process. Nothing
// registers on Windows until the control socket's named pipe exists.
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	p.Release()
	return true
}
