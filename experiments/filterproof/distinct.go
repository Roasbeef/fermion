package filterproof

import (
	"bytes"
	"cmp"
	"slices"
)

// A filter's size and its hash range depend on N, the number of distinct
// elements. Equal elements count once. Two different elements count twice,
// even if their hashes are equal. Both functions here find the distinct
// elements in order of their 64-bit SipHash. BIP158's reduction of a hash
// to its range keeps that order.

// hasher is the keyed hash that orders the elements. It is a type parameter
// so that tests can use one with collisions, at no cost to a guest.
type hasher interface {
	sum(data []byte) uint64
}

// entry is a distinct element: its hash, and the index of one occurrence.
type entry struct {
	hash  uint64
	index uint32
}

// sortDistinct finds the distinct elements by sorting every occurrence. If
// positions is not nil, it is set to each occurrence's place in the result.
func sortDistinct[H hasher](
	key H, elements [][]byte, positions []uint32,
) []entry {

	all := make([]entry, len(elements))
	for i, e := range elements {
		all[i] = entry{key.sum(e), uint32(i)}
	}
	ended(PhaseSipHash)
	slices.SortFunc(all, func(a, b entry) int {
		if c := cmp.Compare(a.hash, b.hash); c != 0 {
			return c
		}
		return cmp.Compare(a.index, b.index)
	})

	// kept never passes the entry being read, so the result can share
	// its array. group is where the current hash's elements start.
	kept, group := 0, 0
	for _, e := range all {
		if kept > 0 && all[kept-1].hash != e.hash {
			group = kept
		}
		at := group
		for at < kept && !bytes.Equal(
			elements[all[at].index], elements[e.index],
		) {
			at++
		}
		if at == kept {
			all[kept] = e
			kept++
		}
		if positions != nil {
			positions[e.index] = uint32(at)
		}
	}
	ended(PhaseOrder)

	return all[:kept]
}

// hint returns what a prover supplies in place of the sort: the number of
// distinct elements, and the place of each occurrence among them. The key
// is the one the filter uses.
func hint[H hasher](key H, elements [][]byte) (int, []uint32) {
	positions := make([]uint32, len(elements))

	return len(sortDistinct(key, elements, positions)), positions
}

// checkDistinct checks a hint and returns the same entries as a sort. It
// hashes each distinct element once.
//
// Every occurrence has to equal the first one at its position, so nothing
// required is missing and no position holds two elements. Every position
// has to be used, so nothing extra is present. Hashes do not decrease, so
// equal hashes are neighbors. Elements with equal hashes are compared with
// each other, and other elements differ because their hashes do. So no
// element has two positions, and n is the number of distinct elements. This
// holds even if someone finds SipHash collisions.
func checkDistinct[H hasher](
	key H, elements [][]byte, n int, positions []uint32,
) ([]entry, bool) {

	if n < 0 || n > len(elements) || len(positions) != len(elements) {
		return nil, false
	}
	// A position holds an index plus one here until it is checked.
	out := make([]entry, n)
	for i, at := range positions {
		if at >= uint32(n) {
			return nil, false
		}
		if out[at].index == 0 {
			out[at].index = uint32(i) + 1
		} else if !bytes.Equal(elements[out[at].index-1], elements[i]) {
			return nil, false
		}
	}
	ended(PhaseGroup)
	for at := range out {
		e := &out[at]
		if e.index == 0 {
			return nil, false
		}
		e.index--
		e.hash = key.sum(elements[e.index])
	}
	ended(PhaseSipHash)
	for at := range out {
		e := &out[at]
		for prev := at - 1; prev >= 0; prev-- {
			if out[prev].hash > e.hash {
				return nil, false
			}
			if out[prev].hash < e.hash {
				break
			}
			if bytes.Equal(elements[out[prev].index], elements[e.index]) {
				return nil, false
			}
		}
	}
	ended(PhaseOrder)

	return out, true
}
