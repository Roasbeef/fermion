// Package checkpoint authenticates the first stage of a basic filter against
// a separately pinned, immutable catalog of filter decompositions.
package checkpoint

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/progressive"
)

const (
	headerSize = 12
	recordSize = 3 * chainhash.HashSize
	MaxRecords = 4096
	MaxSize = headerSize + MaxRecords*recordSize
)

const (
	stageDomain = "cfilter-stage0/v1\x00"
	catalogDomain = "cfilter-catalog/v1\x00"
)

// Root is a catalog commitment in raw digest order.
type Root [chainhash.HashSize]byte

func (r Root) String() string {
	return hex.EncodeToString(r[:])
}

// ParseRoot accepts exactly one raw hexadecimal catalog commitment.
func ParseRoot(s string) (Root, error) {
	var root Root
	if len(s) != hex.EncodedLen(len(root)) {
		return root, errors.New("expected a 64-digit catalog root")
	}
	_, err := hex.Decode(root[:], []byte(s))
	return root, err
}

// Source pairs a block identity with the canonical BIP158 filter for that block.
// The caller supplies these from its accepted chain.
type Source struct {
	Block chainhash.Hash
	Basic []byte
}

type record struct {
	block chainhash.Hash
	basic chainhash.Hash
	stage chainhash.Hash
}

// Catalog is an immutable collection of verified records. Its zero value misses
// every lookup.
type Catalog struct {
	records []record
}

// Stage0Commitment looks up independently supplied evidence for an early miss.
func (c *Catalog) Stage0Commitment(block chainhash.Hash) (chainhash.Hash, chainhash.Hash, bool) {
	if c != nil {
		i := sort.Search(len(c.records), func(i int) bool {
			return bytes.Compare(c.records[i].block[:], block[:]) >= 0
		})
		if i < len(c.records) && c.records[i].block == block {
			return c.records[i].basic, c.records[i].stage, true
		}
	}
	return chainhash.Hash{}, chainhash.Hash{}, false
}

// DigestStage0 binds stage zero to its raw block hash and complete filter.
func DigestStage0(block, basic chainhash.Hash, count uint32, data []byte) chainhash.Hash {
	var input bytes.Buffer
	input.WriteString(stageDomain)
	input.Write(block[:])
	input.Write(basic[:])
	_ = wire.WriteVarInt(&input, 0, uint64(count))
	input.Write(data)
	return chainhash.DoubleHashH(input.Bytes())
}

func supported(net wire.BitcoinNet) bool {
	return net == wire.TestNet || net == wire.SimNet
}

func catalogRoot(raw []byte) Root {
	buf := make([]byte, 0, len(catalogDomain)+len(raw))
	buf = append(buf, catalogDomain...)
	buf = append(buf, raw...)
	return Root(chainhash.DoubleHashH(buf))
}

// Build derives each checkpoint from a canonical basic filter. It publishes a
// catalog only after all filters and block identities pass validation.
func Build(net wire.BitcoinNet, sources []Source) ([]byte, Root, error) {
	if !supported(net) || len(sources) == 0 || len(sources) > MaxRecords {
		return nil, Root{}, errors.New("invalid checkpoint network or record count")
	}

	records := make([]record, len(sources))
	for i, source := range sources {
		count, stages, err := progressive.Split(source.Basic)
		if err != nil {
			return nil, Root{}, fmt.Errorf("block %s: %w", source.Block, err)
		}
		basic := chainhash.DoubleHashH(source.Basic)
		records[i] = record{
			block: source.Block, basic: basic,
			stage: DigestStage0(source.Block, basic, count, stages[0]),
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return bytes.Compare(records[i].block[:], records[j].block[:]) < 0
	})

	raw := make([]byte, headerSize, headerSize+recordSize*len(records))
	copy(raw, "FC01")
	binary.LittleEndian.PutUint32(raw[4:8], uint32(net))
	binary.LittleEndian.PutUint32(raw[8:12], uint32(len(records)))
	for i, rec := range records {
		if i > 0 && rec.block == records[i-1].block {
			return nil, Root{}, errors.New("duplicate block in catalog")
		}
		raw = append(raw, rec.block[:]...)
		raw = append(raw, rec.basic[:]...)
		raw = append(raw, rec.stage[:]...)
	}
	return raw, catalogRoot(raw), nil
}

// Open verifies the root, network and canonical representation before yielding
// a lookup object. It retains no references into caller-owned bytes.
func Open(net wire.BitcoinNet, expected Root, raw []byte) (*Catalog, error) {
	if !supported(net) || len(raw) < headerSize || len(raw) > MaxSize {
		return nil, errors.New("invalid checkpoint network or catalog size")
	}
	count := binary.LittleEndian.Uint32(raw[8:12])
	if string(raw[:4]) != "FC01" || binary.LittleEndian.Uint32(raw[4:8]) != uint32(net) ||
		count == 0 || count > MaxRecords || len(raw) != headerSize+recordSize*int(count) {
		return nil, errors.New("invalid checkpoint header")
	}
	if catalogRoot(raw) != expected {
		return nil, errors.New("catalog root mismatch")
	}

	records := make([]record, count)
	for i := range records {
		offset := headerSize + i*recordSize
		r := &records[i]
		copy(r.block[:], raw[offset:offset+32])
		copy(r.basic[:], raw[offset+32:offset+64])
		copy(r.stage[:], raw[offset+64:offset+96])
		if i > 0 && bytes.Compare(records[i-1].block[:], r.block[:]) >= 0 {
			return nil, errors.New("catalog block hashes out of order")
		}
	}
	return &Catalog{records: records}, nil
}
