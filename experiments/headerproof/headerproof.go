// Package headerproof verifies a fixed mainnet interval across the first
// difficulty-changing retarget. The verifier pins the anchor and its context.
package headerproof

import (
	"bytes"
	"encoding/binary"
	"math/big"
)

const (
	HeaderSize   = 80
	ContextSize  = 11
	Count        = 16
	AnchorHeight = 32255
	WitnessSize  = 16 + (ContextSize+Count)*HeaderSize
	JournalSize  = 140

	previousBits uint32 = 0x1d00ffff
	twoWeeks            = 14 * 24 * 60 * 60
)

// ProveInterval validates fixed-size witness bytes and encodes the public claim.
// Witness context is epoch start time, maximum allowed time and anchor work
// (little-endian uint32, uint32, uint64), then consecutive raw Bitcoin
// headers. The first eleven headers supply median-time-past context for the
// first proven header. The last of those eleven authenticates the preceding
// ten by hash chain under the verifier's pinned anchor hash.
func ProveInterval(witness []byte) ([JournalSize]byte, bool) {
	var journal [JournalSize]byte
	if len(witness) != WitnessSize {
		return journal, false
	}
	epochStart := binary.LittleEndian.Uint32(witness[:4])
	maxTime := binary.LittleEndian.Uint32(witness[4:8])
	startWork := binary.LittleEndian.Uint64(witness[8:16])
	headerBytes := witness[16:]

	var timestamps [ContextSize]uint32
	var previous, anchor [32]byte
	var bits uint32
	var target [32]byte
	work := startWork
	for i := 0; i < ContextSize+Count; i++ {
		header := headerBytes[i*HeaderSize : (i+1)*HeaderSize]
		if i > 0 && !bytes.Equal(previous[:], header[4:36]) {
			return journal, false
		}
		timestamp := binary.LittleEndian.Uint32(header[68:72])
		headerBits := binary.LittleEndian.Uint32(header[72:76])
		digest := sumSHA256(header)
		previous = sumSHA256(digest[:])
		if i >= ContextSize {
			if timestamp <= median(timestamps) || timestamp > maxTime ||
				headerBits != bits || !validPoW(previous, target) {
				return journal, false
			}
		}
		timestamps[i%ContextSize] = timestamp
		if i == ContextSize-1 {
			if headerBits != previousBits {
				return journal, false
			}
			anchor = previous
			var addedWork uint64
			bits, target, addedWork = retarget(timestamp, epochStart)
			work += addedWork
			if work < startWork {
				return journal, false
			}
		}
	}

	// Public journal: domain/network, start/end heights, anchor, anchor
	// context, ending block hash, accumulated work, retargeted bits and
	// SHA256 of the ordered raw headers. Hashes use Bitcoin wire order.
	copy(journal[:8], "BTCMAIN1")
	binary.LittleEndian.PutUint32(journal[8:12], AnchorHeight)
	binary.LittleEndian.PutUint32(journal[12:16], AnchorHeight+Count)
	copy(journal[16:48], anchor[:])
	copy(journal[48:64], witness[:16])
	copy(journal[64:96], previous[:])
	binary.LittleEndian.PutUint64(journal[96:104], work)
	binary.LittleEndian.PutUint32(journal[104:108], bits)
	root := sumSHA256(headerBytes[ContextSize*HeaderSize:])
	copy(journal[108:140], root[:])
	return journal, true
}

func median(times [ContextSize]uint32) uint32 {
	for i := 1; i < len(times); i++ {
		value := times[i]
		j := i
		for j > 0 && value < times[j-1] {
			times[j] = times[j-1]
			j--
		}
		times[j] = value
	}
	return times[len(times)/2]
}

func validPoW(hash, target [32]byte) bool {
	for i := range hash {
		b := hash[len(hash)-1-i]
		if b != target[i] {
			return b < target[i]
		}
	}
	return true
}

func retarget(last, first uint32) (uint32, [32]byte, uint64) {
	// Mainnet clamps elapsed time to 1/4–4 target timespans. The old
	// compact target is fixed by the anchor profile.
	elapsed := int64(last) - int64(first)
	if elapsed < twoWeeks/4 {
		elapsed = twoWeeks / 4
	}
	if elapsed > twoWeeks*4 {
		elapsed = twoWeeks * 4
	}
	oldTarget := new(big.Int).Lsh(big.NewInt(0xffff), 208)
	scaled := new(big.Int).Mul(oldTarget, big.NewInt(elapsed))
	scaled.Quo(scaled, big.NewInt(twoWeeks))
	one := big.NewInt(1)
	limit := new(big.Int).Lsh(one, 224)
	limit.Sub(limit, one)
	if scaled.Cmp(limit) > 0 {
		scaled = limit
	}
	// Round-trip the retarget through compact encoding before comparing
	// hashes or accumulating work. Reserve the mantissa sign bit.
	size := (scaled.BitLen() + 7) / 8
	mantissa := new(big.Int).Rsh(scaled, uint(8*(size-3))).Uint64()
	if mantissa&0x800000 != 0 {
		mantissa >>= 8
		size++
	}
	bits := uint32(size)<<24 | uint32(mantissa)
	target := new(big.Int).Lsh(new(big.Int).SetUint64(mantissa), uint(8*(size-3)))
	var encoded [32]byte
	target.FillBytes(encoded[:])
	// Mainnet chainwork contribution is floor(2^256 / (target + 1)).
	// Under this profile the maximum interval contribution fits uint64.
	denominator := new(big.Int).Add(target, one)
	numerator := new(big.Int).Lsh(one, 256)
	work := numerator.Quo(numerator, denominator).Uint64()
	return bits, encoded, Count * work
}
