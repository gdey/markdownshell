//go:build gc && (amd64 || arm64)

package value

// goroutineKey returns a value that identifies the calling goroutine for
// as long as it runs (the address of its runtime descriptor). It is
// implemented in assembly; the value is only compared, never
// dereferenced.
func goroutineKey() uintptr
