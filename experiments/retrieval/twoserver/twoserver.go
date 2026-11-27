// Package twoserver answers XOR-selector queries over a table of fixed-size
// rows and returns the Merkle path for the selected row from the same
// selector.
//
// The reference in package pir/xor appends each row's sibling hashes to the
// row, so a table of 256-byte rows under a 30-level tree stores and scans
// about 1.2 KiB per row. Here the replica keeps the rows and the hash tree
// separately. It folds the selector once per level, so the bit for a node is
// the XOR of the bits beneath it, and XORs the sibling of every selected
// node. The two replicas' shares combine to the row and its path. The extra
// scan is 64 bytes per row regardless of depth.
//
// Privacy is that of the selector: each replica sees one share and learns
// nothing about the index unless the two collude. A replica that answers
// incorrectly makes verification fail. It can learn whether a client reacts
// to that failure, as with any unauthenticated-transport PIR. This is a
// measurement artifact and has not been reviewed for side channels.
package twoserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math/bits"
	"sync"
)

const (
	// HashSize is the size of one tree node.
	HashSize = sha256.Size

	// MaxRowSize bounds a single row at 64 KiB.
	MaxRowSize = 64 << 10

	// MaxRows bounds the selector at 128 MiB.
	MaxRows = 1 << 30
)

var (
	// ErrShape indicates invalid table dimensions.
	ErrShape = errors.New("twoserver: invalid table shape")

	// ErrSelector indicates a selector of the wrong length or with
	// nonzero unused bits.
	ErrSelector = errors.New("twoserver: invalid selector")

	// ErrShare indicates answer shares that do not match each other.
	ErrShare = errors.New("twoserver: mismatched answer shares")

	// ErrProof indicates a row that does not verify under the root.
	ErrProof = errors.New("twoserver: row does not match the root")
)

// Hash is one Merkle tree node.
type Hash [HashSize]byte

const (
	leafTag = 0
	nodeTag = 1
)

var domainTag = []byte("fermion/retrieval/table/v1\x00")

// leafHash commits a row to its physical index. The index is a big-endian
// uint32.
func leafHash(index uint32, row []byte) Hash {
	h := sha256.New()
	h.Write(domainTag)
	h.Write([]byte{leafTag})
	h.Write(binary.BigEndian.AppendUint32(nil, index))
	h.Write(row)

	var out Hash
	h.Sum(out[:0])

	return out
}

func nodeHash(left, right []byte) Hash {
	h := sha256.New()
	h.Write(domainTag)
	h.Write([]byte{nodeTag})
	h.Write(left)
	h.Write(right)

	var out Hash
	h.Sum(out[:0])

	return out
}

// Table is one replica's immutable rows and hash tree. Answer calls may run
// concurrently.
type Table struct {
	rows    uint32
	rowSize int
	data    []byte

	// levels[0] holds one hash per leaf, rounded up to a power of two.
	// Each further level halves the count. The last level is the root.
	levels [][]byte
}

// NewTable builds the hash tree over a row-major image. The table retains
// the caller's slice without copying, so the caller must not modify it.
// Leaves beyond the last row commit to an all-zero row at their index.
func NewTable(rowSize int, data []byte) (*Table, error) {
	if rowSize <= 0 || rowSize > MaxRowSize || len(data) == 0 ||
		len(data)%rowSize != 0 || len(data)/rowSize > MaxRows {

		return nil, ErrShape
	}

	rows := uint32(len(data) / rowSize)
	leaves := 1 << bits.Len32(rows-1)
	t := &Table{rows: rows, rowSize: rowSize, data: data}

	level := make([]byte, leaves*HashSize)
	zero := make([]byte, rowSize)
	parallel(leaves, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			row := zero
			if uint32(i) < rows {
				row = data[i*rowSize : (i+1)*rowSize]
			}
			h := leafHash(uint32(i), row)
			copy(level[i*HashSize:], h[:])
		}
	})
	t.levels = append(t.levels, level)

	for n := leaves / 2; n >= 1; n /= 2 {
		next := make([]byte, n*HashSize)
		prev := level
		parallel(n, func(lo, hi int) {
			for i := lo; i < hi; i++ {
				h := nodeHash(
					prev[2*i*HashSize:(2*i+1)*HashSize],
					prev[(2*i+1)*HashSize:(2*i+2)*HashSize],
				)
				copy(next[i*HashSize:], h[:])
			}
		})
		t.levels = append(t.levels, next)
		level = next
	}

	return t, nil
}

// parallel splits [0, n) across the available processors.
func parallel(n int, work func(lo, hi int)) {
	const workers = 8
	if n < 1<<12 {
		work(0, n)
		return
	}

	var wg sync.WaitGroup
	for w := range workers {
		lo, hi := n*w/workers, n*(w+1)/workers
		wg.Go(func() { work(lo, hi) })
	}
	wg.Wait()
}

// Rows returns the number of logical rows.
func (t *Table) Rows() uint32 { return t.rows }

// RowSize returns the size of each row in bytes.
func (t *Table) RowSize() int { return t.rowSize }

// Depth returns the number of sibling hashes in a path.
func (t *Table) Depth() int { return len(t.levels) - 1 }

// Root returns the commitment a client must obtain independently.
func (t *Table) Root() Hash {
	return Hash(t.levels[len(t.levels)-1])
}

// ScanBytes returns the bytes of row and tree storage one Answer call may
// read: every row and every node below the root.
func (t *Table) ScanBytes() uint64 {
	total := uint64(len(t.data))
	for _, level := range t.levels[:len(t.levels)-1] {
		total += uint64(len(level))
	}

	return total
}

// Share is one replica's answer: the XOR of the selected rows and, for
// each level from the leaves upward, the XOR of the selected nodes'
// siblings.
type Share struct {
	Row      []byte
	Siblings []Hash
}

// Size returns the share's payload size in bytes.
func (s Share) Size() int {
	return len(s.Row) + len(s.Siblings)*HashSize
}

// foldByte maps eight selector bits to the four bits of the next level.
var foldByte = func() (table [256]byte) {
	for b := range table {
		x := byte(b) ^ byte(b)>>1
		table[b] = x&1 | x>>1&2 | x>>2&4 | x>>3&8
	}

	return table
}()

// fold halves a selector. Bit j of the result is the XOR of bits 2j and
// 2j+1 of the input.
func fold(selector []byte) []byte {
	out := make([]byte, (len(selector)+1)/2)
	for i := range out {
		out[i] = foldByte[selector[2*i]]
		if 2*i+1 < len(selector) {
			out[i] |= foldByte[selector[2*i+1]] << 4
		}
	}

	return out
}

// Answer computes one share. The selector holds one bit per logical row,
// low bit first, and the unused high bits of its last byte must be zero.
// Selected rows and tree nodes are read in index order. The work depends on
// the selector, which the replica already knows.
func (t *Table) Answer(selector []byte) (Share, error) {
	if len(selector) != int((uint64(t.rows)+7)/8) {
		return Share{}, ErrSelector
	}
	if used := t.rows % 8; used != 0 &&
		selector[len(selector)-1]>>used != 0 {

		return Share{}, ErrSelector
	}

	share := Share{
		Row:      make([]byte, t.rowSize),
		Siblings: make([]Hash, t.Depth()),
	}
	forEachBit(selector, func(i int) {
		subtle.XORBytes(
			share.Row, share.Row,
			t.data[i*t.rowSize:(i+1)*t.rowSize],
		)
	})

	// Pad the leaf selector to the tree width before folding.
	level := make([]byte, max(len(t.levels[0])/HashSize/8, 1))
	copy(level, selector)
	for depth := range t.Depth() {
		nodes := t.levels[depth]
		acc := share.Siblings[depth][:]
		forEachBit(level, func(i int) {
			sibling := i ^ 1
			subtle.XORBytes(
				acc, acc,
				nodes[sibling*HashSize:(sibling+1)*HashSize],
			)
		})
		level = fold(level)
	}

	return share, nil
}

// forEachBit calls visit with the index of every set bit in ascending
// order.
func forEachBit(selector []byte, visit func(int)) {
	i := 0
	for ; i+8 <= len(selector); i += 8 {
		word := binary.LittleEndian.Uint64(selector[i:])
		for word != 0 {
			visit(i*8 + bits.TrailingZeros64(word))
			word &= word - 1
		}
	}
	for ; i < len(selector); i++ {
		for b := selector[i]; b != 0; b &= b - 1 {
			visit(i*8 + bits.TrailingZeros8(b))
		}
	}
}

// Path returns the sibling hashes for a row, from the leaves upward. It is
// the clear-text equivalent of the siblings an Answer share carries.
func (t *Table) Path(index uint32) ([]Hash, error) {
	if index >= t.rows {
		return nil, ErrShape
	}

	path := make([]Hash, t.Depth())
	for depth := range path {
		sibling := int(index>>depth) ^ 1
		path[depth] = Hash(t.levels[depth][sibling*HashSize:])
	}

	return path, nil
}

// Verify checks a row and its path under the independently accepted root.
func Verify(root Hash, index uint32, row []byte, path []Hash) error {
	if len(row) == 0 || len(path) > 32 {
		return ErrShare
	}
	if len(path) < 32 && index>>len(path) != 0 {
		return ErrProof
	}

	node := leafHash(index, row)
	for depth, sibling := range path {
		if index>>depth&1 == 0 {
			node = nodeHash(node[:], sibling[:])
		} else {
			node = nodeHash(sibling[:], node[:])
		}
	}
	if node != root {
		return ErrProof
	}

	return nil
}

// Open combines the two replicas' shares and verifies the result under
// the independently accepted root. It returns the row at index.
func Open(root Hash, index uint32, a, b Share) ([]byte, error) {
	if len(a.Row) != len(b.Row) || len(a.Siblings) != len(b.Siblings) ||
		len(a.Row) == 0 {

		return nil, ErrShare
	}

	row := make([]byte, len(a.Row))
	subtle.XORBytes(row, a.Row, b.Row)
	path := make([]Hash, len(a.Siblings))
	for depth := range path {
		subtle.XORBytes(
			path[depth][:], a.Siblings[depth][:],
			b.Siblings[depth][:],
		)
	}
	if err := Verify(root, index, row, path); err != nil {
		return nil, err
	}

	return row, nil
}
