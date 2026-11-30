package filterproof

import (
	"bytes"
	"encoding/binary"

	"github.com/roasbeef/fermion/filterproof/directsha"
)

const (
	// HeaderSize is the size of a block header.
	HeaderSize = 80

	// OutpointSize is the size of a serialized outpoint: the txid in wire
	// order, then the output index in little-endian order.
	OutpointSize = 36

	// opReturn marks an output that BIP158 leaves out.
	opReturn = 0x6a

	// minTxSize is the size of the smallest transaction that parses: one
	// input and one output, each with an empty script.
	minTxSize = 4 + 1 + 41 + 1 + 9 + 4
)

// Block is the part of a block that the filters need. Its slices point
// into the serialization it was parsed from.
type Block struct {
	// Hash is the block hash in wire order.
	Hash [32]byte

	// Txids are the transaction IDs in block order.
	Txids [][32]byte

	// Created are the output scripts in block order, with repeats. Empty
	// and OP_RETURN scripts are left out, as in BIP158.
	Created [][]byte

	// Spent are the outpoints of every input except the coinbase's, in
	// block order.
	Spent [][]byte
}

// ParseBlock parses a block serialized without witnesses. It requires the
// transactions to hash to the header's Merkle root, and nothing to follow
// them.
//
// Two rules stop a prover from presenting another list of transactions
// with the same root. No pair of nodes on a level may be equal, which
// rejects a list with repeated transactions at its end. The first
// transaction, and no other, has to be a coinbase. A prover could otherwise
// present a 64-byte inner node as a transaction, or the reverse. Every
// transaction is at one depth, so that would need a coinbase which is also
// a pair of hashes. Its fixed bytes make that infeasible.
func ParseBlock(raw []byte) (*Block, bool) {
	if len(raw) < HeaderSize {
		return nil, false
	}
	r := reader{rest: raw[HeaderSize:]}
	count := r.size()
	// The bound keeps a forged count from reserving memory.
	if r.failed || count == 0 || count > len(r.rest)/minTxSize {
		return nil, false
	}
	// Txids is a view of these nodes, so that the tree can hash them where
	// they are.
	nodes := make([]directsha.Node, count)
	b := &Block{Txids: directsha.Views(nodes)}
	txs := make([][]byte, count)
	for i := range txs {
		before := r.rest
		if !b.parseTx(&r, i == 0) {
			return nil, false
		}
		txs[i] = before[:len(before)-len(r.rest)]
	}
	if len(r.rest) != 0 {
		return nil, false
	}
	ended(PhaseParse)
	for i, tx := range txs {
		directsha.Double(&nodes[i], tx)
	}
	ended(PhaseTxids)
	b.Hash = doubleSHA256(raw[:HeaderSize])
	root, ok := merkleRoot(nodes)
	if !ok || !bytes.Equal(root[:], raw[36:68]) {
		return nil, false
	}
	ended(PhaseMerkle)

	return b, true
}

// parseTx reads one transaction and keeps its elements.
func (b *Block) parseTx(r *reader, first bool) bool {
	r.take(4)
	inputs := r.size()
	if r.failed || inputs == 0 {
		return false
	}
	for i := 0; i < inputs; i++ {
		outpoint := r.take(OutpointSize)
		r.take(r.size())
		r.take(4)
		if r.failed {
			return false
		}
		if isNull(outpoint) != first || (first && inputs != 1) {
			return false
		}
		if !first {
			b.Spent = append(b.Spent, outpoint)
		}
	}
	outputs := r.size()
	if r.failed || outputs == 0 {
		return false
	}
	for i := 0; i < outputs; i++ {
		r.take(8)
		script := r.take(r.size())
		if r.failed {
			return false
		}
		if len(script) > 0 && script[0] != opReturn {
			b.Created = append(b.Created, script)
		}
	}
	r.take(4)

	return !r.failed
}

// isNull reports whether an outpoint is the one a coinbase spends.
func isNull(outpoint []byte) bool {
	for _, c := range outpoint[:32] {
		if c != 0 {
			return false
		}
	}

	return binary.LittleEndian.Uint32(outpoint[32:]) == 0xffffffff
}

// merkleRoot returns the root over the txids. It fails if two nodes that
// form a pair are equal. The last node of an odd level pairs with itself,
// which is allowed.
//
// It does not change the txids. The first level above them goes to a new
// slice, and the others reuse it. A pair is read before its hash is
// written, so the hash can take the place of a pair that is done.
func merkleRoot(level []directsha.Node) ([32]byte, bool) {
	above := make([]directsha.Node, (len(level)+1)/2)
	for len(level) > 1 {
		n := 0
		for ; 2*n+1 < len(level); n++ {
			pair := (*[2]directsha.Node)(level[2*n:])
			if pair[0] == pair[1] {
				return [32]byte{}, false
			}
			directsha.Pair(&above[n], pair)
		}
		if 2*n < len(level) {
			last := [2]directsha.Node{level[2*n], level[2*n]}
			directsha.Pair(&above[n], &last)
			n++
		}
		level = above[:n]
	}

	return directsha.Views(level)[0], true
}

func doubleSHA256(data []byte) [32]byte {
	var out [1]directsha.Node
	directsha.Double(&out[0], data)

	return directsha.Views(out[:])[0]
}

// reader takes fields from a serialization. After it fails it returns
// nothing more.
type reader struct {
	rest   []byte
	failed bool
}

// take returns the next n bytes.
func (r *reader) take(n int) []byte {
	if r.failed || n < 0 || n > len(r.rest) {
		r.failed = true
		return nil
	}
	out := r.rest[:n:n]
	r.rest = r.rest[n:]

	return out
}

// size reads a CompactSize that counts bytes or items still to be read. It
// rejects an encoding that is not the shortest, as Bitcoin does, and a
// count larger than the bytes left. That also keeps the value in an int
// when an int has 32 bits.
func (r *reader) size() int {
	first := r.take(1)
	if r.failed {
		return 0
	}
	var n, least uint64
	switch first[0] {
	case 0xfd:
		if b := r.take(2); b != nil {
			n, least = uint64(binary.LittleEndian.Uint16(b)), 0xfd
		}
	case 0xfe:
		if b := r.take(4); b != nil {
			n, least = uint64(binary.LittleEndian.Uint32(b)), 1<<16
		}
	case 0xff:
		if b := r.take(8); b != nil {
			n, least = binary.LittleEndian.Uint64(b), 1<<32
		}
	default:
		n = uint64(first[0])
	}
	if r.failed || n < least || n > uint64(len(r.rest)) {
		r.failed = true
		return 0
	}

	return int(n)
}
