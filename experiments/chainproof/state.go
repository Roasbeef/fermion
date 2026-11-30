package chainproof

import (
	"encoding/binary"
	"math/bits"
)

// The header step is the statement a recursive proof of the header chain
// would repeat. A State is everything the rules for the next header depend
// on. Extend applies a run of headers to it under mainnet's header rules:
// the link, the version floors, the retarget at each epoch boundary, median
// time past, the proof of work and the accumulated chainwork. It also
// appends each block hash to a Merkle commitment.
//
// It cannot check that a timestamp is not too far in the future, which needs
// a clock. The state reports the largest timestamp so a verifier can.

const (
	// MedianSpan is the number of timestamps median time past covers.
	MedianSpan = 11

	// Tag opens a step journal. It names the network and this statement.
	Tag = "BTCMAIN2"

	// The heights at which mainnet stops accepting header versions below
	// two, three and four.
	bip34Height = 227_931
	bip66Height = 363_725
	bip65Height = 388_381

	// StateFixedSize is the encoded size of a state before its peaks.
	StateFixedSize = 32 + 4 + 32 + 4 + 4 + 4*MedianSpan + 4 + 4

	// targetTimespan is the intended length of an epoch in seconds.
	targetTimespan = 14 * 24 * 60 * 60

	// maxPeaks bounds the commitment at 2^32 - 1 block hashes.
	maxPeaks = 32
)

// State is the chain state after one block, as the next header's rules see
// it.
type State struct {
	// Tip is the block's hash in wire order and Height its height.
	Tip    [32]byte
	Height uint32

	// Work is the chainwork through the block, as 32 big-endian bytes.
	Work [32]byte

	// Bits is the block's compact target. EpochTime is the timestamp of
	// the first block of its epoch, which the next retarget subtracts.
	Bits      uint32
	EpochTime uint32

	// Times holds the timestamps of the last eleven blocks. The block at
	// height h uses slot h mod 11. Below height ten the unused slots are
	// zero.
	Times [MedianSpan]uint32

	// MaxTime is the largest timestamp among the headers applied since
	// the anchor. It is zero at the anchor.
	MaxTime uint32

	// Leaves counts the block hashes appended since the anchor. Peaks
	// holds the roots of the complete subtrees over them: slot i is the
	// subtree of 2^i leaves when bit i of Leaves is set, and zero
	// otherwise.
	Leaves uint32
	Peaks  [maxPeaks][32]byte
}

// Anchor returns the state at a block the verifier trusts. context holds the
// consecutive headers that end at it: eleven of them, or every header from
// genesis when the block is below height ten. epochTime is the timestamp of
// the first block of the anchor's epoch and work is the chainwork through
// the anchor. Neither can be derived from the context, so a verifier pins
// them with the anchor. The commitment starts empty, so the anchor is not a
// leaf.
func Anchor(context []byte, height, epochTime uint32, work [32]byte) (State, bool) {
	var s State
	count := timeCount(height)
	if len(context) != count*HeaderSize {
		return s, false
	}
	first := height - uint32(count-1)
	for i := 0; i < count; i++ {
		header := context[i*HeaderSize : (i+1)*HeaderSize]
		if i > 0 && [32]byte(header[4:36]) != s.Tip {
			return s, false
		}
		digest := sumSHA256(header)
		s.Tip = sumSHA256(digest[:])
		s.Times[(first+uint32(i))%MedianSpan] =
			binary.LittleEndian.Uint32(header[68:72])
		s.Bits = binary.LittleEndian.Uint32(header[72:76])
	}
	s.Height = height
	s.EpochTime = epochTime
	s.Work = work
	return s, true
}

// Genesis returns the state at a chain's first block. Its header is the
// whole context, its timestamp opens the first epoch and its own work is the
// chainwork so far.
func Genesis(header []byte) (State, bool) {
	if len(header) != HeaderSize {
		return State{}, false
	}
	_, work, ok := difficulty(binary.LittleEndian.Uint32(header[72:76]))
	if !ok {
		return State{}, false
	}
	return Anchor(
		header, 0, binary.LittleEndian.Uint32(header[68:72]), work.bytes(),
	)
}

// Extend applies consecutive headers to the state and reports whether every
// one is valid on top of it. After a false result the state is unusable.
func (s *State) Extend(headers []byte) bool {
	if len(headers) == 0 || len(headers)%HeaderSize != 0 {
		return false
	}
	target, added, ok := difficulty(s.Bits)
	if !ok {
		return false
	}
	work := fromBytes(&s.Work)
	for ; len(headers) > 0; headers = headers[HeaderSize:] {
		header := headers[:HeaderSize]
		if [32]byte(header[4:36]) != s.Tip {
			return false
		}
		height := s.Height + 1
		if height == 0 || s.Leaves == ^uint32(0) {
			return false
		}
		version := int32(binary.LittleEndian.Uint32(header[:4]))
		if !versionAllowed(height, version) {
			return false
		}
		timestamp := binary.LittleEndian.Uint32(header[68:72])
		if height%EpochBlocks == 0 {
			// The retarget measures from the first block of the
			// closing epoch to its last, which is the tip.
			s.Bits, ok = retarget(
				s.Bits, s.EpochTime, s.Times[s.Height%MedianSpan],
			)
			if !ok {
				return false
			}
			if target, added, ok = difficulty(s.Bits); !ok {
				return false
			}
			s.EpochTime = timestamp
		}
		if binary.LittleEndian.Uint32(header[72:76]) != s.Bits ||
			!s.aboveMedian(timestamp) {

			return false
		}
		digest := sumSHA256(header)
		hash := sumSHA256(digest[:])
		if !meets(&hash, &target) || work.add(&added) {
			return false
		}
		s.Tip, s.Height = hash, height
		s.Times[height%MedianSpan] = timestamp
		s.MaxTime = max(s.MaxTime, timestamp)
		s.appendLeaf(hash)
	}
	s.Work = work.bytes()
	return true
}

// versionAllowed reports whether a header version is valid at a height. The
// soft forks of BIP 34, 66 and 65 each raised the lowest version. Versions
// compare as signed integers.
func versionAllowed(height uint32, version int32) bool {
	switch {
	case height >= bip65Height:
		return version >= 4
	case height >= bip66Height:
		return version >= 3
	case height >= bip34Height:
		return version >= 2
	}
	return true
}

// aboveMedian reports whether a timestamp is greater than the median of the
// last eleven timestamps, or of all of them below height ten. Bitcoin Core
// takes the median as the element at index count/2 of the sorted timestamps.
// The timestamp is above that element exactly when more than count/2 of the
// timestamps are smaller than it, which needs no sort.
func (s *State) aboveMedian(timestamp uint32) bool {
	count := timeCount(s.Height)
	smaller := 0
	for _, t := range s.Times[:count] {
		if t < timestamp {
			smaller++
		}
	}
	return smaller > count/2
}

// timeCount returns how many timestamps exist at a height: eleven, or one
// per block below height ten. It compares before it converts, since the
// guest's int is 32 bits.
func timeCount(height uint32) int {
	if height < MedianSpan-1 {
		return int(height) + 1
	}
	return MedianSpan
}

// appendLeaf adds a block hash to the commitment. Two subtrees of equal size
// merge into one, as a carry does in a binary counter.
func (s *State) appendLeaf(leaf [32]byte) {
	var node [64]byte
	i := 0
	for ; s.Leaves>>i&1 == 1; i++ {
		copy(node[:32], s.Peaks[i][:])
		copy(node[32:], leaf[:])
		leaf = sumSHA256(node[:])
		s.Peaks[i] = [32]byte{}
	}
	s.Peaks[i] = leaf
	s.Leaves++
}

// HeaderRoot folds the peaks into one root, smallest subtree first. It
// equals Root over the same block hashes, so Open and VerifyOpening serve
// single headers under it with Leaves as the count. It is zero when no
// header was applied.
func (s *State) HeaderRoot() [32]byte {
	var root [32]byte
	var node [64]byte
	seen := false
	for i := 0; i < maxPeaks; i++ {
		if s.Leaves>>i&1 == 0 {
			continue
		}
		if !seen {
			root, seen = s.Peaks[i], true
			continue
		}
		copy(node[:32], s.Peaks[i][:])
		copy(node[32:], root[:])
		root = sumSHA256(node[:])
	}
	return root
}

// Encode appends the state's canonical encoding to out: tip hash, height,
// chainwork, compact target, epoch start time, the eleven timestamp slots,
// the largest timestamp, the leaf count and then the peaks, largest subtree
// first. Integers are little-endian and the chainwork is big-endian.
func (s *State) Encode(out []byte) []byte {
	out = append(out, s.Tip[:]...)
	out = binary.LittleEndian.AppendUint32(out, s.Height)
	out = append(out, s.Work[:]...)
	out = binary.LittleEndian.AppendUint32(out, s.Bits)
	out = binary.LittleEndian.AppendUint32(out, s.EpochTime)
	for _, t := range s.Times {
		out = binary.LittleEndian.AppendUint32(out, t)
	}
	out = binary.LittleEndian.AppendUint32(out, s.MaxTime)
	out = binary.LittleEndian.AppendUint32(out, s.Leaves)
	for i := maxPeaks - 1; i >= 0; i-- {
		if s.Leaves>>i&1 == 1 {
			out = append(out, s.Peaks[i][:]...)
		}
	}
	return out
}

// DecodeState parses an encoding and rejects any that Encode would not
// produce for the same state, so equal states have equal digests.
func DecodeState(data []byte) (State, bool) {
	var s State
	if len(data) < StateFixedSize {
		return s, false
	}
	s.Tip = [32]byte(data[:32])
	s.Height = binary.LittleEndian.Uint32(data[32:36])
	s.Work = [32]byte(data[36:68])
	s.Bits = binary.LittleEndian.Uint32(data[68:72])
	s.EpochTime = binary.LittleEndian.Uint32(data[72:76])
	for i := range s.Times {
		s.Times[i] = binary.LittleEndian.Uint32(data[76+4*i:])
		if uint32(i) > s.Height && s.Times[i] != 0 {
			return s, false
		}
	}
	at := 76 + 4*MedianSpan
	s.MaxTime = binary.LittleEndian.Uint32(data[at:])
	s.Leaves = binary.LittleEndian.Uint32(data[at+4:])
	data = data[StateFixedSize:]
	if len(data) != 32*bits.OnesCount32(s.Leaves) {
		return s, false
	}
	for i := maxPeaks - 1; i >= 0; i-- {
		if s.Leaves>>i&1 == 1 {
			s.Peaks[i] = [32]byte(data[:32])
			data = data[32:]
		}
	}
	return s, true
}

// Digest is the SHA-256 of the state's encoding. A step journal names its
// starting state by this value.
func (s *State) Digest() [32]byte {
	return sumSHA256(s.Encode(make([]byte, 0, StateFixedSize+32*maxPeaks)))
}

// CheckStep decodes a starting state, applies the headers and returns the
// step's journal: the tag, the digest of the starting state and the encoded
// ending state. The starting state is not checked against anything. A
// verifier accepts a journal only for a starting digest it trusts, or one
// that another journal ends at.
func CheckStep(start, headers []byte) ([]byte, bool) {
	state, ok := DecodeState(start)
	if !ok {
		return nil, false
	}
	digest := sumSHA256(start)
	if !state.Extend(headers) {
		return nil, false
	}
	journal := make([]byte, 0, len(Tag)+32+StateFixedSize+32*maxPeaks)
	journal = append(journal, Tag...)
	journal = append(journal, digest[:]...)
	return state.Encode(journal), true
}

// difficulty expands a compact target and returns it with the chainwork one
// block at that target adds. It rejects a target above mainnet's limit.
func difficulty(compact uint32) ([32]byte, u256, bool) {
	encoded, ok := expand(compact)
	if !ok {
		return encoded, u256{}, false
	}
	target := fromBytes(&encoded)
	if powLimit.less(&target) {
		return encoded, u256{}, false
	}
	return encoded, blockWork(&target), true
}

// retarget returns the compact target for the epoch after one that ran at
// compact from its first block's timestamp to its last block's. It follows
// Bitcoin Core's CalculateNextWorkRequired: clamp the elapsed time to a
// quarter and four times the target timespan, scale the target, cap it at
// the limit and round through the compact encoding.
func retarget(compact, first, last uint32) (uint32, bool) {
	encoded, ok := expand(compact)
	if !ok {
		return 0, false
	}
	elapsed := int64(last) - int64(first)
	elapsed = max(elapsed, targetTimespan/4)
	elapsed = min(elapsed, targetTimespan*4)
	target := fromBytes(&encoded)
	if target.mul64(uint64(elapsed)) {
		return 0, false
	}
	target.div64(targetTimespan)
	if powLimit.less(&target) {
		target = powLimit
	}
	return target.compact(), true
}
