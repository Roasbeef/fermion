// Package rangefilter implements a bounded experiment for a BIP158-style
// union over a contiguous range of blocks. Verification rebuilds the union
// from an independently trusted projection of those blocks and their spent
// outputs.
package rangefilter

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/txscript/v2"
)

const (
	// Version identifies the experimental serialized range filter profile.
	Version = 1

	// MaxBlocks bounds one inclusive range of consecutive blocks.
	MaxBlocks = 16

	// MaxElements bounds the number of unique scripts in a union.
	MaxElements = 100_000

	// MaxProjectionScripts and MaxProjectionBytes bound the raw source
	// projection, including duplicates and scripts excluded by BIP158.
	MaxProjectionScripts = 256 << 10
	MaxProjectionBytes   = 16 << 20

	// MaxFilterSize and MaxObjectSize bound the GCS and its enclosing object.
	MaxFilterSize = 256 << 10
	MaxObjectSize = MaxFilterSize + objectOverhead

	descriptorSize = 1 + 3*4 + 2*32
	headerSize     = descriptorSize + 4
	objectOverhead = headerSize + sha256.Size

	keyDomain        = "fermion/range-filter/key/v1\x00"
	commitmentDomain = "fermion/range-filter/commitment/v1\x00"
)

var (
	// ErrProjection indicates a malformed or oversized source projection.
	ErrProjection = errors.New("invalid range projection")

	// ErrObject indicates a malformed or oversized serialized object.
	ErrObject = errors.New("invalid range filter object")

	// ErrMismatch indicates that an object differs from the trusted
	// interval or from the GCS rebuilt from that interval's scripts.
	ErrMismatch = errors.New("range filter differs from trusted projection")

	// ErrUnverified indicates that a zero-value VerifiedRange was queried.
	ErrUnverified = errors.New("range filter is unverified")
)

// Block is the script projection of a single block. Outputs contains the
// block's raw output scripts. SpentPrevOutputs contains the raw scripts of
// previous outputs spent by non-coinbase inputs. The caller obtains all
// fields from authenticated blocks and trusted previous-output resolution.
// Hash and PrevHash use the internal byte order of a Bitcoin block hash.
type Block struct {
	Height           uint32
	Hash             [32]byte
	PrevHash         [32]byte
	Outputs          [][]byte
	SpentPrevOutputs [][]byte
}

// Descriptor identifies the inclusive block interval in a range filter.
// Network is the Bitcoin network magic.
type Descriptor struct {
	Network     uint32
	FirstHeight uint32
	LastHeight  uint32
	FirstHash   [32]byte
	LastHash    [32]byte
}

// Build serializes the union of BIP158 basic filter scripts for source.
// The object contains a versioned descriptor, a little-endian uint32 GCS
// length, the GCS and a domain-separated SHA256 commitment over all
// preceding bytes. Verification requires an independent source projection.
func Build(network uint32, source []Block) ([]byte, error) {
	descriptor, err := describe(network, source)
	if err != nil {
		return nil, err
	}
	header := descriptor.encode()
	_, data, err := union(source, rangeKey(header))
	if err != nil {
		return nil, err
	}

	object := make([]byte, 0, objectOverhead+len(data))
	object = append(object, header[:]...)
	object = binary.LittleEndian.AppendUint32(object, uint32(len(data)))
	object = append(object, data...)
	commitment := digest(commitmentDomain, object)
	return append(object, commitment[:]...), nil
}

// VerifiedRange holds a range filter checked against a trusted block
// projection. A zero value has no authenticated interval.
type VerifiedRange struct {
	descriptor Descriptor
	commitment [32]byte
	key        [gcs.KeySize]byte
	filter     *gcs.Filter
}

// Verify checks the serialized object against the union rebuilt from
// trustedSource. The caller independently authenticates that this
// projection covers every block and spent output in the requested interval.
func Verify(object []byte, network uint32, trustedSource []Block) (VerifiedRange, error) {
	if len(object) <= objectOverhead || len(object) > MaxObjectSize {
		return VerifiedRange{}, fmt.Errorf("%w: size %d", ErrObject, len(object))
	}
	if object[0] != Version {
		return VerifiedRange{}, fmt.Errorf("%w: version %d", ErrObject, object[0])
	}
	dataLen := binary.LittleEndian.Uint32(object[descriptorSize:headerSize])
	if dataLen != uint32(len(object)-objectOverhead) {
		return VerifiedRange{}, fmt.Errorf("%w: inconsistent GCS length", ErrObject)
	}
	end := len(object) - sha256.Size
	commitment := digest(commitmentDomain, object[:end])
	if !bytes.Equal(commitment[:], object[end:]) {
		return VerifiedRange{}, fmt.Errorf("%w: incorrect commitment", ErrObject)
	}

	descriptor, err := describe(network, trustedSource)
	if err != nil {
		return VerifiedRange{}, err
	}
	header := descriptor.encode()
	if !bytes.Equal(object[:descriptorSize], header[:]) {
		return VerifiedRange{}, fmt.Errorf("%w: interval", ErrMismatch)
	}

	key := rangeKey(header)
	filter, expected, err := union(trustedSource, key)
	if err != nil {
		return VerifiedRange{}, err
	}
	if !bytes.Equal(object[headerSize:end], expected) {
		return VerifiedRange{}, fmt.Errorf("%w: GCS bytes", ErrMismatch)
	}
	return VerifiedRange{
		descriptor: descriptor,
		commitment: commitment,
		key:        key,
		filter:     filter,
	}, nil
}

// Descriptor returns the verified interval and whether Verify produced it.
func (r VerifiedRange) Descriptor() (Descriptor, bool) {
	return r.descriptor, r.filter != nil
}

// Commitment returns the verified serialized commitment.
func (r VerifiedRange) Commitment() ([32]byte, bool) {
	return r.commitment, r.filter != nil
}

// MatchAny reports whether the authenticated union may match a script.
// Only a false result with nil error establishes a negative for this
// interval. An unverified object or a matching error returns true.
func (r VerifiedRange) MatchAny(scripts [][]byte) (bool, error) {
	if r.filter == nil {
		return true, ErrUnverified
	}
	match, err := r.filter.MatchAny(r.key, scripts)
	return match || err != nil, err
}

func describe(network uint32, blocks []Block) (Descriptor, error) {
	if len(blocks) == 0 || len(blocks) > MaxBlocks {
		return Descriptor{}, fmt.Errorf("%w: block count %d", ErrProjection, len(blocks))
	}
	first := blocks[0]
	last := blocks[len(blocks)-1]
	if first.Height > math.MaxUint32-uint32(len(blocks)-1) {
		return Descriptor{}, fmt.Errorf("%w: height overflow", ErrProjection)
	}
	for i := 1; i < len(blocks); i++ {
		if blocks[i].Height != first.Height+uint32(i) || blocks[i].PrevHash != blocks[i-1].Hash {
			return Descriptor{}, fmt.Errorf("%w: block %d does not extend its predecessor",
				ErrProjection, i)
		}
	}
	return Descriptor{
		Network:     network,
		FirstHeight: first.Height,
		LastHeight:  last.Height,
		FirstHash:   first.Hash,
		LastHash:    last.Hash,
	}, nil
}

func (d Descriptor) encode() [descriptorSize]byte {
	var encoded [descriptorSize]byte
	encoded[0] = Version
	binary.LittleEndian.PutUint32(encoded[1:5], d.Network)
	binary.LittleEndian.PutUint32(encoded[5:9], d.FirstHeight)
	binary.LittleEndian.PutUint32(encoded[9:13], d.LastHeight)
	copy(encoded[13:45], d.FirstHash[:])
	copy(encoded[45:], d.LastHash[:])
	return encoded
}

func rangeKey(descriptor [descriptorSize]byte) [gcs.KeySize]byte {
	full := digest(keyDomain, descriptor[:])
	return [gcs.KeySize]byte(full[:gcs.KeySize])
}

func digest(domain string, data []byte) [sha256.Size]byte {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write(data)
	return [sha256.Size]byte(h.Sum(nil))
}

func union(source []Block, key [gcs.KeySize]byte) (*gcs.Filter, []byte, error) {
	var rawCount, rawBytes int
	var items [][]byte
	seen := make(map[string]struct{})
	for _, block := range source {
		groups := [2][][]byte{block.Outputs, block.SpentPrevOutputs}
		for group, scripts := range groups {
			if len(scripts) > MaxProjectionScripts-rawCount {
				return nil, nil, fmt.Errorf("%w: too many source scripts", ErrProjection)
			}
			rawCount += len(scripts)
			for _, script := range scripts {
				if len(script) > MaxProjectionBytes-rawBytes {
					return nil, nil, fmt.Errorf("%w: too many source bytes", ErrProjection)
				}
				rawBytes += len(script)

				// BIP158 includes nonempty previous-output scripts and
				// nonempty output scripts that do not start with OP_RETURN.
				if len(script) == 0 || (group == 0 && script[0] == txscript.OP_RETURN) {
					continue
				}
				if _, ok := seen[string(script)]; ok {
					continue
				}
				if len(items) == MaxElements {
					return nil, nil, fmt.Errorf("%w: too many unique scripts", ErrProjection)
				}
				seen[string(script)] = struct{}{}
				items = append(items, script)
			}
		}
	}

	filter, err := gcs.BuildGCSFilter(builder.DefaultP, builder.DefaultM, key, items)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: build GCS: %v", ErrProjection, err)
	}
	data, err := filter.NBytes()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: serialize GCS: %v", ErrProjection, err)
	}
	if len(data) > MaxFilterSize {
		return nil, nil, fmt.Errorf("%w: GCS exceeds %d bytes", ErrProjection, MaxFilterSize)
	}
	return filter, data, nil
}
