package directsha

import "unsafe"

// Views returns nodes as byte arrays over the same memory. A byte array
// needs no alignment, so this is safe on any machine.
func Views(nodes []Node) [][32]byte {
	if len(nodes) == 0 {
		return nil
	}

	return unsafe.Slice((*[32]byte)(unsafe.Pointer(&nodes[0])), len(nodes))
}

func bytesOf(words []uint32) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), 4*len(words))
}
