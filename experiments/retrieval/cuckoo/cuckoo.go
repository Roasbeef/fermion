// Package cuckoo provides the two hashing layouts the retrieval experiment
// uses to turn index retrieval into wallet lookups.
//
// A keyword table places each script key in one of three candidate slots. A
// lookup privately reads all three, so presence or absence takes a fixed
// three reads instead of a binary search over a sorted directory.
//
// A batch layout is the probabilistic batch code of Angel, Chen, Laine and
// Setty (IEEE S&P 2018). The server stores every row in three of B buckets.
// The client assigns each wanted row to a distinct bucket and sends one
// query per bucket, real or dummy. The server then scans three copies of
// the table per batch instead of one copy per query. Bucket membership uses
// affine permutations modulo a prime so a client computes a row's position
// inside a bucket without enumerating the table.
//
// Both layouts are public functions of a seed that the archive manifest
// would commit to. A lookup result is only as complete as the committed
// table is well formed: a key stored outside its candidate slots is
// invisible to an honest client. That is the same construction assumption
// the sorted directory makes about ordering.
package cuckoo

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/big"
	"math/bits"
	"math/rand/v2"
)

const (
	// Choices is the number of candidate slots per key and candidate
	// buckets per row.
	Choices = 3

	// maxKicks bounds one random-walk insertion.
	maxKicks = 500
)

var (
	// ErrFull indicates an insertion that did not converge. The caller
	// retries with another seed or a larger table.
	ErrFull = errors.New("cuckoo: placement failed")

	// ErrParams indicates a zero-size table or batch.
	ErrParams = errors.New("cuckoo: invalid parameters")
)

// Seed selects the public hash functions of a layout.
type Seed [16]byte

// Slots returns a key's candidate slots in a table of the given size.
// Candidates may coincide.
func Slots(seed Seed, slots uint32, key []byte) [Choices]uint32 {
	h := sha256.New()
	h.Write([]byte("fermion/retrieval/cuckoo/v1\x00"))
	h.Write(seed[:])
	h.Write(key)
	sum := h.Sum(nil)

	var out [Choices]uint32
	for i := range out {
		word := binary.BigEndian.Uint64(sum[8*i:])
		out[i] = uint32(word % uint64(slots))
	}

	return out
}

// place runs random-walk cuckoo insertion of n items into the given number
// of cells. It returns, for each cell, the item it holds or -1.
func place(n int, cells uint32, candidates func(int) [Choices]uint32,
	rng *rand.Rand) ([]int32, error) {

	if cells == 0 {
		return nil, ErrParams
	}
	owner := make([]int32, cells)
	for i := range owner {
		owner[i] = -1
	}

	for item := range n {
		current := int32(item)
		placed := false
		for range maxKicks {
			choice := candidates(int(current))
			for _, cell := range choice {
				if owner[cell] == -1 {
					owner[cell] = current
					placed = true
					break
				}
			}
			if placed {
				break
			}

			// Evict a random occupant and reinsert it.
			cell := choice[rng.IntN(Choices)]
			current, owner[cell] = owner[cell], current
		}
		if !placed {
			return nil, ErrFull
		}
	}

	return owner, nil
}

// BuildTable places every key into one of its candidate slots. It returns
// the key index held by each slot, or -1 for an empty slot. Keys must be
// distinct. The walk is deterministic for a given seed and key order.
func BuildTable(seed Seed, slots uint32, keys [][]byte) ([]int32, error) {
	candidates := make([][Choices]uint32, len(keys))
	for i, key := range keys {
		candidates[i] = Slots(seed, slots, key)
	}
	rng := rand.New(rand.NewPCG(
		binary.BigEndian.Uint64(seed[:8]),
		binary.BigEndian.Uint64(seed[8:]),
	))

	return place(len(keys), slots, func(i int) [Choices]uint32 {
		return candidates[i]
	}, rng)
}

// Batch is a public batch layout over a table of Rows rows.
type Batch struct {
	rows    uint32
	buckets uint32
	prime   uint64
	mul     [Choices]uint64
	add     [Choices]uint64
	inv     [Choices]uint64
}

// NewBatch derives a layout with the given number of buckets. The modulus
// is the smallest prime at or above the row count.
func NewBatch(seed Seed, rows, buckets uint32) (*Batch, error) {
	if rows == 0 || buckets == 0 {
		return nil, ErrParams
	}

	prime := new(big.Int).SetUint64(uint64(rows))
	for !prime.ProbablyPrime(20) {
		prime.Add(prime, big.NewInt(1))
	}
	p := prime.Uint64()
	b := &Batch{rows: rows, buckets: buckets, prime: p}

	h := sha256.Sum256(append(
		[]byte("fermion/retrieval/batch/v1\x00"), seed[:]...,
	))
	rng := rand.New(rand.NewPCG(
		binary.BigEndian.Uint64(h[:8]),
		binary.BigEndian.Uint64(h[8:16]),
	))
	for i := range b.mul {
		// A multiplier in [1, p) is invertible modulo the prime.
		b.mul[i] = 1 + rng.Uint64N(p-1)
		b.add[i] = rng.Uint64N(p)
		inverse := new(big.Int).ModInverse(
			new(big.Int).SetUint64(b.mul[i]), prime,
		)
		b.inv[i] = inverse.Uint64()
	}

	return b, nil
}

// Buckets returns the number of buckets, which is also the number of
// queries per batch.
func (b *Batch) Buckets() uint32 { return b.buckets }

// SubRows returns the number of positions each hash function contributes
// to a bucket.
func (b *Batch) SubRows() uint32 {
	return uint32((b.prime + uint64(b.buckets) - 1) / uint64(b.buckets))
}

// BucketRows returns the number of rows in every bucket table.
func (b *Batch) BucketRows() uint32 { return Choices * b.SubRows() }

// mulmod returns a*b modulo m for operands below m.
func mulmod(a, b, m uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	_, rem := bits.Div64(hi, lo, m)

	return rem
}

// Locate returns the bucket and the row within that bucket's table where
// hash function choice stores the given table row.
func (b *Batch) Locate(row uint32, choice int) (bucket, position uint32) {
	v := (mulmod(b.mul[choice], uint64(row), b.prime) + b.add[choice]) %
		b.prime

	return uint32(v % uint64(b.buckets)),
		uint32(choice)*b.SubRows() + uint32(v/uint64(b.buckets))
}

// Source returns the table row stored at a position of a bucket table. The
// second result is false for a padding position that holds an all-zero row.
func (b *Batch) Source(bucket, position uint32) (uint32, bool) {
	choice := position / b.SubRows()
	v := uint64(position%b.SubRows())*uint64(b.buckets) + uint64(bucket)
	if choice >= Choices || v >= b.prime {
		return 0, false
	}

	row := mulmod(b.inv[choice], (v+b.prime-b.add[choice])%b.prime, b.prime)
	if row >= uint64(b.rows) {
		return 0, false
	}

	return uint32(row), true
}

// Assignment maps a bucket to the wanted row it serves and that row's
// position in the bucket table.
type Assignment struct {
	Row      uint32
	Position uint32
}

// Assign gives each wanted row its own bucket. Rows must be distinct. The
// result has one entry per assigned bucket. Every other bucket receives a
// dummy query. A failure depends on the wanted rows, so a deployment needs
// a fixed public policy for it, such as sizing the batch so failure is
// negligible.
func (b *Batch) Assign(rows []uint32, rng *rand.Rand) (
	map[uint32]Assignment, error) {

	owner, err := place(len(rows), b.buckets,
		func(i int) [Choices]uint32 {
			var out [Choices]uint32
			for c := range out {
				out[c], _ = b.Locate(rows[i], c)
			}

			return out
		}, rng,
	)
	if err != nil {
		return nil, err
	}

	out := make(map[uint32]Assignment, len(rows))
	for bucket, item := range owner {
		if item < 0 {
			continue
		}
		row := rows[item]
		for c := range Choices {
			at, position := b.Locate(row, c)
			if at == uint32(bucket) {
				out[at] = Assignment{Row: row, Position: position}
				break
			}
		}
	}

	return out, nil
}
