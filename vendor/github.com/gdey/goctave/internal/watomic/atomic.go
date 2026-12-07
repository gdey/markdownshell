//go:build !wasm

package watomic

import "sync/atomic"

// Bool is an atomic bool.
type Bool struct{ v atomic.Bool }

func (b *Bool) Load() bool   { return b.v.Load() }
func (b *Bool) Store(x bool) { b.v.Store(x) }

// Int32 is an atomic int32.
type Int32 struct{ v atomic.Int32 }

func (i *Int32) Load() int32   { return i.v.Load() }
func (i *Int32) Store(x int32) { i.v.Store(x) }

// Int64 is an atomic int64.
type Int64 struct{ v atomic.Int64 }

func (i *Int64) Load() int64        { return i.v.Load() }
func (i *Int64) Store(x int64)      { i.v.Store(x) }
func (i *Int64) Swap(x int64) int64 { return i.v.Swap(x) }

// Pointer is an atomic *T.
type Pointer[T any] struct{ v atomic.Pointer[T] }

func (p *Pointer[T]) Load() *T   { return p.v.Load() }
func (p *Pointer[T]) Store(x *T) { p.v.Store(x) }

// Uint64 is an atomic uint64.
type Uint64 struct{ v atomic.Uint64 }

func (i *Uint64) Load() uint64        { return i.v.Load() }
func (i *Uint64) Store(x uint64)      { i.v.Store(x) }
func (i *Uint64) Add(d uint64) uint64 { return i.v.Add(d) }
