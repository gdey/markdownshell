//go:build wasm

package watomic

// Bool is a bool (one thread under WebAssembly).
type Bool struct{ v bool }

func (b *Bool) Load() bool   { return b.v }
func (b *Bool) Store(x bool) { b.v = x }

// Int32 is an int32.
type Int32 struct{ v int32 }

func (i *Int32) Load() int32   { return i.v }
func (i *Int32) Store(x int32) { i.v = x }

// Int64 is an int64.
type Int64 struct{ v int64 }

func (i *Int64) Load() int64   { return i.v }
func (i *Int64) Store(x int64) { i.v = x }
func (i *Int64) Swap(x int64) int64 {
	old := i.v
	i.v = x
	return old
}

// Pointer is a *T.
type Pointer[T any] struct{ v *T }

func (p *Pointer[T]) Load() *T   { return p.v }
func (p *Pointer[T]) Store(x *T) { p.v = x }

// Uint64 is a uint64.
type Uint64 struct{ v uint64 }

func (i *Uint64) Load() uint64   { return i.v }
func (i *Uint64) Store(x uint64) { i.v = x }
func (i *Uint64) Add(d uint64) uint64 {
	i.v += d
	return i.v
}
