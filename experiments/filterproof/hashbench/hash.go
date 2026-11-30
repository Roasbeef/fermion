// Package hashbench counts what keyed hashes of filter elements cost in a
// zkVM guest. It is a measurement artifact. No filter uses these hashes,
// and it makes no security claim about any of them.
//
// Each function takes the bytes of one element and returns up to 64 bits.
// The key comes from the block hash, so it is public. The SipHash paper
// leaves known keys out of its security goals.
//
//   - SipHash-2-4 is what BIP158 uses. SipHash-1-3 has fewer rounds.
//   - HalfSipHash-2-4 uses 32-bit words, a 64-bit key and a 64-bit output.
//   - SHA-256 is tried through go-zkvm's package and through the
//     accelerator alone, with the key in a first block that is hashed once.
//   - Poseidon2 is RISC Zero's, over the BabyBear field with 24 cells, 8
//     full rounds and 21 partial rounds.
//   - Multilinear hashing is modeled on Lemire and Kaser, "Strongly
//     universal string hashing is fast". Its proof was not read. It is not
//     a cryptographic hash. Two 32-bit lanes with their own keys make up the
//     output.
package hashbench

import (
	"encoding/binary"
	"math/bits"
)

// Method names a way to hash an element.
type Method int

const (
	// Nothing reads each element's length. It measures the loop.
	Nothing Method = iota
	SipHash24
	SipHash13
	HalfSipHash24
	SHA256Package
	SHA256Direct
	Poseidon2
	Multilinear

	NumMethods
)

var names = [NumMethods]string{
	"nothing", "siphash-2-4", "siphash-1-3", "halfsiphash-2-4-64",
	"sha256 package", "sha256 direct", "poseidon2", "multilinear 2x32",
}

func (m Method) String() string { return names[m] }

// linearWords is how many 32-bit words multilinear hashing takes. They
// hold an outpoint or any standard single-key script. A longer element
// goes to SHA-256.
const linearWords = 10

// Keys holds every method's key for one block.
type Keys struct {
	k0, k1   uint64
	half     [2]uint32
	prefix   [16]byte
	midstate shaState
	poseidon [4]uint32
	// Each lane has one key for each word, one for the length and one to
	// add.
	linear [2][linearWords + 2]uint64
}

// NewKeys derives the keys from the block hash in wire order.
func NewKeys(hash *[32]byte) *Keys {
	k := &Keys{
		k0: binary.LittleEndian.Uint64(hash[:8]),
		k1: binary.LittleEndian.Uint64(hash[8:16]),
	}
	copy(k.prefix[:], hash[:16])
	for i := range k.half {
		k.half[i] = binary.LittleEndian.Uint32(hash[4*i:])
	}
	for i := range k.poseidon {
		k.poseidon[i] = binary.LittleEndian.Uint32(hash[4*i:])
	}
	k.midstate = newSHAState(hash)
	var seed [33]byte
	copy(seed[:], hash[:])
	for lane := range k.linear {
		for i := range k.linear[lane] {
			seed[32] = byte(lane*len(k.linear[lane]) + i)
			sum := sumSHA256(seed[:])
			k.linear[lane][i] = binary.LittleEndian.Uint64(sum[:8])
		}
	}

	return k
}

// Sum hashes every element with one method and adds up the results, so the
// compiler has to compute each one. The sum also shows that a guest and a
// native run agree.
func (k *Keys) Sum(m Method, elements [][]byte) uint64 {
	var total uint64
	switch m {
	case Nothing:
		for _, e := range elements {
			total += uint64(len(e))
		}
	case SipHash24:
		for _, e := range elements {
			total += k.sip24(e)
		}
	case SipHash13:
		for _, e := range elements {
			total += k.sip13(e)
		}
	case HalfSipHash24:
		for _, e := range elements {
			total += k.halfSip24(e)
		}
	case SHA256Package:
		for _, e := range elements {
			total += k.shaPackage(e)
		}
	case SHA256Direct:
		for _, e := range elements {
			total += k.midstate.sum(e)
		}
	case Poseidon2:
		for _, e := range elements {
			total += k.poseidon2(e)
		}
	case Multilinear:
		for _, e := range elements {
			total += k.multilinear(e)
		}
	}

	return total
}

func (k *Keys) sip24(data []byte) uint64 {
	v0 := k.k0 ^ 0x736f6d6570736575
	v1 := k.k1 ^ 0x646f72616e646f6d
	v2 := k.k0 ^ 0x6c7967656e657261
	v3 := k.k1 ^ 0x7465646279746573
	last := uint64(len(data)) << 56
	for ; len(data) >= 8; data = data[8:] {
		m := binary.LittleEndian.Uint64(data)
		v3 ^= m
		v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
		v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
		v0 ^= m
	}
	for i, c := range data {
		last |= uint64(c) << (8 * uint(i))
	}
	v3 ^= last
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	v0 ^= last
	v2 ^= 0xff
	for i := 0; i < 4; i++ {
		v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	}

	return v0 ^ v1 ^ v2 ^ v3
}

func (k *Keys) sip13(data []byte) uint64 {
	v0 := k.k0 ^ 0x736f6d6570736575
	v1 := k.k1 ^ 0x646f72616e646f6d
	v2 := k.k0 ^ 0x6c7967656e657261
	v3 := k.k1 ^ 0x7465646279746573
	last := uint64(len(data)) << 56
	for ; len(data) >= 8; data = data[8:] {
		m := binary.LittleEndian.Uint64(data)
		v3 ^= m
		v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
		v0 ^= m
	}
	for i, c := range data {
		last |= uint64(c) << (8 * uint(i))
	}
	v3 ^= last
	v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	v0 ^= last
	v2 ^= 0xff
	for i := 0; i < 3; i++ {
		v0, v1, v2, v3 = sipRound(v0, v1, v2, v3)
	}

	return v0 ^ v1 ^ v2 ^ v3
}

func sipRound(v0, v1, v2, v3 uint64) (uint64, uint64, uint64, uint64) {
	v0 += v1
	v1 = bits.RotateLeft64(v1, 13) ^ v0
	v0 = bits.RotateLeft64(v0, 32)
	v2 += v3
	v3 = bits.RotateLeft64(v3, 16) ^ v2
	v0 += v3
	v3 = bits.RotateLeft64(v3, 21) ^ v0
	v2 += v1
	v1 = bits.RotateLeft64(v1, 17) ^ v2
	v2 = bits.RotateLeft64(v2, 32)

	return v0, v1, v2, v3
}

// halfSip24 is HalfSipHash-2-4 with a 64-bit output.
func (k *Keys) halfSip24(data []byte) uint64 {
	v0, v1 := k.half[0], k.half[1]^0xee
	v2, v3 := k.half[0]^0x6c796765, k.half[1]^0x74656462
	last := uint32(len(data)) << 24
	for ; len(data) >= 4; data = data[4:] {
		m := binary.LittleEndian.Uint32(data)
		v3 ^= m
		v0, v1, v2, v3 = halfRound(v0, v1, v2, v3)
		v0, v1, v2, v3 = halfRound(v0, v1, v2, v3)
		v0 ^= m
	}
	for i, c := range data {
		last |= uint32(c) << (8 * uint(i))
	}
	v3 ^= last
	v0, v1, v2, v3 = halfRound(v0, v1, v2, v3)
	v0, v1, v2, v3 = halfRound(v0, v1, v2, v3)
	v0 ^= last
	v2 ^= 0xee
	for i := 0; i < 4; i++ {
		v0, v1, v2, v3 = halfRound(v0, v1, v2, v3)
	}
	low := v1 ^ v3
	v1 ^= 0xdd
	for i := 0; i < 4; i++ {
		v0, v1, v2, v3 = halfRound(v0, v1, v2, v3)
	}

	return uint64(v1^v3)<<32 | uint64(low)
}

func halfRound(v0, v1, v2, v3 uint32) (uint32, uint32, uint32, uint32) {
	v0 += v1
	v1 = bits.RotateLeft32(v1, 5) ^ v0
	v0 = bits.RotateLeft32(v0, 16)
	v2 += v3
	v3 = bits.RotateLeft32(v3, 8) ^ v2
	v0 += v3
	v3 = bits.RotateLeft32(v3, 7) ^ v0
	v2 += v1
	v1 = bits.RotateLeft32(v1, 13) ^ v2
	v2 = bits.RotateLeft32(v2, 16)

	return v0, v1, v2, v3
}

// shaBuffer holds the key and an element for shaPackage. It is shared, so
// that a guest whose allocator never frees does not allocate for each one.
var shaBuffer [16 + 64]byte

// shaPackage hashes the 16-byte key and the element with the SHA-256
// package. An element that does not fit the buffer is copied to a new one.
func (k *Keys) shaPackage(data []byte) uint64 {
	buf := shaBuffer[:]
	if len(data) > len(buf)-16 {
		buf = make([]byte, 16+len(data))
	}
	copy(buf, k.prefix[:])
	n := 16 + copy(buf[16:], data)
	sum := sumSHA256(buf[:n])

	return binary.LittleEndian.Uint64(sum[:8])
}

// poseidonBlock is the size of the input to one permutation in words.
const poseidonBlock = 8

// poseidonInput is shared for the same reason as shaBuffer.
var poseidonInput [2 * poseidonBlock]uint32

// poseidon2 absorbs the 16-byte key, the element, a byte of one, zeros,
// and the element's length. The result combines two cells. Both are below
// p, so it is below p^2, about 2^62, and evenly spread if the cells are. A
// filter would have to scale its range from p^2 and not from 2^64.
func (k *Keys) poseidon2(data []byte) uint64 {
	// The key takes four words. The padding takes at least one byte, and
	// the length takes the last word.
	words := 4 + len(data)/4 + 1 + 1
	blocks := (words + poseidonBlock - 1) / poseidonBlock
	in := poseidonInput[:]
	if blocks > 2 {
		in = make([]uint32, blocks*poseidonBlock)
	}
	in = in[:blocks*poseidonBlock]
	copy(in, k.poseidon[:])
	at := 4 + loadWords(in[4:], data)
	for ; at < len(in)-1; at++ {
		in[at] = 0
	}
	in[len(in)-1] = uint32(len(data))
	a, b := poseidon2Words(in)

	return uint64(a)*babyBear + uint64(b)
}

// loadWords sets words to the data's little-endian words, with a byte of
// one after the data and zeros after that in its last word. It returns how
// many words it set.
func loadWords(words []uint32, data []byte) int {
	n := 0
	for ; len(data) >= 4; data = data[4:] {
		words[n] = binary.LittleEndian.Uint32(data)
		n++
	}
	last := uint32(1) << (8 * uint(len(data)))
	for i, c := range data {
		last |= uint32(c) << (8 * uint(i))
	}
	words[n] = last

	return n + 1
}

// multilinear returns two lanes of the top 32 bits of
//
//	a + b*length + k0*w0 + k1*w1 + ... mod 2^64
//
// over the element's words. Each lane's keys are its own. The words of a
// shorter element are padded with zeros, which adds nothing, so the length
// keeps it apart from a longer one.
func (k *Keys) multilinear(data []byte) uint64 {
	if len(data) > 4*linearWords {
		return k.midstate.sum(data)
	}
	first, second := &k.linear[0], &k.linear[1]
	size := uint64(len(data))
	high := first[linearWords] + first[linearWords+1]*size
	low := second[linearWords] + second[linearWords+1]*size
	i := 0
	for ; len(data) >= 4; data = data[4:] {
		w := uint64(binary.LittleEndian.Uint32(data))
		high += first[i] * w
		low += second[i] * w
		i++
	}
	if len(data) > 0 {
		var w uint64
		for j, c := range data {
			w |= uint64(c) << (8 * uint(j))
		}
		high += first[i] * w
		low += second[i] * w
	}

	return high&0xffffffff00000000 | low>>32
}
