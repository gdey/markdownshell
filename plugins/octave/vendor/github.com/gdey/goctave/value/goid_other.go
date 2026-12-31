//go:build !(gc && (amd64 || arm64 || wasm))

package value

import "runtime"

// goroutineKey returns a value that identifies the calling goroutine: its
// numeric id, parsed from the header line of its stack trace ("goroutine
// 123 [running]:"). This portable fallback is much slower than the
// assembly version used on amd64 and arm64.
func goroutineKey() uintptr {
	var buf [40]byte
	n := runtime.Stack(buf[:], false)
	var id uintptr
	for _, c := range buf[len("goroutine "):n] {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uintptr(c-'0')
	}
	return id
}
