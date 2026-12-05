// +build plan9 nacl windows wasip1

// mdsh: wasip1 added, so the cast plugin builds for WebAssembly (see
// ../README.md).

package vt10x

import (
	"os"
)

func ioctl(f *os.File, cmd, p uintptr) error {
	return nil
}

func ResizePty(*os.File) error {
	return nil
}
