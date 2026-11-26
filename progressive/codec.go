// Package progressive implements the experimental four-stage encoding of a
// BIP158 basic filter. Split and Reconstruct preserve the serialized filter.
// Authenticate a reconstruction against an independently accepted filter
// hash with Assembly.Verify before using it for wallet decisions.
package progressive

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// StageCount is the number of stages in this profile.
	StageCount = 4

	// MaxElements is the largest filter item count supported by this profile.
	MaxElements = 100_000

	// MaxFilterSize bounds the canonical BIP158 filter, including its count.
	MaxFilterSize = 256 << 10

	// MaxStageSize bounds one stage's data, excluding its transport fields.
	MaxStageSize = 256 << 10

	basicM = 784931
	basicP = 19

	// A basic filter needs at least one count byte and basicP+1 bits per
	// item. This looser count limit also permits ordinary BIP157 fallback
	// for filters larger than the experimental count limit.
	maxBasicElements = (MaxFilterSize - 1) * 8 / (basicP + 1)

	prefixP   = 7
	digitBits = 4
	lowBits   = (StageCount - 1) * digitBits
)

var (
	// ErrInvalidFilter indicates malformed basic filter data or a filter
	// outside the experimental profile.
	ErrInvalidFilter = errors.New("invalid basic filter")

	// ErrInvalidStage indicates malformed or unexpected stage data.
	ErrInvalidStage = errors.New("invalid progressive stage")

	// ErrIncomplete indicates that reconstruction requires more stages.
	ErrIncomplete = errors.New("progressive filter is incomplete")

	// ErrHashMismatch indicates that the reconstructed filter failed the
	// BIP157 filter hash check.
	ErrHashMismatch = errors.New("reconstructed filter hash mismatch")
)

// Stage identifies a step in a progressive filter.
type Stage uint8

const (
	// Prefix carries the sorted high prefixes as Golomb-Rice coded deltas.
	Prefix Stage = iota

	// Refine1, Refine2 and Refine3 carry one more nibble per mapped value.
	Refine1
	Refine2
	Refine3
)

// Split decodes a canonical BIP158 basic filter into an element count and
// four stage payloads. It retains the exact order and multiplicity of the
// mapped values. The count is carried separately from each stage payload.
func Split(filter []byte) (uint32, [StageCount][]byte, error) {
	var stages [StageCount][]byte

	count, values, err := decodeBasic(filter, MaxElements)
	if err != nil {
		return 0, stages, err
	}

	prefixes := make([]uint64, len(values))
	for i, value := range values {
		prefixes[i] = value >> lowBits
	}
	stages[Prefix], err = encodeRice(prefixes, prefixP, MaxStageSize)
	if err != nil {
		return 0, stages, fmt.Errorf("%w: %v", ErrInvalidFilter, err)
	}

	for stage := Refine1; stage <= Refine3; stage++ {
		data := make([]byte, (len(values)+1)/2)
		for i, value := range values {
			nibble := byte(value>>remainingBits(stage)) & 0x0f
			data[i/2] |= nibble << nibbleShift(i)
		}
		stages[stage] = data
	}
	return count, stages, nil
}

// Assembly accepts stage payloads for exactly one filter in stage order. Its
// zero value is ready for the prefix stage. A copy can be advanced
// independently of its original. Callers bind every stage and the
// independently accepted BIP157 filter hash to the same block.
type Assembly struct {
	next  Stage
	count uint32

	// Each entry includes all bits disclosed so far, shifted down to bit zero.
	values []uint64
}

// Add validates and consumes a stage. It owns the resulting values and does
// not retain data. On error, the assembly remains at the same stage.
func (a *Assembly) Add(stage Stage, count uint32, data []byte) error {
	if stage >= StageCount || stage != a.next {
		return fmt.Errorf("%w: got stage %d, next stage is %d",
			ErrInvalidStage, stage, a.next)
	}
	if count > MaxElements {
		return fmt.Errorf("%w: count %d exceeds %d",
			ErrInvalidStage, count, MaxElements)
	}
	if len(data) > MaxStageSize {
		return fmt.Errorf("%w: size exceeds %d bytes",
			ErrInvalidStage, MaxStageSize)
	}
	if stage != Prefix && count != a.count {
		return fmt.Errorf("%w: count %d, expected %d",
			ErrInvalidStage, count, a.count)
	}

	maximum := maxValue(count) >> remainingBits(stage)
	var values []uint64
	var err error
	if stage == Prefix {
		values, err = decodeRice(data, count, prefixP, maximum)
	} else {
		values, err = refine(a.values, data, maximum)
	}
	if err != nil {
		return fmt.Errorf("%w: stage %d: %v", ErrInvalidStage, stage, err)
	}

	a.next++
	a.count = count
	a.values = values
	return nil
}

// Reconstruct returns the canonical BIP158 filter produced by all four
// stages. Call Assembly.Verify to authenticate the reconstructed bytes.
func Reconstruct(count uint32, stages [StageCount][]byte) ([]byte, error) {
	var a Assembly
	for i, data := range stages {
		if err := a.Add(Stage(i), count, data); err != nil {
			return nil, err
		}
	}
	return a.basicFilter()
}

// VerifiedFilter holds a canonical basic filter checked against the
// independently supplied BIP157 filter hash. The zero value holds no filter.
type VerifiedFilter struct {
	data []byte
}

// Bytes returns a copy of the authenticated basic filter, or nil for the zero
// value. An authenticated empty filter is encoded by a single zero byte.
func (f VerifiedFilter) Bytes() []byte {
	return bytes.Clone(f.data)
}

// Verify reconstructs the complete filter and compares its SHA256d in
// internal byte order against an independently accepted BIP157 filter hash.
func (a *Assembly) Verify(expectedHash [32]byte) (VerifiedFilter, error) {
	data, err := a.basicFilter()
	if err != nil {
		return VerifiedFilter{}, err
	}
	if filterHash(data) != expectedHash {
		return VerifiedFilter{}, ErrHashMismatch
	}
	return VerifiedFilter{data: data}, nil
}

// VerifyBasic validates and authenticates an ordinary BIP158 basic filter.
// Its count is bounded by the BIP157 filter size and the encoding itself.
// The returned filter owns its bytes.
func VerifyBasic(data []byte, expectedHash [32]byte) (VerifiedFilter, error) {
	if _, _, err := decodeBasic(data, maxBasicElements); err != nil {
		return VerifiedFilter{}, err
	}
	if filterHash(data) != expectedHash {
		return VerifiedFilter{}, ErrHashMismatch
	}
	return VerifiedFilter{data: bytes.Clone(data)}, nil
}

func filterHash(data []byte) [32]byte {
	first := sha256.Sum256(data)
	return sha256.Sum256(first[:])
}

func decodeBasic(filter []byte, maxCount uint32) (uint32, []uint64, error) {
	if len(filter) > MaxFilterSize {
		return 0, nil, fmt.Errorf("%w: size exceeds %d bytes",
			ErrInvalidFilter, MaxFilterSize)
	}
	count, data, err := readCount(filter, maxCount)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrInvalidFilter, err)
	}
	values, err := decodeRice(data, count, basicP, maxValue(count))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrInvalidFilter, err)
	}
	return count, values, nil
}

func (a *Assembly) basicFilter() ([]byte, error) {
	if a.next != StageCount {
		return nil, ErrIncomplete
	}

	count := appendCount(nil, a.count)
	data, err := encodeRice(a.values, basicP, MaxFilterSize-len(count))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidFilter, err)
	}
	return append(count, data...), nil
}

func remainingBits(stage Stage) uint {
	return lowBits - digitBits*uint(stage)
}

func nibbleShift(i int) uint {
	return digitBits * uint(1-i%2)
}

// maxValue is the inclusive bound for nonempty BIP158 filters.
func maxValue(count uint32) uint64 {
	if count == 0 {
		return 0
	}
	return uint64(count)*basicM - 1
}

func refine(prefixes []uint64, data []byte, maximum uint64) ([]uint64, error) {
	if len(data) != (len(prefixes)+1)/2 {
		return nil, errors.New("wrong refinement length")
	}
	if len(prefixes)%2 != 0 && data[len(data)-1]&0x0f != 0 {
		return nil, errors.New("nonzero refinement padding")
	}

	// Equal prefixes may remain equal. If a refinement inverts their order,
	// no subsequent stage could restore the original sorted sequence.
	values := make([]uint64, len(prefixes))
	var previous uint64
	for i, prefix := range prefixes {
		nibble := (data[i/2] >> nibbleShift(i)) & 0x0f
		value := (prefix << digitBits) | uint64(nibble)
		if value > maximum {
			return nil, errors.New("mapped value outside filter range")
		}
		if value < previous {
			return nil, errors.New("refinement puts values out of order")
		}
		values[i] = value
		previous = value
	}
	return values, nil
}

func readCount(filter []byte, maxCount uint32) (uint32, []byte, error) {
	if len(filter) == 0 {
		return 0, nil, errors.New("missing CompactSize count")
	}

	prefix := filter[0]
	data := filter[1:]
	var count, minimum uint64
	switch prefix {
	case 0xff:
		if len(data) < 8 {
			return 0, nil, errors.New("truncated CompactSize count")
		}
		count = binary.LittleEndian.Uint64(data)
		data = data[8:]
		minimum = 1 << 32
	case 0xfe:
		if len(data) < 4 {
			return 0, nil, errors.New("truncated CompactSize count")
		}
		count = uint64(binary.LittleEndian.Uint32(data))
		data = data[4:]
		minimum = 1 << 16
	case 0xfd:
		if len(data) < 2 {
			return 0, nil, errors.New("truncated CompactSize count")
		}
		count = uint64(binary.LittleEndian.Uint16(data))
		data = data[2:]
		minimum = 0xfd
	default:
		count = uint64(prefix)
	}
	if count < minimum {
		return 0, nil, errors.New("noncanonical CompactSize count")
	}
	if count > uint64(maxCount) {
		return 0, nil, fmt.Errorf("count %d exceeds %d", count, maxCount)
	}
	return uint32(count), data, nil
}

// appendCount writes the shortest CompactSize for a count within the profile.
func appendCount(dst []byte, count uint32) []byte {
	switch {
	case count < 0xfd:
		return append(dst, byte(count))
	case count <= 0xffff:
		return binary.LittleEndian.AppendUint16(append(dst, 0xfd), uint16(count))
	default:
		return binary.LittleEndian.AppendUint32(append(dst, 0xfe), count)
	}
}
