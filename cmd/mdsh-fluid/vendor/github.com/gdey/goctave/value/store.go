package value

import "unsafe"

// store is the typed, column-major element storage of an Array. The only
// implementation is vec[T]; the interface lets shape-only operations be
// written once for every element type.
type store interface {
	length() int
	// gather returns a new store holding the elements at pos.
	gather(pos []int) store
	// scatter writes src (same dynamic type; length 1 or len(pos)) at pos.
	scatter(pos []int, src store)
	// fillAll writes src (length 1 or length()) over every element.
	fillAll(src store)
	// resize returns storage for dims nd holding the overlapping block of
	// the old contents (dims od), padded with the zero value. It may reuse
	// and extend the receiver's backing array.
	resize(od, nd []int) store
	clone() store
	// alloc returns a new zeroed store of the same type with capacity n and
	// length 0.
	alloc(n int) store
	appendRange(src store, off, n int) store
	permute(dims, perm []int) store
}

type vec[T any] []T

func (v vec[T]) length() int { return len(v) }

func (v vec[T]) gather(pos []int) store { return vec[T](gatherSlice([]T(v), pos)) }

func (v vec[T]) scatter(pos []int, src store) { scatterSlice([]T(v), pos, []T(src.(vec[T]))) }

func (v vec[T]) fillAll(src store) {
	s := src.(vec[T])
	if len(s) == 1 {
		x := s[0]
		for i := range v {
			v[i] = x
		}
		return
	}
	copy(v, s)
}

func (v vec[T]) resize(od, nd []int) store {
	var zero T
	return vec[T](resizeSlice([]T(v), od, nd, zero))
}

func (v vec[T]) clone() store {
	out := mkVec[T](len(v))
	copy(out, v)
	return out
}

func (v vec[T]) alloc(n int) store { return vec[T](mkCap[T](0, n)) }

func (v vec[T]) appendRange(src store, off, n int) store {
	return append(v, src.(vec[T])[off:off+n]...)
}

func (v vec[T]) permute(dims, perm []int) store {
	return vec[T](permuteSlice([]T(v), dims, perm))
}

func gatherSlice[T any](data []T, pos []int) []T {
	out := mk[T](len(pos))
	for i, p := range pos {
		out[i] = data[p]
	}
	return out
}

func scatterSlice[T any](data []T, pos []int, src []T) {
	if len(src) == 1 {
		x := src[0]
		for _, p := range pos {
			data[p] = x
		}
		return
	}
	for i, p := range pos {
		data[p] = src[i]
	}
}

// growSlice returns data extended to length n (n >= len(data)), the new
// elements set to pad. Capacity at least doubles when a reallocation is
// needed, so repeated growth by one element is amortised O(1).
func growSlice[T any](data []T, n int, pad T) []T {
	old := len(data)
	if n <= cap(data) {
		data = data[:n]
	} else {
		nc := 2 * cap(data)
		if nc < n {
			nc = n
		}
		if nc > n {
			// Doubling is an optimisation: when the doubled capacity
			// does not fit the memory budget, grow to exactly n.
			var z T
			if err := checkAlloc(int64(nc), int64(unsafe.Sizeof(z))); err != nil {
				nc = n
			} else if b := currentBudget(); b != nil {
				// mkCap charges again; give the probe back.
				b.refund(int64(nc) * int64(unsafe.Sizeof(z)))
			}
		}
		nd := mkCap[T](n, nc)
		copy(nd, data)
		data = nd
	}
	for i := old; i < n; i++ {
		data[i] = pad
	}
	return data
}

// resizeSlice implements store.resize for any element type with an explicit
// padding value.
func resizeSlice[T any](data []T, od, nd []int, pad T) []T {
	k := max(len(od), len(nd))
	o, d := padDims(od, k), padDims(nd, k)
	n := numelOf(d)
	if len(data) == 0 {
		return growSlice(data[:0], n, pad)
	}
	// Fast path: only the last non-singleton dimension changes, so the old
	// contents are a prefix (grow) or the new contents are a prefix (shrink).
	diff, ndiff := -1, 0
	for i := 0; i < k; i++ {
		if o[i] != d[i] {
			diff = i
			ndiff++
		}
	}
	if ndiff == 0 {
		return data
	}
	if ndiff == 1 {
		tail := true
		for i := diff + 1; i < k; i++ {
			if d[i] != 1 {
				tail = false
			}
		}
		if tail {
			if n <= len(data) {
				return data[:n]
			}
			return growSlice(data, n, pad)
		}
	}
	out := mk[T](n)
	for i := range out {
		out[i] = pad
	}
	m := make([]int, k)
	for i := 0; i < k; i++ {
		m[i] = min(o[i], d[i])
		if m[i] == 0 {
			return out
		}
	}
	os, ds := make([]int, k), make([]int, k)
	so, sd := 1, 1
	for i := 0; i < k; i++ {
		os[i], ds[i] = so, sd
		so *= o[i]
		sd *= d[i]
	}
	c := make([]int, k)
	src, dst := 0, 0
	for {
		copy(out[dst:dst+m[0]], data[src:src+m[0]])
		i := 1
		for ; i < k; i++ {
			c[i]++
			src += os[i]
			dst += ds[i]
			if c[i] < m[i] {
				break
			}
			src -= os[i] * c[i]
			dst -= ds[i] * c[i]
			c[i] = 0
		}
		if i >= k {
			break
		}
	}
	return out
}

// permuteSlice rearranges column-major data with dimensions dims so that
// output dimension k is input dimension perm[k] (0-based permutation of
// 0..len(dims)-1).
func permuteSlice[T any](data []T, dims, perm []int) []T {
	k := len(dims)
	out := mk[T](len(data))
	if len(data) == 0 {
		return out
	}
	stride := make([]int, k)
	s := 1
	for i := 0; i < k; i++ {
		stride[i] = s
		s *= dims[i]
	}
	nd := make([]int, k)
	st := make([]int, k) // source stride of output dimension i
	for i := 0; i < k; i++ {
		nd[i] = dims[perm[i]]
		st[i] = stride[perm[i]]
	}
	c := make([]int, k)
	src := 0
	for j := range out {
		out[j] = data[src]
		for i := 0; i < k; i++ {
			c[i]++
			src += st[i]
			if c[i] < nd[i] {
				break
			}
			src -= st[i] * c[i]
			c[i] = 0
		}
	}
	return out
}
