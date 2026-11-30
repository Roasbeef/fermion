//go:build !tinygo.zkvm

package hashbench

import (
	"crypto/sha256"
	"encoding/binary"
)

func sumSHA256(data []byte) [32]byte { return sha256.Sum256(data) }

// shaState is the key block. The guest keeps the state after hashing it.
type shaState [64]byte

// newSHAState makes a key block: the block hash, then 32 zero bytes.
func newSHAState(hash *[32]byte) (s shaState) {
	copy(s[:], hash[:])

	return s
}

// sum is the first 64 bits of the SHA-256 of the key block and the data.
func (s *shaState) sum(data []byte) uint64 {
	sum := sha256.Sum256(append(s[:len(s):len(s)], data...))

	return binary.LittleEndian.Uint64(sum[:8])
}

func poseidon2Words(in []uint32) (uint32, uint32) {
	out := absorbWords(in)

	return out[0], out[1]
}
