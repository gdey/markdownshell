package builtin

import (
	"math"
)

// Cancellable sorting. The standard library sorts cannot be interrupted,
// so a script could keep the host busy long after its deadline with one
// sort call. The merge sorts below poll for cancellation between blocks
// and merges; a poll function returning a non-nil error stops the sort,
// leaving the data in an unspecified order (the caller discards it).

const sortBlock = 24

// sortPermPoll stably sorts the permutation p with the three-way
// comparator cmp (ascending), calling poll regularly.
func sortPermPoll(p []int, cmp func(i, j int) int, poll func() error) error {
	n := len(p)
	if n < 2 {
		return nil
	}
	// Insertion sort of small blocks.
	for lo := 0; lo < n; lo += sortBlock {
		hi := min(lo+sortBlock, n)
		for i := lo + 1; i < hi; i++ {
			v := p[i]
			j := i
			for j > lo && cmp(p[j-1], v) > 0 {
				p[j] = p[j-1]
				j--
			}
			p[j] = v
		}
		if (lo/sortBlock)&255 == 0 {
			if err := poll(); err != nil {
				return err
			}
		}
	}
	if n <= sortBlock {
		return nil
	}
	if err := allocN(n, szInt); err != nil {
		return err
	}
	src, dst := p, make([]int, n)
	work := 0
	for w := sortBlock; w < n; w *= 2 {
		for lo := 0; lo < n; lo += 2 * w {
			mid, hi := min(lo+w, n), min(lo+2*w, n)
			if mid >= hi || cmp(src[mid-1], src[mid]) <= 0 {
				copy(dst[lo:hi], src[lo:hi])
			} else {
				i, j, k := lo, mid, lo
				for i < mid && j < hi {
					if cmp(src[j], src[i]) < 0 {
						dst[k] = src[j]
						j++
					} else {
						dst[k] = src[i]
						i++
					}
					k++
				}
				k += copy(dst[k:], src[i:mid])
				copy(dst[k:], src[j:hi])
			}
			if work += hi - lo; work >= 1<<14 {
				work = 0
				if err := poll(); err != nil {
					return err
				}
			}
		}
		src, dst = dst, src
	}
	if &src[0] != &p[0] {
		copy(p, src)
	}
	return nil
}

// sortFloatsPoll stably sorts xs in place, ascending (or descending when
// desc is set), polling regularly. NaN values must have been removed by
// the caller (see sortFloatsNaN).
func sortFloatsPoll(xs []float64, desc bool, poll func() error) error {
	n := len(xs)
	if n < 2 {
		return nil
	}
	after := func(a, b float64) bool { return a > b } // a must come after b
	if desc {
		after = func(a, b float64) bool { return a < b }
	}
	for lo := 0; lo < n; lo += sortBlock {
		hi := min(lo+sortBlock, n)
		for i := lo + 1; i < hi; i++ {
			v := xs[i]
			j := i
			for j > lo && after(xs[j-1], v) {
				xs[j] = xs[j-1]
				j--
			}
			xs[j] = v
		}
		if (lo/sortBlock)&255 == 0 {
			if err := poll(); err != nil {
				return err
			}
		}
	}
	if n <= sortBlock {
		return nil
	}
	if err := allocN(n, szFloat); err != nil {
		return err
	}
	src, dst := xs, make([]float64, n)
	work := 0
	for w := sortBlock; w < n; w *= 2 {
		for lo := 0; lo < n; lo += 2 * w {
			mid, hi := min(lo+w, n), min(lo+2*w, n)
			if mid >= hi || !after(src[mid-1], src[mid]) {
				copy(dst[lo:hi], src[lo:hi])
			} else {
				i, j, k := lo, mid, lo
				for i < mid && j < hi {
					if after(src[i], src[j]) {
						dst[k] = src[j]
						j++
					} else {
						dst[k] = src[i]
						i++
					}
					k++
				}
				k += copy(dst[k:], src[i:mid])
				copy(dst[k:], src[j:hi])
			}
			if work += hi - lo; work >= 1<<14 {
				work = 0
				if err := poll(); err != nil {
					return err
				}
			}
		}
		src, dst = dst, src
	}
	if &src[0] != &xs[0] {
		copy(xs, src)
	}
	return nil
}

// sortFloatsNaN is sortFloatsPoll for data that may hold NaN: the NaN
// values are moved (in their original order) to the end for an ascending
// sort and to the front for a descending one, as Octave's sort does.
func sortFloatsNaN(xs []float64, desc bool, poll func() error) error {
	nan := 0
	for _, x := range xs {
		if x != x {
			nan++
		}
	}
	if nan == 0 {
		return sortFloatsPoll(xs, desc, poll)
	}
	n := len(xs)
	k := 0
	for _, x := range xs {
		if x == x {
			xs[k] = x
			k++
		}
	}
	// NaN payloads are not preserved; none of the callers can tell.
	if desc {
		copy(xs[nan:], xs[:k])
		for i := 0; i < nan; i++ {
			xs[i] = math.NaN()
		}
		return sortFloatsPoll(xs[nan:], desc, poll)
	}
	for i := k; i < n; i++ {
		xs[i] = math.NaN()
	}
	return sortFloatsPoll(xs[:k], desc, poll)
}
