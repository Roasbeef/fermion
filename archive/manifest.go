package archive

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/bits"
)

const (
	// Version is the fixed-row archive profile version.
	Version = 1

	// MaxRows bounds the number of committed rows in a snapshot.
	MaxRows = 4096

	hashDomain  = "fermion/archive/v1\x00"
	rowTag      = 1
	nodeTag     = 2
	padTag      = 3
	emptyTag    = 4
	manifestTag = 5
)

// Hash is a raw 32-byte digest. Bitcoin block and transaction hashes use
// their internal wire byte order.
type Hash = [32]byte

// Scope identifies the chain and covered interval. PriorStateRoot and
// HeadersRoot carry caller-selected commitments to the initial state and
// ordered headers. The caller authenticates their meanings and provenance.
type Scope struct {
	GenesisHash    Hash
	StartHeight    uint32
	StopHeight     uint32
	StopHash       Hash
	PriorStateRoot Hash
	HeadersRoot    Hash
}

// Manifest commits the branch scope, profile and shared row address space.
// Directory rows occupy indices [0, DirectoryCount). Event pages follow them.
type Manifest struct {
	Version        uint8
	Scope          Scope
	DirectoryCount uint32
	RowCount       uint32
	RowsRoot       Hash
}

// Root hashes the fixed-width binary manifest. Wallets obtain a trusted
// root independently and decide whether its scope covers the desired chain.
func (m Manifest) Root() Hash {
	var storage [185]byte
	data := append(storage[:0], m.Version)
	data = append(data, m.Scope.GenesisHash[:]...)
	data = binary.BigEndian.AppendUint32(data, m.Scope.StartHeight)
	data = binary.BigEndian.AppendUint32(data, m.Scope.StopHeight)
	data = append(data, m.Scope.StopHash[:]...)
	data = append(data, m.Scope.PriorStateRoot[:]...)
	data = append(data, m.Scope.HeadersRoot[:]...)
	data = binary.BigEndian.AppendUint32(data, RowSize)
	data = binary.BigEndian.AppendUint32(data, EventsPerPage)
	data = binary.BigEndian.AppendUint32(data, m.DirectoryCount)
	data = binary.BigEndian.AppendUint32(data, m.RowCount)
	data = append(data, m.RowsRoot[:]...)
	return digest(manifestTag, data)
}

// ProofDepth is the number of sibling hashes per nonempty snapshot row.
func (m Manifest) ProofDepth() int {
	if m.RowCount == 0 {
		return 0
	}
	return bits.Len32(m.RowCount - 1)
}

// Proof authenticates a physical row index. Siblings start at the leaf level.
type Proof struct {
	Index    uint32
	Siblings []Hash
}

// ProvenRow pairs a fixed-size row with its Merkle proof.
type ProvenRow struct {
	Data  []byte
	Proof Proof
}

func (m Manifest) authenticate(trustedRoot Hash) error {
	if m.Version != Version || m.Scope.StartHeight > m.Scope.StopHeight {
		return fmt.Errorf("%w: unsupported version or invalid scope", ErrManifest)
	}
	if m.RowCount > MaxRows || m.DirectoryCount > m.RowCount/2 {
		return fmt.Errorf("%w: row counts outside profile", ErrManifest)
	}
	if m.DirectoryCount == 0 &&
		(m.RowCount != 0 || m.RowsRoot != digest(emptyTag)) {

		return fmt.Errorf("%w: noncanonical empty snapshot", ErrManifest)
	}
	if m.Root() != trustedRoot {
		return fmt.Errorf("%w: root mismatch", ErrManifest)
	}
	return nil
}

// checkRow expects the caller to have already authenticated the manifest.
func (m Manifest) checkRow(row ProvenRow) error {
	if len(row.Data) != RowSize || row.Proof.Index >= m.RowCount ||
		len(row.Proof.Siblings) != m.ProofDepth() {

		return fmt.Errorf("%w: row or path shape", ErrProof)
	}
	index := row.Proof.Index
	current := leafHash(index, row.Data)
	for _, sibling := range row.Proof.Siblings {
		if index&1 == 0 {
			current = branchHash(current, sibling)
		} else {
			current = branchHash(sibling, current)
		}
		index >>= 1
	}
	if current != m.RowsRoot {
		return fmt.Errorf("%w: row root mismatch", ErrProof)
	}
	return nil
}

func makeTree(image []byte, rowCount uint32, depth int) ([]Hash, Hash) {
	if rowCount == 0 {
		return nil, digest(emptyTag)
	}
	leafBase := uint32(1) << depth
	nodes := make([]Hash, leafBase*2)
	for i := uint32(0); i < leafBase; i++ {
		if i < rowCount {
			start := i * RowSize
			nodes[leafBase+i] = leafHash(i, image[start:start+RowSize])
		} else {
			nodes[leafBase+i] = indexHash(padTag, i, nil)
		}
	}
	for i := leafBase - 1; i > 0; i-- {
		nodes[i] = branchHash(nodes[2*i], nodes[2*i+1])
	}
	return nodes, nodes[1]
}

func leafHash(index uint32, data []byte) Hash {
	return indexHash(rowTag, index, data)
}

func indexHash(tag byte, index uint32, data []byte) Hash {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], index)
	return digest(tag, encoded[:], data)
}

func branchHash(left, right Hash) Hash {
	return digest(nodeTag, left[:], right[:])
}

func digest(tag byte, fields ...[]byte) Hash {
	h := sha256.New()
	h.Write([]byte(hashDomain))
	h.Write([]byte{tag})
	for _, field := range fields {
		h.Write(field)
	}
	return Hash(h.Sum(nil))
}
