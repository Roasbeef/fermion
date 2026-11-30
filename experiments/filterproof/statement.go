package filterproof

import "encoding/binary"

// Method is how a statement checks a filter.
type Method uint32

const (
	// Sort builds a Golomb-coded set by sorting.
	Sort Method = iota

	// SortHint builds the same set from a prover's hint.
	SortHint

	// FuseTable checks a prover's fuse filter.
	FuseTable

	numMethods
)

// String names a method.
func (m Method) String() string {
	switch m {
	case Sort:
		return "sort"
	case SortHint:
		return "sort hint"
	case FuseTable:
		return "fuse"
	default:
		return "unknown"
	}
}

// Claim is what a guest proves: this filter is the one for this block. The
// filter's hash is the double SHA-256 of its bytes, as in BIP157.
type Claim struct {
	Kind   Kind
	Method Method

	// Block is the block without witnesses.
	Block []byte

	// Fuse holds the hint. SortHint uses only N and Positions. Sort uses
	// none of it.
	Fuse Fuse
}

// JournalSize is the size of a claim's journal.
const JournalSize = 8 + 1 + 1 + 32 + 32

// journalTag separates these journals from all others here.
const journalTag = "BTCFLTR0"

// Check runs the claim. The journal is the tag, the kind, the method, the
// block hash and the filter hash. A client has to pin the kind and method,
// and has to check that the block is in its chain.
func (c *Claim) Check() ([JournalSize]byte, bool) {
	var journal [JournalSize]byte
	if c.Kind < 0 || c.Kind >= numKinds || c.Method >= numMethods {
		return journal, false
	}
	b, ok := ParseBlock(c.Block)
	if !ok {
		return journal, false
	}
	elements := b.Elements(c.Kind)
	var filter []byte
	switch c.Method {
	case Sort:
		filter = BuildGCS(&b.Hash, elements)
	case SortHint:
		filter, ok = CheckGCS(
			&b.Hash, elements, c.Fuse.N, c.Fuse.Positions,
		)
	case FuseTable:
		ok = CheckFuse(&b.Hash, elements, &c.Fuse)
		filter = c.Fuse.Bytes()
	}
	if !ok {
		return journal, false
	}
	copy(journal[:8], journalTag)
	journal[8], journal[9] = byte(c.Kind), byte(c.Method)
	copy(journal[10:42], b.Hash[:])
	sum := doubleSHA256(filter)
	copy(journal[42:], sum[:])

	return journal, true
}

// Input encodes the claim as the guest reads it.
func (c *Claim) Input() []byte {
	var out []byte
	for _, v := range []int{
		int(c.Kind), int(c.Method), len(c.Block), len(c.Fuse.Positions),
		len(c.Fuse.Table), c.Fuse.N, int(c.Fuse.Counter),
	} {
		out = binary.LittleEndian.AppendUint32(out, uint32(v))
	}
	out = append(out, c.Block...)
	for _, at := range c.Fuse.Positions {
		out = binary.LittleEndian.AppendUint32(out, at)
	}

	return append(out, c.Fuse.Table...)
}

// NewClaim makes a claim as an honest prover would. It fails if the block
// or the method is not valid.
func NewClaim(block []byte, kind Kind, method Method) (Claim, bool) {
	c := Claim{Kind: kind, Method: method, Block: block}
	b, ok := ParseBlock(block)
	if !ok {
		return Claim{}, false
	}
	elements := b.Elements(kind)
	switch method {
	case Sort:
	case SortHint:
		c.Fuse.N, c.Fuse.Positions = GCSHint(&b.Hash, elements)
	case FuseTable:
		f, ok := BuildFuse(&b.Hash, elements)
		if !ok {
			return Claim{}, false
		}
		c.Fuse = *f
	default:
		return Claim{}, false
	}

	return c, true
}

// BadClaims returns changes to a valid claim that a check has to reject,
// by name. The changes do not write to the claim's own slices.
func BadClaims(method Method) map[string]func(*Claim) {
	out := map[string]func(*Claim){
		"a changed transaction": func(c *Claim) {
			c.Block = flipped(c.Block, len(c.Block)-1)
		},
		"another Merkle root": func(c *Claim) {
			c.Block = flipped(c.Block, 36)
		},
		"a missing byte": func(c *Claim) {
			c.Block = c.Block[:len(c.Block)-1]
		},
	}
	if method == Sort {
		return out
	}
	out["a larger N"] = func(c *Claim) { c.Fuse.N++ }
	out["a smaller N"] = func(c *Claim) { c.Fuse.N-- }
	out["a missing position"] = func(c *Claim) {
		c.Fuse.Positions = c.Fuse.Positions[1:]
	}
	out["two elements in one position"] = func(c *Claim) {
		positions := append([]uint32(nil), c.Fuse.Positions...)
		positions[0] = (positions[0] + 1) % uint32(c.Fuse.N)
		c.Fuse.Positions = positions
	}
	out["positions in reverse"] = func(c *Claim) {
		positions := append([]uint32(nil), c.Fuse.Positions...)
		for i := range positions {
			positions[i] = uint32(c.Fuse.N) - 1 - positions[i]
		}
		c.Fuse.Positions = positions
	}
	if method == FuseTable {
		out["an empty table"] = func(c *Claim) {
			c.Fuse.Table = make([]byte, len(c.Fuse.Table))
		}
		out["a short table"] = func(c *Claim) {
			c.Fuse.Table = c.Fuse.Table[:len(c.Fuse.Table)-1]
		}
	}

	return out
}

// flipped returns a copy of data with one bit changed.
func flipped(data []byte, at int) []byte {
	out := append([]byte(nil), data...)
	out[at] ^= 1

	return out
}
