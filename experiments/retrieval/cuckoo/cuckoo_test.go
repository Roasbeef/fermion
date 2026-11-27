package cuckoo

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

func testKeys(n int) [][]byte {
	keys := make([][]byte, n)
	for i := range keys {
		keys[i] = binary.BigEndian.AppendUint64([]byte("key"), uint64(i))
	}

	return keys
}

// TestBuildTable places keys at a 0.8 load factor and finds each one in a
// candidate slot.
func TestBuildTable(t *testing.T) {
	const slots = 12_500
	keys := testKeys(10_000)
	seed := Seed{1}
	owner, err := BuildTable(seed, slots, keys)
	if err != nil {
		t.Fatal(err)
	}

	seen := make([]bool, len(keys))
	for slot, key := range owner {
		if key < 0 {
			continue
		}
		if seen[key] {
			t.Fatalf("key %d placed twice", key)
		}
		seen[key] = true
		candidates := Slots(seed, slots, keys[key])
		if !slices.Contains(candidates[:], uint32(slot)) {
			t.Fatalf("key %d outside its candidates", key)
		}
	}
	if slices.Contains(seen, false) {
		t.Fatal("a key is missing")
	}

	again, err := BuildTable(seed, slots, keys)
	if err != nil || !slices.Equal(owner, again) {
		t.Fatal("placement is not deterministic")
	}
	if _, err := BuildTable(seed, 9_000, keys); !errors.Is(err, ErrFull) {
		t.Fatal("placed more keys than slots")
	}
}

// TestBatchLayoutIsABijection checks that every row appears exactly once
// per hash function and that Source inverts Locate.
func TestBatchLayoutIsABijection(t *testing.T) {
	for _, shape := range [][2]uint32{
		{1, 1}, {10, 3}, {1000, 64}, {4099, 185}, {5000, 7},
	} {
		batch, err := NewBatch(Seed{2}, shape[0], shape[1])
		if err != nil {
			t.Fatal(err)
		}
		seen := make(map[[2]uint32]uint32)
		for row := range shape[0] {
			for c := range Choices {
				bucket, position := batch.Locate(row, c)
				if bucket >= batch.Buckets() ||
					position >= batch.BucketRows() {

					t.Fatalf("%v: out of range", shape)
				}
				at := [2]uint32{bucket, position}
				if _, dup := seen[at]; dup {
					t.Fatalf("%v: position reused", shape)
				}
				seen[at] = row
				got, ok := batch.Source(bucket, position)
				if !ok || got != row {
					t.Fatalf("%v: source mismatch", shape)
				}
			}
		}

		// Every other position is padding.
		for bucket := range batch.Buckets() {
			for position := range batch.BucketRows() {
				at := [2]uint32{bucket, position}
				_, real := seen[at]
				_, ok := batch.Source(bucket, position)
				if ok != real {
					t.Fatalf("%v: padding mismatch", shape)
				}
			}
		}
	}
}

// TestAssign gives every wanted row a distinct bucket that stores it.
func TestAssign(t *testing.T) {
	const rows = 1 << 20
	rng := rand.New(rand.NewPCG(3, 4))
	for _, wanted := range []int{1, 3, 123, 603, 3003} {
		buckets := uint32(wanted*3/2 + 1)
		batch, err := NewBatch(Seed{5}, rows, buckets)
		if err != nil {
			t.Fatal(err)
		}
		want := make([]uint32, 0, wanted)
		for len(want) < wanted {
			row := rng.Uint32N(rows)
			if !slices.Contains(want, row) {
				want = append(want, row)
			}
		}
		assigned, err := batch.Assign(want, rng)
		if err != nil {
			t.Fatalf("%d rows: %v", wanted, err)
		}
		if len(assigned) != wanted {
			t.Fatalf("%d rows: %d assigned", wanted, len(assigned))
		}
		for bucket, a := range assigned {
			got, ok := batch.Source(bucket, a.Position)
			if !ok || got != a.Row || !slices.Contains(want, a.Row) {
				t.Fatalf("%d rows: bad assignment", wanted)
			}
		}
	}
}

// TestAssignFailureRate reports how often a 1.5x batch fails for a small
// wallet. The bound is loose. The measured rate is logged.
func TestAssignFailureRate(t *testing.T) {
	const rows, wanted, trials = 1 << 20, 123, 2000
	rng := rand.New(rand.NewPCG(6, 7))
	for _, factor := range []float64{1.5, 2} {
		batch, err := NewBatch(Seed{8}, rows, uint32(wanted*factor))
		if err != nil {
			t.Fatal(err)
		}
		failures := 0
		for range trials {
			want := make(map[uint32]struct{}, wanted)
			for len(want) < wanted {
				want[rng.Uint32N(rows)] = struct{}{}
			}
			list := make([]uint32, 0, wanted)
			for row := range want {
				list = append(list, row)
			}
			slices.Sort(list)
			if _, err := batch.Assign(list, rng); err != nil {
				failures++
			}
		}
		t.Logf("%.1fx buckets: %d of %d assignments failed",
			factor, failures, trials)
		if failures > trials/20 {
			t.Fatalf("%.1fx buckets: %d failures", factor, failures)
		}
	}
}
