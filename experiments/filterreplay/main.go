// Command filterreplay compares compact-filter transfer sizes on a pinned
// mainnet bootstrap and deterministic, synthetic wallet watch sets.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/bits"
	"os"

	"github.com/aead/siphash"
	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/extract"
	"github.com/roasbeef/fermion/progressive"
	"github.com/roasbeef/fermion/rangefilter"
)

const (
	bootstrapHash = "2e0e722d5ebe84dbc2155d343ed805cab647cbf3a45c1e3ee39b2175439fdd6e"
	shortHash     = "f015198034c1615ad07d10f2a432f3106b67879f5f2ad33bebf3309e1192cc4a"
)

type block struct {
	projection        rangefilter.Block
	chainFilterHeader chainhash.Hash
	hash              chainhash.Hash
	basic             []byte
	filter            *gcs.Filter
	n                 uint32
	stages            [progressive.StageCount][]byte
	values            []uint64
	// Serialized witness block p2p envelope, measured by the actual encoder.
	bodyBytes int
}

func load(raw []byte, end int) ([]block, error) {
	reader := bytes.NewReader(raw)
	unspent := make(map[wire.OutPoint][]byte)
	var previous, filterHeader chainhash.Hash
	blocks := make([]block, 0, end+1)
	for height := 0; height <= end; height++ {
		rawBlock, err := extract.ReadBlockRecord(reader, wire.MainNet)
		if err != nil {
			return nil, fmt.Errorf("read height %d: %w", height, err)
		}
		body := bytes.NewReader(rawBlock)
		var msg wire.MsgBlock
		if err := msg.Deserialize(body); err != nil || body.Len() != 0 {
			return nil, fmt.Errorf("decode block %d", height)
		}
		hash := msg.BlockHash()
		if msg.Header.PrevBlock != previous || (height == 0 && hash != *chaincfg.MainNetParams.GenesisHash) {
			return nil, fmt.Errorf("wrong branch at %d", height)
		}
		wrapped := btcutil.NewBlock(&msg)
		if err := blockchain.CheckBlockSanity(wrapped, chaincfg.MainNetParams.PowLimit, blockchain.NewMedianTime()); err != nil {
			return nil, fmt.Errorf("block %d: %w", height, err)
		}
		projection := rangefilter.Block{Height: uint32(height), Hash: hash, PrevHash: previous}
		previous = hash
		for _, tx := range msg.Transactions {
			if !blockchain.IsCoinBaseTx(tx) {
				for _, in := range tx.TxIn {
					prev, ok := unspent[in.PreviousOutPoint]
					if !ok {
						return nil, fmt.Errorf("unresolved prevout at %d", height)
					}
					projection.SpentPrevOutputs = append(projection.SpentPrevOutputs, prev)
					delete(unspent, in.PreviousOutPoint)
				}
			}
			txid := tx.TxHash()
			for position, output := range tx.TxOut {
				projection.Outputs = append(projection.Outputs, output.PkScript)
				outpoint := wire.OutPoint{Hash: txid, Index: uint32(position)}
				unspent[outpoint] = output.PkScript
			}
		}
		filter, err := builder.BuildBasicFilter(&msg, projection.SpentPrevOutputs)
		if err != nil {
			return nil, err
		}
		basic, err := filter.NBytes()
		if err != nil {
			return nil, err
		}
		filterHeader, err = builder.MakeHeaderForFilter(filter, filterHeader)
		if err != nil {
			return nil, err
		}
		n, stages, err := progressive.Split(basic)
		if err != nil {
			return nil, err
		}
		var assembly progressive.Assembly
		for stage, data := range stages {
			if err := assembly.Add(progressive.Stage(stage), n, data); err != nil {
				return nil, err
			}
		}
		if _, err := assembly.Verify(chainhash.DoubleHashH(basic)); err != nil {
			return nil, err
		}
		values, err := decodeMapped(basic, n)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block{projection, filterHeader, hash, basic, filter, n, stages, values, frame(&msg)})
	}
	return blocks, nil
}

// decodeMapped decodes the already verified ordinary BIP158 value list,
// used only to derive ideal survivor masks for the staged byte model.
func decodeMapped(raw []byte, count uint32) ([]uint64, error) {
	r := bytes.NewReader(raw)
	n, err := wire.ReadVarInt(r, wire.ProtocolVersion)
	if err != nil || n != uint64(count) {
		return nil, fmt.Errorf("wrong filter count")
	}
	data := raw[len(raw)-r.Len():]
	pos := 0
	read := func() uint64 {
		defer func() { pos++ }()
		if pos >= 8*len(data) {
			return 0
		}
		return uint64(data[pos/8] >> (7 - uint(pos%8)) & 1)
	}
	var value uint64
	values := make([]uint64, count)
	for i := range values {
		var quotient, remainder uint64
		for read() != 0 {
			quotient++
		}
		for range builder.DefaultP {
			remainder = remainder<<1 | read()
		}
		value += quotient<<builder.DefaultP | remainder
		values[i] = value
		if pos > 8*len(data) {
			return nil, fmt.Errorf("short BIP158 stream")
		}
	}
	return values, nil
}

func frame(msg wire.Message) int {
	n, err := wire.WriteMessageWithEncodingN(io.Discard, msg, wire.ProtocolVersion, wire.MainNet, wire.WitnessEncoding)
	if err != nil {
		panic(err)
	} // Only internally constructed messages reach this function.
	return n
}

func candidacies(b block, watches [][]byte) [4]bool {
	key := builder.DeriveKey(&b.hash)
	size := uint64(b.n) * builder.DefaultM
	var matches [4]bool
	for _, script := range watches {
		mapped, _ := bits.Mul64(siphash.Sum64(script, &key), size)
		for stage := 0; stage < 4; stage++ {
			shift := uint(12 - stage*4)
			lo, hi := 0, len(b.values)
			for lo < hi {
				mid := lo + (hi-lo)/2
				if b.values[mid]>>shift < mapped>>shift {
					lo = mid + 1
				} else {
					hi = mid
				}
			}
			matches[stage] = matches[stage] || (lo < len(b.values) && b.values[lo]>>shift == mapped>>shift)
		}
	}
	return matches
}

func watchSet(blocks []block, count, include int) [][]byte {
	watches := make([][]byte, 0, count)
	seen := make(map[string]bool)
	for i := range include {
		// Select spread-out block outputs. Script reuse can introduce
		// additional hits, which the exact script oracle counts.
		start := (i + 1) * len(blocks) / (include + 1)
		for offset := range len(blocks) {
			outputs := blocks[(start+offset)%len(blocks)].projection.Outputs
			for _, script := range outputs {
				if len(script) != 0 && script[0] != 0x6a && !seen[string(script)] {
					watches = append(watches, script)
					seen[string(script)] = true
					break
				}
			}
			if len(watches) == i+1 {
				break
			}
		}
	}
	for i := len(watches); i < count; i++ {
		data := binary.BigEndian.AppendUint64([]byte("fermion/replay/watch/v1"), uint64(i))
		digest := sha256.Sum256(data)
		watches = append(watches, append([]byte{0, 32}, digest[:]...))
	}
	return watches
}

type row struct {
	Horizon                  int
	Watches                  int
	Planted                  int
	TrueBlocks               int
	ClassicFalsePositives    int
	StageSurvivors           [4]int
	RangePositives           int
	RangeBlockFalsePositives int
	RangeBlockBytes          Transfer
	RangeFalsePositives      int
	BlockBytes               Transfer
	ColdMetadata             Transfer
	Classic                  Transfer
	Singleton                Transfer
	Grouped                  Transfer
	GroupedAll               Transfer
	Range                    Transfer
	ClassicRounds            int
	SingletonRounds          int
	GroupedRounds            int
	RangeRefineFilters       int
	RangeRounds              int
	DeflateInputBytes        int
	DeflateBasicBytes        int
}

type Transfer struct{ Upload, Download int }

func (t Transfer) add(b Transfer) Transfer {
	return Transfer{t.Upload + b.Upload, t.Download + b.Download}
}

func main() {
	fixture := flag.String("fixture", "extract/testdata/mainnet-0-171.dat", "pinned btcd mainnet bootstrap or checked-in prefix")
	end := flag.Int("end", 171, "inclusive stop (16–14131)")
	flag.Parse()
	if err := run(*fixture, *end, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, end int, output io.Writer) error {
	if end < 15 || end > 14131 {
		return fmt.Errorf("end must be in [15,14131]")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	if digest != bootstrapHash && digest != shortHash {
		return fmt.Errorf("unrecognized input sha256 %s", digest)
	}
	blocks, err := load(raw, end)
	if err != nil {
		return err
	}
	result := struct {
		FixtureSHA256 string
		StopHeight    int
		StopHash      string
		Rows          []row
	}{digest, end, blocks[len(blocks)-1].hash.String(), nil}
	for _, horizon := range []int{16, 128, 1024, 8192} {
		if horizon > len(blocks) {
			break
		}
		start := len(blocks) - horizon
		var prior chainhash.Hash
		if start > 0 {
			prior = blocks[start-1].chainFilterHeader
		}
		cases, err := compare(blocks[start:], prior)
		if err != nil {
			return err
		}
		result.Rows = append(result.Rows, cases...)
	}
	enc := json.NewEncoder(output)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}
