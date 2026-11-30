package filterproof

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// weakHash has only a few values, so different elements collide. The sort
// and the check have to handle full collisions, which nobody can afford to
// find for a test.
type weakHash struct{ values uint64 }

func (h weakHash) sum(data []byte) uint64 {
	return sipKey{1, 2}.sum(data) % h.values
}

// TestSipHash checks the vector in the SipHash paper.
func TestSipHash(t *testing.T) {
	var key [32]byte
	var data []byte
	for i := range 16 {
		key[i] = byte(i)
	}
	for i := range 15 {
		data = append(data, byte(i))
	}
	if got := blockKey(&key).sum(data); got != 0xa129ca6149be45e5 {
		t.Fatalf("got %x", got)
	}
}

// sample returns count elements drawn from a smaller set, so they repeat.
func sample(rng *rand.Rand, count, distinct int) [][]byte {
	out := make([][]byte, count)
	for i := range out {
		e := binary.BigEndian.AppendUint32(nil, uint32(rng.IntN(distinct)))
		// Vary the length, with the value still telling them apart.
		out[i] = append(e, make([]byte, int(e[3])%5)...)
	}

	return out
}

func countDistinct(elements [][]byte) int {
	seen := map[string]bool{}
	for _, e := range elements {
		seen[string(e)] = true
	}

	return len(seen)
}

// TestDistinct compares the sort and the check with a map, from no
// collisions to every element colliding.
func TestDistinct(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for trial := range 2000 {
		elements := sample(rng, rng.IntN(60), 1+rng.IntN(40))
		key := weakHash{1 + uint64(rng.IntN(50))}
		if trial%3 == 0 {
			key.values = math.MaxUint64
		}
		n, positions := hint(key, elements)
		if n != countDistinct(elements) {
			t.Fatalf("got %d distinct elements", n)
		}
		got, ok := checkDistinct(key, elements, n, positions)
		want := sortDistinct(key, elements, nil)
		if !ok || !slices.Equal(got, want) {
			t.Fatalf("the check gives %v, %v, not %v", got, ok, want)
		}
	}
}

// TestDistinctRejects changes valid hints in each way that would give
// another filter. It uses hashes with and without collisions.
func TestDistinctRejects(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, values := range []uint64{1, 5, math.MaxUint64} {
		t.Run(fmt.Sprint(values), func(t *testing.T) {
			key := weakHash{values}
			elements := sample(rng, 200, 60)
			n, good := hint(key, elements)
			reject := func(what string, n int, positions []uint32) {
				t.Helper()
				if _, ok := checkDistinct(
					key, elements, n, positions,
				); ok {
					t.Errorf("accepted %s", what)
				}
			}
			reject("a count that is too large", n+1, good)
			reject("a count that is too small", n-1, good)
			reject("a negative count", -1, good)
			reject("a count past the elements", len(elements)+1, good)
			reject("a missing position", n, good[1:])
			reject("an extra position", n, append(slices.Clone(good), 0))

			// Moving any one occurrence puts it with another
			// element, or past the end.
			for i := range elements {
				for _, to := range []uint32{
					uint32(n), (good[i] + 1) % uint32(n),
				} {
					bad := slices.Clone(good)
					bad[i] = to
					reject("a moved occurrence", n, bad)
				}
			}

			// Give a repeated element two positions next to each
			// other. Only the comparison of equal hashes can see it.
			last := slices.Max(good)
			for at := uint32(0); at <= last; at++ {
				first := slices.Index(good, at)
				bad := slices.Clone(good)
				split := false
				for i := range bad {
					if good[i] > at || (good[i] == at && i != first) {
						split = split || good[i] == at
						bad[i]++
					}
				}
				if split {
					reject("an element in two places", n+1, bad)
				}
			}

			// Swap neighbors whose hashes differ.
			entries := sortDistinct(key, elements, nil)
			for at := 1; at < n; at++ {
				if entries[at-1].hash == entries[at].hash {
					continue
				}
				bad := slices.Clone(good)
				for i := range bad {
					switch good[i] {
					case uint32(at):
						bad[i]--
					case uint32(at - 1):
						bad[i]++
					}
				}
				reject("positions out of order", n, bad)
			}
		})
	}
}

// TestGCS checks that the hinted build gives the sorted build's bytes.
// The judge module compares those with btcd's.
func TestGCS(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for range 300 {
		hash := [32]byte{byte(rng.Uint32()), byte(rng.Uint32())}
		elements := sample(rng, rng.IntN(400), 1+rng.IntN(300))
		n, positions := GCSHint(&hash, elements)
		got, ok := CheckGCS(&hash, elements, n, positions)
		if !ok || !bytes.Equal(got, BuildGCS(&hash, elements)) {
			t.Fatal("the hinted filter differs from the sorted one")
		}
	}
	if got := BuildGCS(&[32]byte{}, nil); !bytes.Equal(got, []byte{0}) {
		t.Fatalf("the empty filter is %x", got)
	}
}

// TestSegmentStarts checks the integer size rule against the published
// floating-point one.
func TestSegmentStarts(t *testing.T) {
	for i, first := range segmentStarts {
		want := math.Ceil(math.Pow(3.33, float64(i+2)-2.25))
		if float64(first) != want {
			t.Errorf("segment rule %d starts at %d, not %v", i, first, want)
		}
	}
	for n := 1; n <= maxElements; n++ {
		s, ok := shapeFor(n)
		if !ok || s.slots%4 != 0 || s.slots != (s.starts+2)<<s.offsetBits {
			t.Fatalf("bad shape for %d: %+v", n, s)
		}
		factor := 1.125
		if n > 1 {
			factor = max(
				factor, 0.875+0.25*math.Log(1e6)/math.Log(float64(max(n, 4))),
			)
		}
		if float64(s.slots) < math.Floor(float64(n)*factor) {
			t.Fatalf("%d slots for %d elements, under %v", s.slots, n, factor)
		}
	}
	for _, n := range []int{-1, 0, maxElements + 1} {
		if _, ok := shapeFor(n); ok {
			t.Errorf("a shape for %d elements", n)
		}
	}
}

// TestLocate checks that slots differ and stay in the table, and that the
// fingerprint does not depend on them.
func TestLocate(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, n := range []int{1, 2, 3, 100, 7000, maxElements} {
		s, _ := shapeFor(n)
		for range 5000 {
			hash := rng.Uint64()
			slots, print := s.locate(hash)
			if slots[0] >= slots[1] || slots[1] >= slots[2] ||
				slots[2] >= s.slots || print >= 1<<fingerprintBits {

				t.Fatalf("n=%d: slots %v of %d", n, slots, s.slots)
			}
			again, other := s.locate(hash ^ 1<<slotBits)
			if again != slots || other != print^1 {
				t.Fatal("the slots depend on the fingerprint bits")
			}
		}
	}
}

// TestFuse builds filters of many sizes, and checks the filter a client
// would use.
func TestFuse(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	sizes := []int{1, 2, 3, 4, 5, 8, 9, 10, 27, 28, 100, 1000, 4000, 12000}
	for _, size := range sizes {
		hash := [32]byte{byte(size), byte(size >> 8)}
		elements := sample(rng, 2*size, size)
		f, ok := BuildFuse(&hash, elements)
		if !ok || f.N != countDistinct(elements) {
			t.Fatalf("cannot build a filter for %d elements", size)
		}
		if !CheckFuse(&hash, elements, f) {
			t.Fatalf("rejected a filter for %d elements", size)
		}
		for _, e := range elements {
			if !f.Match(&hash, e) {
				t.Fatal("a required element does not match")
			}
		}
	}
	if _, ok := BuildFuse(&[32]byte{}, nil); ok {
		t.Fatal("built a filter with no elements")
	}
}

// TestFuseRejects changes a valid filter in each way the check has to see.
func TestFuseRejects(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	hash := [32]byte{42}
	elements := sample(rng, 600, 400)
	good, ok := BuildFuse(&hash, elements)
	if !ok || !CheckFuse(&hash, elements, good) {
		t.Fatal("rejected a valid filter")
	}
	for name, change := range map[string]func(f *Fuse){
		"counter out of range": func(f *Fuse) { f.Counter = MaxCounter + 1 },
		"another counter":      func(f *Fuse) { f.Counter++ },
		"larger N":             func(f *Fuse) { f.N++ },
		"smaller N":            func(f *Fuse) { f.N-- },
		"short table":          func(f *Fuse) { f.Table = f.Table[1:] },
		"long table":           func(f *Fuse) { f.Table = append(f.Table, 0) },
		"empty table":          func(f *Fuse) { clear(f.Table) },
		"missing hint":         func(f *Fuse) { f.Positions = nil },
	} {
		bad := *good
		bad.Table = bytes.Clone(good.Table)
		change(&bad)
		if CheckFuse(&hash, elements, &bad) {
			t.Errorf("accepted a filter with: %s", name)
		}
	}

	// Change each slot in turn. The check has to fail exactly when an
	// element uses that slot.
	used := map[uint32]bool{}
	shape, _ := shapeFor(good.N)
	for _, e := range elements {
		slots, _ := shape.locate(fuseKey(&hash, good.Counter).sum(e))
		for _, slot := range slots {
			used[slot] = true
		}
	}
	for slot := range shape.slots {
		bad := *good
		bad.Table = bytes.Clone(good.Table)
		bad.Table[slot*fingerprintBits/8+1] ^= 1 << (4 * (1 - slot%2))
		if CheckFuse(&hash, elements, &bad) == used[slot] {
			t.Fatalf("slot %d, used %v: wrong answer", slot, used[slot])
		}
	}

	// A filter for all but one element has the wrong N. One that claims
	// the right N still misses the element.
	missing := elements[0]
	var rest [][]byte
	for _, e := range elements {
		if !bytes.Equal(e, missing) {
			rest = append(rest, e)
		}
	}
	short, ok := BuildFuse(&hash, rest)
	if !ok || CheckFuse(&hash, elements, short) {
		t.Fatal("accepted a filter without one element")
	}
	short.N, short.Positions = hint(fuseKey(&hash, short.Counter), elements)
	if shape, _ := shapeFor(short.N); !shape.fits(short.Table) {
		t.Fatal("the test needs two sets with one table size")
	}
	if CheckFuse(&hash, elements, short) {
		t.Fatal("accepted a table that misses one element")
	}
}

// TestAdversary checks that a filter can pass the check and still match
// chosen targets. This is a weakness of the design, not a feature. The
// sorted filter does not have it.
func TestAdversary(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	hash := [32]byte{7}
	elements := sample(rng, 3000, 1<<30)
	var targets [][]byte
	for i := range 100 {
		targets = append(targets, fmt.Appendf(nil, "target %d", i))
	}
	honest, ok := BuildFuse(&hash, elements)
	if !ok {
		t.Fatal("cannot build an honest filter")
	}
	matches := 0
	for _, target := range targets {
		if honest.Match(&hash, target) {
			matches++
		}
	}
	if matches > 1 {
		t.Fatalf("%d of %d targets match an honest filter", matches, len(targets))
	}
	a := Adversary{
		Fill:    func(uint32) uint32 { return rng.Uint32() },
		Targets: targets,
	}
	f, ok := a.BuildFuse(&hash, elements)
	if !ok || !CheckFuse(&hash, elements, f) {
		t.Fatal("the aimed filter fails the check")
	}
	if f.N != honest.N || len(f.Table) != len(honest.Table) {
		t.Fatal("the aimed filter has another size")
	}
	for _, target := range targets {
		if !f.Match(&hash, target) {
			t.Fatal("a target does not match")
		}
	}

	// More targets than spare slots cannot all match.
	for i := range len(elements) {
		a.Targets = append(a.Targets, fmt.Appendf(nil, "more %d", i))
	}
	if _, ok := a.BuildFuse(&hash, elements); ok {
		t.Fatal("matched more targets than the table has room for")
	}
}
