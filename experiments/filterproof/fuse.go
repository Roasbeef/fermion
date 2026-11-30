package filterproof

import "math/bits"

// This is a three-way binary fuse filter, after Graf and Lemire's "Binary
// Fuse Filters". Its size rule uses integers, because a guest and every
// peer have to agree on it. An element's 64-bit hash gives a 20-bit
// fingerprint from its high bits. Its three slots come from the other 44
// bits, so they say nothing about the fingerprint.
//
// A correct check means that every required element matches. It does not
// make the table unique, and it does not stop a prover from making a
// limited number of extra elements match. Adversary measures that.

const (
	// fingerprintBits gives a false-match rate of 2^-20. BIP158's is
	// 1/784,931, or about 2^-19.6.
	fingerprintBits = 20
	slotBits        = 64 - fingerprintBits

	// MaxCounter bounds the seeds a prover can try, and with them its
	// choice of a hash.
	MaxCounter = 63

	// maxElements is more than a block can hold. A stripped block has at
	// most a million bytes, and an output with a script takes ten.
	maxElements = 1 << 17
)

// segmentStarts[i] is the smallest N with segments of 2^(i+2) slots. It is
// the reference rule, floor(ln N / ln 3.33 + 2.25), written as integers.
// Larger sets keep the last length, which leaves 11 hash bits to pick the
// first segment.
var segmentStarts = [...]uint32{
	1, 3, 9, 28, 92, 304, 1010, 3362, 11193, 37273,
}

// fuseShape is the size of a table. It depends only on N.
type fuseShape struct {
	// offsetBits is log2 of the length of a segment.
	offsetBits uint
	// starts is how many segments can be an element's first segment.
	starts uint32
	slots  uint32
}

// shapeFor returns the table's shape for n elements. It fails if n is zero
// or more than a block can hold.
func shapeFor(n int) (fuseShape, bool) {
	if n < 1 || n > maxElements {
		return fuseShape{}, false
	}
	s := fuseShape{}
	for i, first := range segmentStarts {
		if uint32(n) >= first {
			s.offsetBits = uint(i) + 2
		}
	}
	// The reference size factor is 0.875 + 0.25 ln 10^6 / ln N, and at
	// least 1.125. ln 10^6 is 19.93 ln 2. This uses log2 N rounded down
	// and rounds up in units of 1/1024, so it is at least as large. Small sets use the
	// factor for N = 4.
	log := max(uint32(bits.Len32(uint32(n)))-1, 2)
	factor := max(896+(5103+log-1)/log, 1152)
	capacity := (uint64(n)*uint64(factor) + 1023) / 1024
	segments := uint32((capacity + 1<<s.offsetBits - 1) >> s.offsetBits)
	s.starts = max(segments, 3) - 2
	s.slots = (s.starts + 2) << s.offsetBits

	return s, true
}

// locate splits a hash into an element's three slots and its fingerprint.
// The slots are in three neighboring segments, so they always differ.
func (s *fuseShape) locate(hash uint64) (slots [3]uint32, print uint32) {
	print = uint32(hash >> slotBits)
	segment, mask := uint32(1)<<s.offsetBits, uint32(1)<<s.offsetBits-1
	rest := hash & (1<<slotBits - 1)
	for i := range slots {
		slots[i] = uint32(i)*segment + uint32(rest)&mask
		rest >>= s.offsetBits
	}
	// rest holds startBits bits now. Some first segments are picked
	// slightly more often, by less than starts/2^startBits.
	startBits := slotBits - 3*s.offsetBits
	first := uint32(rest*uint64(s.starts)>>startBits) << s.offsetBits
	for i := range slots {
		slots[i] += first
	}

	return slots, print
}

// fuseKey derives the SipHash key for one counter.
func fuseKey(hash *[32]byte, counter uint8) sipKey {
	var buf [48]byte
	copy(buf[:15], "fermion/fuse/v0")
	copy(buf[15:47], hash[:])
	buf[47] = counter
	sum := sumSHA256(buf[:])

	return blockKey(&sum)
}

// Fuse is a fuse filter and the parts of its hint.
type Fuse struct {
	// Counter picks the hash key.
	Counter uint8

	// N is the number of distinct elements. It fixes the table's size.
	N int

	// Table holds the fingerprints in 20 bits each, highest bit first.
	Table []byte

	// Positions is the hint for checking N. It is not part of the
	// filter a client downloads.
	Positions []uint32
}

// Bytes returns the filter a client downloads: N as a CompactSize, the
// counter and the table.
func (f *Fuse) Bytes() []byte {
	out := appendCompactSize(nil, uint64(f.N))

	return append(append(out, f.Counter), f.Table...)
}

// BuildFuse builds a filter. Slots that no element sets hold zero. It
// fails if no counter works or the set has no valid size.
func BuildFuse(hash *[32]byte, elements [][]byte) (*Fuse, bool) {
	return Adversary{}.BuildFuse(hash, elements)
}

// Adversary is a prover that makes a filter which passes CheckFuse but
// matches more than its elements.
type Adversary struct {
	// Fill, if not nil, gives the value of each slot that no element or
	// target sets.
	Fill func(slot uint32) uint32

	// Targets are extra elements that have to match. They do not change
	// N or the table's size.
	Targets [][]byte
}

// BuildFuse builds a filter over the elements that also matches every
// target. It fails if no counter allows that.
func (a Adversary) BuildFuse(
	hash *[32]byte, elements [][]byte,
) (*Fuse, bool) {

	for counter := 0; counter <= MaxCounter; counter++ {
		f, ok := a.build(hash, elements, uint8(counter))
		if ok {
			return f, true
		}
	}

	return nil, false
}

func (a Adversary) build(
	hash *[32]byte, elements [][]byte, counter uint8,
) (*Fuse, bool) {

	key := fuseKey(hash, counter)
	n, positions := hint(key, elements)
	shape, ok := shapeFor(n)
	if !ok {
		return nil, false
	}
	// A target that is already an element counts once.
	all := append(elements[:len(elements):len(elements)], a.Targets...)
	entries := sortDistinct(key, all, nil)
	order, free, ok := peel(&shape, entries)
	if !ok {
		return nil, false
	}
	table := make([]uint32, shape.slots)
	if a.Fill != nil {
		for at := range table {
			if free[at] {
				table[at] = a.Fill(uint32(at)) & (1<<fingerprintBits - 1)
			}
		}
	}

	// Each element sets a slot that no element handled before it uses.
	for i := len(order) - 1; i >= 0; i-- {
		slots, print := shape.locate(entries[order[i].element].hash)
		for _, slot := range slots {
			if slot != order[i].slot {
				print ^= table[slot]
			}
		}
		table[order[i].slot] = print
	}
	w := bitWriter{}
	for _, v := range table {
		w.write(v, fingerprintBits)
	}

	return &Fuse{
		Counter: counter, N: n, Table: w.bytes(), Positions: positions,
	}, true
}

// peeled is an element and the slot it sets.
type peeled struct{ element, slot uint32 }

// peel removes one element at a time that has a slot to itself. It fails
// if elements are left with none. A slot that no element sets is free.
func peel(shape *fuseShape, entries []entry) ([]peeled, []bool, bool) {
	// For each slot: how many elements use it, and the XOR of their
	// indexes. With one element left, the XOR is its index.
	count := make([]uint32, shape.slots)
	mix := make([]uint32, shape.slots)
	for i, e := range entries {
		slots, _ := shape.locate(e.hash)
		for _, slot := range slots {
			count[slot]++
			mix[slot] ^= uint32(i)
		}
	}
	var ready []uint32
	for slot, c := range count {
		if c == 1 {
			ready = append(ready, uint32(slot))
		}
	}
	free := make([]bool, shape.slots)
	for i := range free {
		free[i] = true
	}
	order := make([]peeled, 0, len(entries))
	for len(ready) > 0 {
		slot := ready[len(ready)-1]
		ready = ready[:len(ready)-1]
		if count[slot] != 1 {
			continue
		}
		at := mix[slot]
		order = append(order, peeled{at, slot})
		free[slot] = false
		slots, _ := shape.locate(entries[at].hash)
		for _, other := range slots {
			count[other]--
			mix[other] ^= at
			if count[other] == 1 {
				ready = append(ready, other)
			}
		}
	}

	return order, free, len(order) == len(entries)
}

// CheckFuse checks that a filter's size follows from the elements and that
// every one of them matches.
func CheckFuse(hash *[32]byte, elements [][]byte, f *Fuse) bool {
	if f.Counter > MaxCounter {
		return false
	}
	entries, ok := checkDistinct(
		fuseKey(hash, f.Counter), elements, f.N, f.Positions,
	)
	if !ok {
		return false
	}
	shape, ok := shapeFor(f.N)
	if !ok || !shape.fits(f.Table) {
		return false
	}
	for _, e := range entries {
		if !shape.match(f.Table, e.hash) {
			return false
		}
	}
	ended(PhaseFilter)

	return true
}

// Match reports whether an element matches. It fails for a filter whose
// size is wrong for its N.
func (f *Fuse) Match(hash *[32]byte, element []byte) bool {
	shape, ok := shapeFor(f.N)

	return ok && shape.fits(f.Table) && shape.match(
		f.Table, fuseKey(hash, f.Counter).sum(element),
	)
}

// fits checks the table's length. The number of slots is a multiple of
// four, so the slots fill whole bytes.
func (s *fuseShape) fits(table []byte) bool {
	return uint64(len(table)) == uint64(s.slots)*fingerprintBits/8
}

func (s *fuseShape) match(table []byte, hash uint64) bool {
	slots, print := s.locate(hash)

	return print == slotValue(table, slots[0])^
		slotValue(table, slots[1])^slotValue(table, slots[2])
}

// slotValue reads one 20-bit slot. It starts on a byte or half a byte.
func slotValue(table []byte, slot uint32) uint32 {
	at := slot * fingerprintBits / 8
	v := uint32(table[at])<<16 | uint32(table[at+1])<<8 | uint32(table[at+2])
	if slot%2 == 0 {
		return v >> 4
	}

	return v & (1<<fingerprintBits - 1)
}
