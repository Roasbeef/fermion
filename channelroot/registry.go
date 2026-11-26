package channelroot

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/btcsuite/btcd/wire/v2"
)

const (
	entrySize       = 32 + 4 + 8 + 8 + 2*keySize + 32
	proofPrefixSize = 1 + 4 + entrySize
)

type Manifest struct {
	Scope    Scope
	Count    uint32
	TreeRoot Hash
}

// Root binds the registry to the selected Bitcoin tip, UTXO state and corpus.
func (m Manifest) Root() Hash {
	checkpoint := m.Scope.Checkpoint.Commitment()
	var count [4]byte
	binary.BigEndian.PutUint32(count[:], m.Count)
	return hash(6, checkpoint[:], m.Scope.CorpusRoot[:], count[:], m.TreeRoot[:])
}

// Registry owns a canonical outpoint-sorted tree. Its zero value has no entries.
type Registry struct {
	manifest Manifest
	entries  []Entry
	nodes    []Hash
}

func newRegistry(scope Scope, entries []Entry) *Registry {
	reg := &Registry{manifest: Manifest{Scope: scope, Count: uint32(len(entries))}, entries: entries}
	if len(entries) == 0 {
		reg.manifest.TreeRoot = hash(5)
		return reg
	}
	width := 1 << bits.Len(uint(len(entries)-1))
	reg.nodes = make([]Hash, width*2)
	for i := range width {
		if i < len(entries) {
			reg.nodes[width+i] = leaf(uint32(i), entries[i])
			continue
		}
		var index [4]byte
		binary.BigEndian.PutUint32(index[:], uint32(i))
		reg.nodes[width+i] = hash(4, index[:])
	}
	for i := width - 1; i > 0; i-- {
		reg.nodes[i] = branch(reg.nodes[2*i], reg.nodes[2*i+1])
	}
	reg.manifest.TreeRoot = reg.nodes[1]
	return reg
}

func (r *Registry) Manifest() Manifest { return r.manifest }

// Membership is an opening for one leaf. Siblings run from leaf to root.
type Membership struct {
	Entry    Entry
	Index    uint32
	Siblings []Hash
}

// Prove opens the requested outpoint. A miss is local and proves no absence.
func (r *Registry) Prove(outpoint wire.OutPoint) (Membership, bool) {
	index, ok := slices.BinarySearchFunc(r.entries, outpoint, func(e Entry, key wire.OutPoint) int {
		return compareOutpoints(e.OutPoint, key)
	})
	if !ok {
		return Membership{}, false
	}
	proof := Membership{Entry: r.entries[index], Index: uint32(index)}
	for i := len(r.nodes)/2 + index; i > 1; i /= 2 {
		proof.Siblings = append(proof.Siblings, r.nodes[i^1])
	}
	return proof, true
}

// Verify checks the requested outpoint under an independent manifest root
// for a previously accepted scope and corpus policy.
func Verify(manifest Manifest, trustedRoot Hash, outpoint wire.OutPoint, proof Membership) (Entry, error) {
	if !manifest.Scope.valid() || manifest.Count == 0 || manifest.Count > MaxAnnouncements ||
		proof.Index >= manifest.Count || len(proof.Siblings) != bits.Len32(manifest.Count-1) ||
		proof.Entry.OutPoint != outpoint || manifest.Root() != trustedRoot {

		return Entry{}, ErrProof
	}
	index := proof.Index
	node := leaf(index, proof.Entry)
	for _, sibling := range proof.Siblings {
		if index&1 == 0 {
			node = branch(node, sibling)
		} else {
			node = branch(sibling, node)
		}
		index /= 2
	}
	if node != manifest.TreeRoot {
		return Entry{}, ErrProof
	}
	return proof.Entry, nil
}

func (p Membership) MarshalBinary() ([]byte, error) {
	if p.Index >= MaxAnnouncements || len(p.Siblings) > bits.Len32(MaxAnnouncements-1) {
		return nil, ErrProof
	}
	result := make([]byte, 0, proofPrefixSize+len(p.Siblings)*32)
	result = append(result, 1)
	result = binary.BigEndian.AppendUint32(result, p.Index)
	entry := encodeEntry(p.Entry)
	result = append(result, entry[:]...)
	for _, sibling := range p.Siblings {
		result = append(result, sibling[:]...)
	}
	return result, nil
}

// ParseMembership bounds the binary proof before allocating its sibling path.
func ParseMembership(raw []byte) (Membership, error) {
	if len(raw) < proofPrefixSize || len(raw) > proofPrefixSize+32*bits.Len32(MaxAnnouncements-1) ||
		(len(raw)-proofPrefixSize)%32 != 0 || raw[0] != 1 {

		return Membership{}, ErrProof
	}
	var proof Membership
	proof.Index = binary.BigEndian.Uint32(raw[1:5])
	if proof.Index >= MaxAnnouncements {
		return Membership{}, ErrProof
	}
	entry := raw[5:proofPrefixSize]
	copy(proof.Entry.OutPoint.Hash[:], entry[:32])
	proof.Entry.OutPoint.Index = binary.BigEndian.Uint32(entry[32:36])
	proof.Entry.SCID = binary.BigEndian.Uint64(entry[36:44])
	proof.Entry.Value = binary.BigEndian.Uint64(entry[44:52])
	copy(proof.Entry.NodeIDs[0][:], entry[52:85])
	copy(proof.Entry.NodeIDs[1][:], entry[85:118])
	copy(proof.Entry.Announcement[:], entry[118:150])
	siblings := raw[proofPrefixSize:]
	proof.Siblings = make([]Hash, len(siblings)/32)
	for i := range proof.Siblings {
		copy(proof.Siblings[i][:], siblings[i*32:(i+1)*32])
	}
	return proof, nil
}

func compareOutpoints(a, b wire.OutPoint) int {
	if order := bytes.Compare(a.Hash[:], b.Hash[:]); order != 0 {
		return order
	}
	return cmp.Compare(a.Index, b.Index)
}

func encodeEntry(entry Entry) [entrySize]byte {
	var raw [entrySize]byte
	copy(raw[:32], entry.OutPoint.Hash[:])
	binary.BigEndian.PutUint32(raw[32:36], entry.OutPoint.Index)
	binary.BigEndian.PutUint64(raw[36:44], entry.SCID)
	binary.BigEndian.PutUint64(raw[44:52], entry.Value)
	copy(raw[52:85], entry.NodeIDs[0][:])
	copy(raw[85:118], entry.NodeIDs[1][:])
	copy(raw[118:], entry.Announcement[:])
	return raw
}

func leaf(index uint32, entry Entry) Hash {
	var position [4]byte
	binary.BigEndian.PutUint32(position[:], index)
	data := encodeEntry(entry)
	return hash(2, position[:], data[:])
}

func branch(left, right Hash) Hash { return hash(3, left[:], right[:]) }

func hash(tag byte, values ...[]byte) Hash {
	h := sha256.New()
	h.Write([]byte("fermion/channel-root/v1\x00"))
	h.Write([]byte{tag})
	for _, value := range values {
		h.Write(value)
	}
	return Hash(h.Sum(nil))
}
