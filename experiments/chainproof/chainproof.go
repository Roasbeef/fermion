// Package chainproof holds the statements a recursive proof of the header
// chain would check, written so the same code runs natively and inside a Go
// zkVM guest. This first statement covers one run of headers that share a
// compact target: they link by previous-block hash, each meets the target,
// and a Merkle root commits to their block hashes in order.
//
// It is a measurement artifact for counting guest cycles. It does not check
// the retarget, median time past, the timestamp ceiling or chainwork, so a
// journal from it is not a header-validity claim. The pinned 16-header
// experiment checks those rules on an early interval.
package chainproof

import "encoding/binary"

const (
	// HeaderSize is the serialized size of a block header.
	HeaderSize = 80

	// EpochBlocks is the number of blocks between retargets.
	EpochBlocks = 2016

	// JournalSize is the size of the public claim: the parent hash, the
	// last block hash, the compact target, the header count and the root.
	JournalSize = 32 + 32 + 4 + 4 + 32
)

// LinkedHashes checks that headers holds len(out) consecutive headers with
// one compact target, each linking to the one before and meeting the target.
// It stores their block hashes in out, in wire order, and returns the target.
func LinkedHashes(headers []byte, out [][32]byte) (uint32, bool) {
	if len(out) == 0 || len(headers) != len(out)*HeaderSize {
		return 0, false
	}
	bits := binary.LittleEndian.Uint32(headers[72:76])
	target, ok := expand(bits)
	if !ok {
		return 0, false
	}
	for i := range out {
		header := headers[i*HeaderSize : (i+1)*HeaderSize]
		if i > 0 && [32]byte(header[4:36]) != out[i-1] {
			return 0, false
		}
		if binary.LittleEndian.Uint32(header[72:76]) != bits {
			return 0, false
		}
		first := sumSHA256(header)
		out[i] = sumSHA256(first[:])
		if !meets(&out[i], &target) {
			return 0, false
		}
	}
	return bits, true
}

// Root folds hashes into a binary Merkle root and overwrites them. A node
// is one SHA-256 of its two children. A level's unpaired last node moves up
// unchanged, so no leaf is ever duplicated.
func Root(hashes [][32]byte) [32]byte {
	var node [64]byte
	for n := len(hashes); n > 1; {
		k := 0
		for i := 0; i < n; i += 2 {
			if i+1 == n {
				hashes[k] = hashes[i]
			} else {
				copy(node[:32], hashes[i][:])
				copy(node[32:], hashes[i+1][:])
				hashes[k] = sumSHA256(node[:])
			}
			k++
		}
		n = k
	}
	return hashes[0]
}

// Journal encodes the public claim for a checked run.
func Journal(parent, last, root [32]byte, bits uint32, count int) [JournalSize]byte {
	var journal [JournalSize]byte
	copy(journal[:32], parent[:])
	copy(journal[32:64], last[:])
	binary.LittleEndian.PutUint32(journal[64:68], bits)
	binary.LittleEndian.PutUint32(journal[68:72], uint32(count))
	copy(journal[72:], root[:])
	return journal
}

// CheckRun verifies a run of headers and returns its journal.
func CheckRun(headers []byte) ([JournalSize]byte, bool) {
	hashes := make([][32]byte, len(headers)/HeaderSize)
	bits, ok := LinkedHashes(headers, hashes)
	if !ok {
		return [JournalSize]byte{}, false
	}
	parent := [32]byte(headers[4:36])
	last := hashes[len(hashes)-1]
	count := len(hashes)
	return Journal(parent, last, Root(hashes), bits, count), true
}

// Open returns the sibling path for the leaf at index, lowest level first.
// A level where the node has no sibling contributes nothing.
func Open(hashes [][32]byte, index int) [][32]byte {
	level := append([][32]byte(nil), hashes...)
	var path [][32]byte
	for n := len(level); n > 1; {
		if sibling := index ^ 1; sibling < n {
			path = append(path, level[sibling])
		}
		k := 0
		for i := 0; i < n; i += 2 {
			if i+1 == n {
				level[k] = level[i]
			} else {
				var node [64]byte
				copy(node[:32], level[i][:])
				copy(node[32:], level[i+1][:])
				level[k] = sumSHA256(node[:])
			}
			k++
		}
		index, n = index/2, k
	}
	return path
}

// VerifyOpening reports whether leaf sits at index among count leaves under
// root. The index and count fix the shape of the path, so a node cannot be
// passed off as a leaf at another depth.
func VerifyOpening(root, leaf [32]byte, index, count int, path [][32]byte) bool {
	if index < 0 || index >= count {
		return false
	}
	var node [64]byte
	for n := count; n > 1; n = (n + 1) / 2 {
		if sibling := index ^ 1; sibling < n {
			if len(path) == 0 {
				return false
			}
			if index&1 == 0 {
				copy(node[:32], leaf[:])
				copy(node[32:], path[0][:])
			} else {
				copy(node[:32], path[0][:])
				copy(node[32:], leaf[:])
			}
			leaf = sumSHA256(node[:])
			path = path[1:]
		}
		index /= 2
	}
	return len(path) == 0 && leaf == root
}

// expand decodes a compact target into 32 big-endian bytes. It rejects the
// encodings consensus rejects: a set sign bit, a zero mantissa and a size
// that overflows 256 bits. It also rejects a size below three bytes, which
// consensus would accept and mainnet has never used.
func expand(bits uint32) ([32]byte, bool) {
	var target [32]byte
	size := int(bits >> 24)
	mantissa := bits & 0x007fffff
	if bits&0x00800000 != 0 || mantissa == 0 || size < 3 || size > 32 {
		return target, false
	}
	target[32-size] = byte(mantissa >> 16)
	target[32-size+1] = byte(mantissa >> 8)
	target[32-size+2] = byte(mantissa)
	return target, true
}

// meets reports whether a block hash in wire order is at most the target.
func meets(hash, target *[32]byte) bool {
	for i := range target {
		b := hash[31-i]
		if b != target[i] {
			return b < target[i]
		}
	}
	return true
}
