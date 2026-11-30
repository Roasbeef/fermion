//go:build !tinygo.zkvm

package directsha

import (
	"crypto/sha256"
	"encoding/binary"
)

// Double sets out to the double SHA-256 of data.
func Double(out *Node, data []byte) {
	first := sha256.Sum256(data)
	second := sha256.Sum256(first[:])
	for i := range out {
		out[i] = binary.NativeEndian.Uint32(second[4*i:])
	}
}

// Pair sets out to the double SHA-256 of two nodes. out can be one of them.
func Pair(out *Node, pair *[2]Node) {
	raw := make([]byte, 0, 64)
	for _, node := range pair {
		for _, w := range node {
			raw = binary.NativeEndian.AppendUint32(raw, w)
		}
	}
	Double(out, raw)
}
