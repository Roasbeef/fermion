package filterproof

import "encoding/binary"

// Kind is a candidate filter. Each one is a set of byte strings without
// tags, as in BIP158. Equal strings count once, wherever they came from.
type Kind int

const (
	// CreatedOnly holds the created scripts and nothing that shows a
	// spend.
	CreatedOnly Kind = iota

	// Outpoints is candidate A. It adds each spent outpoint as the 36
	// bytes that the input holds.
	Outpoints

	// Txids is candidate B. It adds the 32-byte txid of each spent
	// outpoint, in wire order.
	Txids

	// OutsideTxids is candidate C. It is Txids without the transactions
	// of the block itself.
	OutsideTxids

	numKinds
)

// String returns the name the plan uses.
func (k Kind) String() string {
	switch k {
	case CreatedOnly:
		return "created"
	case Outpoints:
		return "A"
	case Txids:
		return "B"
	case OutsideTxids:
		return "C"
	default:
		return "unknown"
	}
}

// Elements lists a candidate's elements in block order, with repeats:
// first the created scripts, then one for each spent outpoint it keeps. It
// returns nothing for an unknown kind.
func (b *Block) Elements(kind Kind) [][]byte {
	if kind < 0 || kind >= numKinds {
		return nil
	}
	out := make([][]byte, 0, len(b.Created)+len(b.Spent))
	out = append(out, b.Created...)
	switch kind {
	case Outpoints:
		out = append(out, b.Spent...)
	case Txids:
		for _, outpoint := range b.Spent {
			out = append(out, outpoint[:32:32])
		}
	case OutsideTxids:
		inside := newTxidSet(b.Txids)
		for _, outpoint := range b.Spent {
			if !inside.has([32]byte(outpoint[:32])) {
				out = append(out, outpoint[:32:32])
			}
		}
	}
	ended(PhaseElements)

	return out
}

// txidSet is a hash table over txids. Its slots hold an index plus one, and
// zero marks an empty slot. A txid's own first bytes pick its slot. Someone
// who grinds txids can slow a lookup down but cannot change its answer.
type txidSet struct {
	txids [][32]byte
	slots []uint32
}

func newTxidSet(txids [][32]byte) *txidSet {
	size := 1
	for size < 2*len(txids) {
		size *= 2
	}
	s := &txidSet{txids: txids, slots: make([]uint32, size)}
	for i := range txids {
		at := s.slot(&txids[i])
		for s.slots[at] != 0 {
			at = (at + 1) & uint32(size-1)
		}
		s.slots[at] = uint32(i + 1)
	}

	return s
}

func (s *txidSet) slot(txid *[32]byte) uint32 {
	return binary.LittleEndian.Uint32(txid[:4]) & uint32(len(s.slots)-1)
}

func (s *txidSet) has(txid [32]byte) bool {
	for at := s.slot(&txid); s.slots[at] != 0; {
		if s.txids[s.slots[at]-1] == txid {
			return true
		}
		at = (at + 1) & uint32(len(s.slots)-1)
	}

	return false
}
