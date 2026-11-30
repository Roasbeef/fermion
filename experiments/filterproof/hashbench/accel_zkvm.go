//go:build tinygo.zkvm

package hashbench

import (
	"encoding/binary"
	"math/bits"
	"unsafe"

	"github.com/roasbeef/go-zkvm/accel/sha256"
)

// go-zkvm does not wrap these calls for this use. They are declared
// without cgo, as in its sha256 package, so that pointers passed to them do
// not escape.
//
//go:linkname sysShaBuffer sys_sha_buffer
//go:noescape
func sysShaBuffer(outState, inState *uint32, buf unsafe.Pointer, count uint32)

// sysPoseidon2 hashes count blocks of eight words when no flag is set. A
// nil state starts the other cells at zero.
//
//go:linkname sysPoseidon2 sys_poseidon2
//go:noescape
func sysPoseidon2(state *uint32, in unsafe.Pointer, out *uint32, count uint32)

func sumSHA256(data []byte) [32]byte { return sha256.Sum256(data) }

// shaState is the SHA-256 state after the key block, in the accelerator's
// byte order.
type shaState [8]uint32

// These are shared, because the guest is single-threaded and its
// allocator never frees.
var (
	shaBlock    [16]uint32
	shaOut      [8]uint32
	poseidonOut [8]uint32
)

func newSHAState(hash *[32]byte) (s shaState) {
	in := [8]uint32{
		0x67e6096a, 0x85ae67bb, 0x72f36e3c, 0x3af54fa5,
		0x7f520e51, 0x8c68059b, 0xabd9831f, 0x19cde05b,
	}
	clear(shaBlock[:])
	for i := 0; i < 8; i++ {
		shaBlock[i] = binary.LittleEndian.Uint32(hash[4*i:])
	}
	sysShaBuffer(&shaOut[0], &in[0], unsafe.Pointer(&shaBlock[0]), 1)
	copy(s[:], shaOut[:])

	return s
}

func (s *shaState) sum(data []byte) uint64 {
	size := uint32(64+len(data)) * 8
	in := &s[0]
	for len(data) >= 64 {
		for i := range shaBlock {
			shaBlock[i] = binary.LittleEndian.Uint32(data[4*i:])
		}
		sysShaBuffer(&shaOut[0], in, unsafe.Pointer(&shaBlock[0]), 1)
		in, data = &shaOut[0], data[64:]
	}
	n := 0
	for ; len(data) >= 4; data = data[4:] {
		shaBlock[n] = binary.LittleEndian.Uint32(data)
		n++
	}
	last := uint32(0x80) << (8 * uint(len(data)))
	for i, c := range data {
		last |= uint32(c) << (8 * uint(i))
	}
	shaBlock[n] = last
	n++
	if n > 14 {
		for ; n < 16; n++ {
			shaBlock[n] = 0
		}
		sysShaBuffer(&shaOut[0], in, unsafe.Pointer(&shaBlock[0]), 1)
		in, n = &shaOut[0], 0
	}
	for ; n < 15; n++ {
		shaBlock[n] = 0
	}
	shaBlock[15] = bits.ReverseBytes32(size)
	sysShaBuffer(&shaOut[0], in, unsafe.Pointer(&shaBlock[0]), 1)

	return uint64(shaOut[1])<<32 | uint64(shaOut[0])
}

func poseidon2Words(in []uint32) (uint32, uint32) {
	sysPoseidon2(
		nil, unsafe.Pointer(&in[0]), &poseidonOut[0],
		uint32(len(in)/poseidonBlock),
	)

	return poseidonOut[0], poseidonOut[1]
}
