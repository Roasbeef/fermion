package filterproof

import (
	"encoding/binary"
	"math/bits"
)

const (
	// golombP and golombM are BIP158's parameters for the basic filter.
	golombP = 19
	golombM = 784931
)

// BuildGCS builds a Golomb-coded set with BIP158's parameters by sorting.
// It returns N as a CompactSize, then the coded values.
func BuildGCS(hash *[32]byte, elements [][]byte) []byte {
	return encodeGCS(sortDistinct(blockKey(hash), elements, nil))
}

// GCSHint returns the hint that CheckGCS takes.
func GCSHint(hash *[32]byte, elements [][]byte) (int, []uint32) {
	return hint(blockKey(hash), elements)
}

// CheckGCS builds the same filter as BuildGCS from a prover's hint. It
// fails if the hint is wrong.
func CheckGCS(
	hash *[32]byte, elements [][]byte, n int, positions []uint32,
) ([]byte, bool) {

	entries, ok := checkDistinct(blockKey(hash), elements, n, positions)
	if !ok {
		return nil, false
	}

	return encodeGCS(entries), true
}

// encodeGCS codes the gaps between the reduced hashes. Two elements that
// reduce to one value both stay, with a gap of zero.
func encodeGCS(entries []entry) []byte {
	n := uint64(len(entries))
	// Most filters take about 21.1 bits for each element.
	w := bitWriter{out: make([]byte, 0, 9+len(entries)*11/4)}
	w.out = appendCompactSize(w.out, n)
	var last uint64
	for _, e := range entries {
		value, _ := bits.Mul64(e.hash, n*golombM)
		gap := value - last
		last = value
		for q := gap >> golombP; q > 0; q-- {
			w.write(1, 1)
		}
		w.write(0, 1)
		w.write(uint32(gap)&(1<<golombP-1), golombP)
	}
	out := w.bytes()
	ended(PhaseFilter)

	return out
}

// appendCompactSize appends a CompactSize.
func appendCompactSize(out []byte, n uint64) []byte {
	switch {
	case n < 0xfd:
		return append(out, byte(n))
	case n < 1<<16:
		return binary.LittleEndian.AppendUint16(append(out, 0xfd), uint16(n))
	case n < 1<<32:
		return binary.LittleEndian.AppendUint32(append(out, 0xfe), uint32(n))
	default:
		return binary.LittleEndian.AppendUint64(append(out, 0xff), n)
	}
}

// bitWriter writes bits, the highest first. It holds fewer than eight bits
// between writes.
type bitWriter struct {
	out   []byte
	held  uint32
	count uint
}

// write appends the low size bits of v. size is at most 24.
func (w *bitWriter) write(v uint32, size uint) {
	w.held = w.held<<size | v
	w.count += size
	for w.count >= 8 {
		w.count -= 8
		w.out = append(w.out, byte(w.held>>w.count))
	}
	w.held &= 1<<w.count - 1
}

// bytes pads the last byte with zero bits and returns the output.
func (w *bitWriter) bytes() []byte {
	if w.count > 0 {
		w.out = append(w.out, byte(w.held<<(8-w.count)))
		w.held, w.count = 0, 0
	}

	return w.out
}
