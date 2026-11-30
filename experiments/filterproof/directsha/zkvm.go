//go:build tinygo.zkvm

package directsha

import (
	"math/bits"
	"unsafe"
)

// sysShaBuffer is the platform's sys_sha_buffer. As in go-zkvm, it is
// declared without cgo, so that pointers passed to it do not escape. It
// hashes count aligned blocks and splits more than 1,000 of them itself.
//
//go:linkname sysShaBuffer sys_sha_buffer
//go:noescape
func sysShaBuffer(outState, inState *uint32, buf unsafe.Pointer, count uint32)

const (
	blockWords = 16

	// chunkBlocks is how many blocks Double loads at a time while it has
	// that much data. Nearly every transaction is smaller.
	chunkBlocks = 64
	chunkBytes  = 64 * chunkBlocks
)

// Every word holds its bytes in memory order, as the accelerator does.
var (
	start = Node{
		0x67e6096a, 0x85ae67bb, 0x72f36e3c, 0x3af54fa5,
		0x7f520e51, 0x8c68059b, 0xabd9831f, 0x19cde05b,
	}

	// padding64 is the block that ends an input of 64 bytes.
	padding64 = [blockWords]uint32{0: 0x80, 15: 0x00020000}

	// second is the only block of the second hash: the first hash, which
	// is set before each use, and the padding after 32 bytes.
	second = [blockWords]uint32{8: 0x80, 15: 0x00010000}

	// buffer holds less than a chunk and its padding, which can need one
	// more block than a chunk.
	buffer [(chunkBlocks + 1) * blockWords]uint32
)

// Double sets out to the double SHA-256 of data.
func Double(out *Node, data []byte) {
	size := uint32(len(data))
	state := &start[0]

	for len(data) >= chunkBytes {
		load(buffer[:chunkBytes/4], data[:chunkBytes])
		sysShaBuffer(
			&second[0], state, unsafe.Pointer(&buffer[0]), chunkBlocks,
		)
		state, data = &second[0], data[chunkBytes:]
	}

	// The padding takes at least nine bytes.
	blocks := (len(data) + 9 + 63) / 64
	words := buffer[:blocks*blockWords]
	n := len(data) / 4
	load(words[:n], data[:4*n])
	rest := data[4*n:]
	last := uint32(0x80) << (8 * uint(len(rest)))
	for i, c := range rest {
		last |= uint32(c) << (8 * uint(i))
	}
	words[n] = last
	for n++; n < len(words); n++ {
		words[n] = 0
	}

	// The length is in bits and big-endian. An input here has far fewer
	// than 2^29 bytes, so it fits in the last word.
	words[len(words)-1] = bits.ReverseBytes32(8 * size)
	sysShaBuffer(
		&second[0], state, unsafe.Pointer(&words[0]), uint32(blocks),
	)
	sysShaBuffer(&out[0], &start[0], unsafe.Pointer(&second[0]), 1)
}

// Pair sets out to the double SHA-256 of two nodes. out can be one of
// them, because the last call reads only second.
func Pair(out *Node, pair *[2]Node) {
	sysShaBuffer(&second[0], &start[0], unsafe.Pointer(pair), 1)
	sysShaBuffer(&second[0], &second[0], unsafe.Pointer(&padding64[0]), 1)
	sysShaBuffer(&out[0], &start[0], unsafe.Pointer(&second[0]), 1)
}

// load sets words to data, which is four bytes for each word. If data is
// not aligned, it reads aligned words and joins the parts of two. Their
// first and last bytes can be just outside data. They are in the same
// words as bytes of data, so they can be read, and they are not used.
func load(words []uint32, data []byte) {
	if len(words) == 0 {
		return
	}
	address := uintptr(unsafe.Pointer(&data[0]))
	shift := 8 * uint32(address&3)
	in := unsafe.Pointer(address &^ 3)
	if shift == 0 {
		for i := range words {
			words[i] = *(*uint32)(in)
			in = unsafe.Add(in, 4)
		}
		return
	}
	low := *(*uint32)(in)
	for i := range words {
		in = unsafe.Add(in, 4)
		high := *(*uint32)(in)
		words[i] = low>>shift | high<<(32-shift)
		low = high
	}
}
