package value

import (
	"math"
	"unsafe"
)

// Sizer measures the memory held by values, for the memory budget. Values
// reachable more than once (shared cells, DAGs) are counted once per Sizer
// when Dedup is set. The walk is iterative, so deeply nested values do not
// grow the Go stack.
type Sizer struct {
	// Dedup makes the Sizer remember every container and array it has
	// counted, so that shared values are counted once.
	Dedup bool
	// MaxNodes stops the walk after that many values (0: no limit); Bytes
	// then reports math.MaxInt64.
	MaxNodes int
	// Handle, when non-nil, is called for every function handle so that
	// the owner can add the values the handle captures (with Add).
	Handle func(s *Sizer, fh *FuncHandle)
	// Stop, when non-nil, is asked every few thousand values whether the
	// walk must be abandoned; Bytes then reports math.MaxInt64.
	Stop func() bool

	bytes int64
	nodes int
	over  bool
	seen  map[unsafe.Pointer]struct{}
	stack []Value
}

// Bytes returns the bytes counted so far, or math.MaxInt64 when the walk
// was cut short by MaxNodes.
func (s *Sizer) Bytes() int64 {
	if s.over {
		return math.MaxInt64
	}
	return s.bytes
}

// AddBytes counts n bytes that belong to the owner's own bookkeeping
// (variable tables, captured environments, ...).
func (s *Sizer) AddBytes(n int64) { s.bytes += n }

// Nodes returns the number of values visited.
func (s *Sizer) Nodes() int { return s.nodes }

func (s *Sizer) mark(p unsafe.Pointer) bool {
	if !s.Dedup {
		return true
	}
	if s.seen == nil {
		s.seen = make(map[unsafe.Pointer]struct{})
	}
	if _, dup := s.seen[p]; dup {
		return false
	}
	s.seen[p] = struct{}{}
	return true
}

// Add counts v and everything reachable from it.
func (s *Sizer) Add(v Value) {
	if v == nil || s.over {
		return
	}
	base := len(s.stack)
	s.stack = append(s.stack, v)
	for len(s.stack) > base {
		n := len(s.stack) - 1
		v := s.stack[n]
		s.stack[n] = nil
		s.stack = s.stack[:n]
		if v == nil {
			continue
		}
		s.nodes++
		if s.nodes&0xffff == 0 && s.Stop != nil && s.Stop() {
			s.over = true
			s.stack = s.stack[:base]
			return
		}
		if s.MaxNodes > 0 && s.nodes > s.MaxNodes {
			s.over = true
			s.stack = s.stack[:base]
			return
		}
		switch x := v.(type) {
		case *Array:
			// An unshared array has one holder and cannot be reached
			// twice, so it needs no bookkeeping.
			if x == nullMatrix || (x.isShared() && !s.mark(unsafe.Pointer(x))) {
				continue
			}
			s.bytes += allocOverhead + storeBytes(x.data)
		case *Cell:
			if !s.mark(unsafe.Pointer(x)) {
				continue
			}
			s.bytes += allocOverhead + int64(cap(x.data))*16
			s.stack = append(s.stack, x.data...)
		case *Struct:
			if !s.mark(unsafe.Pointer(x)) {
				continue
			}
			s.bytes += allocOverhead
			for _, col := range x.vals {
				s.bytes += allocOverhead + int64(cap(col))*16
				s.stack = append(s.stack, col...)
			}
		case *Map:
			if !s.mark(unsafe.Pointer(x)) {
				continue
			}
			s.bytes += allocOverhead + int64(cap(x.vals))*16 + int64(cap(x.nkeys))*8
			for _, k := range x.skeys {
				s.bytes += 16 + int64(len(k))
			}
			s.stack = append(s.stack, x.vals...)
		case *FuncHandle:
			if !s.mark(unsafe.Pointer(x)) {
				continue
			}
			s.bytes += allocOverhead + int64(len(x.Text))
			if s.Handle != nil {
				s.Handle(s, x)
			}
		}
	}
}

// storeBytes returns the bytes of an array's element storage (its
// capacity, which is what growth by doubling really holds).
func storeBytes(d store) int64 {
	switch d := d.(type) {
	case vec[float64]:
		return int64(cap(d)) * 8
	case vec[float32]:
		return int64(cap(d)) * 4
	case vec[int8]:
		return int64(cap(d))
	case vec[int16]:
		return int64(cap(d)) * 2
	case vec[int32]:
		return int64(cap(d)) * 4
	case vec[int64]:
		return int64(cap(d)) * 8
	case vec[uint8]:
		return int64(cap(d))
	case vec[uint16]:
		return int64(cap(d)) * 2
	case vec[uint32]:
		return int64(cap(d)) * 4
	case vec[uint64]:
		return int64(cap(d)) * 8
	case vec[bool]:
		return int64(cap(d))
	case vec[complex128]:
		return int64(cap(d)) * 16
	case vec[complex64]:
		return int64(cap(d)) * 8
	}
	return 0
}

// SizeOf returns the bytes held by v. When v has more than maxNodes
// values (maxNodes > 0) it returns math.MaxInt64. Shared parts are counted
// once, except under a small node limit (at most 1024), where the walk is
// short anyway and is done without bookkeeping.
func SizeOf(v Value, maxNodes int) int64 {
	if a, ok := v.(*Array); ok {
		return allocOverhead + storeBytes(a.data)
	}
	s := Sizer{Dedup: maxNodes <= 0 || maxNodes > 1024, MaxNodes: maxNodes}
	s.Add(v)
	return s.Bytes()
}
