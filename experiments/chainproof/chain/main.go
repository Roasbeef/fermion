// The chain command runs the header step natively over every mainnet header
// from genesis to a pinned tip and writes a receipt. It is the oracle for
// the statement: each of the chain's retargets has to reproduce the target
// the next header carries, and the chainwork has to equal both a sum kept
// with math/big and the values Bitcoin Core publishes for three blocks.
//
// The headers come from block-dn's bulk files, which this command fetches
// into a directory outside the repository when they are missing. Nothing in
// them is trusted: the first header is compared with the genesis hash and
// the last with the hash the filter floor experiment pins.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/roasbeef/fermion/chainproof"
)

const (
	// tipHeight is the last block of epoch 484, and tipHash its hash in
	// display order.
	tipHeight = 977_759
	tipHash   = "000000000000000000014c898e899640328b6cfc5df246cda690e84cedb3ddbf"

	genesisHash = "000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f"

	// fileHeaders is the number of headers in one bulk file.
	fileHeaders = 100_000

	// firstAnchor and anchorHeight are the blocks before epochs 483 and
	// 484.
	firstAnchor  = 483*chainproof.EpochBlocks - 1
	anchorHeight = 484*chainproof.EpochBlocks - 1
)

// published lists the assume-valid block and minimum chainwork of three
// Bitcoin Core releases, from src/kernel/chainparams.cpp at each tag. The
// release process sets both from the same block.
var published = []checkpoint{
	{
		Release: "v28.0", Height: 856_760,
		Hash: "000000000000000000011c5890365bdbe5d25b97ce0057589acaef4f1a57263f",
		Work: "000000000000000000000000000000000000000088e186b70e0862c193ec44d6",
	},
	{
		Release: "v29.0", Height: 886_157,
		Hash: "00000000000000000001b658dd1120e82e66d2790811f89ede9742ada3ed6d77",
		Work: "0000000000000000000000000000000000000000b1f3b93b65b16d035a82be84",
	},
	{
		Release: "v30.0", Height: 912_683,
		Hash: "00000000000000000000611fd22f2df7c8fbd0688745c3a6c3bb5109cc2a12cb",
		Work: "0000000000000000000000000000000000000000dee8e2a309ad8a9820433c68",
	},
}

type checkpoint struct {
	Release string `json:"bitcoin_core_release"`
	Height  uint32 `json:"height"`
	Hash    string `json:"hash"`
	Work    string `json:"chainwork"`
}

type anchor struct {
	Height    uint32 `json:"height"`
	Hash      string `json:"hash"`
	Work      string `json:"chainwork"`
	Bits      string `json:"compact_target"`
	EpochTime uint32 `json:"epoch_first_timestamp"`
}

type receipt struct {
	Source        string       `json:"source"`
	HeadersSHA256 string       `json:"headers_sha256"`
	GenesisHash   string       `json:"genesis_hash"`
	TipHeight     uint32       `json:"tip_height"`
	TipHash       string       `json:"tip_hash"`
	Work          string       `json:"chainwork"`
	Bits          string       `json:"compact_target"`
	EpochTime     uint32       `json:"epoch_first_timestamp"`
	MaxTime       uint32       `json:"largest_timestamp"`
	Retargets     int          `json:"retargets_checked"`
	Leaves        uint32       `json:"committed_block_hashes"`
	HeaderRoot    string       `json:"header_root"`
	StateDigest   string       `json:"state_digest"`
	StateBytes    int          `json:"encoded_state_bytes"`
	Published     []checkpoint `json:"matched_bitcoin_core_values"`
	FirstAnchor   anchor       `json:"epoch_483_anchor"`
	Anchor        anchor       `json:"epoch_484_anchor"`
}

func main() {
	log.SetFlags(0)
	data := flag.String("data", "", "directory for the bulk header files")
	source := flag.String("source", "https://block-dn.org", "bulk file server")
	out := flag.String("out", "", "receipt path, standard output when empty")
	fixtures := flag.String("fixtures", "", "directory to write the test fixtures to")
	flag.Parse()
	if *data == "" || flag.NArg() != 0 {
		log.Fatal("usage: chain -data DIR [-source URL] [-out FILE] [-fixtures DIR]")
	}

	headers := load(*source, *data)
	header := func(height uint32) []byte {
		return headers[int(height)*chainproof.HeaderSize:][:chainproof.HeaderSize]
	}
	span := func(from, to uint32) []byte {
		return headers[int(from)*chainproof.HeaderSize : int(to+1)*chainproof.HeaderSize]
	}

	state, ok := chainproof.Genesis(header(0))
	if !ok || display(state.Tip) != genesisHash {
		log.Fatalf("the first header is not mainnet genesis: %s", display(state.Tip))
	}

	// The reference chainwork is kept apart from the state's own.
	reference := new(big.Int)
	height := uint32(0)
	addWork := func(to uint32) {
		for ; height <= to; height++ {
			reference.Add(reference, bigWork(bitsOf(header(height))))
		}
	}
	extend := func(to uint32) {
		if !state.Extend(span(state.Height+1, to)) {
			log.Fatalf("the header step rejected a header at or below %d", to)
		}
		addWork(to)
		var want [32]byte
		reference.FillBytes(want[:])
		if state.Work != want {
			log.Fatalf("chainwork at %d differs from the reference sum", to)
		}
	}

	start := time.Now()
	for _, point := range published {
		extend(point.Height)
		if display(state.Tip) != point.Hash || hex.EncodeToString(state.Work[:]) != point.Work {
			log.Fatalf("height %d differs from Bitcoin Core %s: %s %x",
				point.Height, point.Release, display(state.Tip), state.Work)
		}
	}
	extend(firstAnchor)
	first := anchorOf(&state)
	extend(anchorHeight)
	at := anchorOf(&state)
	extend(tipHeight)
	elapsed := time.Since(start)
	if display(state.Tip) != tipHash {
		log.Fatalf("the chain ends at %s", display(state.Tip))
	}

	sum := sha256.Sum256(headers)
	root := state.HeaderRoot()
	digest := state.Digest()
	result := receipt{
		Source:        *source + "/headers/N",
		HeadersSHA256: hex.EncodeToString(sum[:]),
		GenesisHash:   genesisHash,
		TipHeight:     state.Height,
		TipHash:       display(state.Tip),
		Work:          hex.EncodeToString(state.Work[:]),
		Bits:          fmt.Sprintf("%08x", state.Bits),
		EpochTime:     state.EpochTime,
		MaxTime:       state.MaxTime,
		Retargets:     tipHeight / chainproof.EpochBlocks,
		Leaves:        state.Leaves,
		HeaderRoot:    hex.EncodeToString(root[:]),
		StateDigest:   hex.EncodeToString(digest[:]),
		StateBytes:    len(state.Encode(nil)),
		Published:     published,
		FirstAnchor:   first,
		Anchor:        at,
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	encoded = append(encoded, '\n')
	if *out == "" {
		os.Stdout.Write(encoded)
	} else {
		check(os.WriteFile(*out, encoded, 0o644))
	}
	log.Printf("checked %d headers in %s", tipHeight, elapsed.Round(time.Millisecond))

	if *fixtures != "" {
		check(os.MkdirAll(*fixtures, 0o755))
		for name, end := range map[string]uint32{
			"epoch-483-context.bin": firstAnchor,
			"epoch-484-context.bin": anchorHeight,
		} {
			check(os.WriteFile(
				filepath.Join(*fixtures, name),
				span(end-chainproof.MedianSpan+1, end), 0o644,
			))
		}
		check(os.WriteFile(
			filepath.Join(*fixtures, "epoch-483-headers.bin"),
			span(firstAnchor+1, anchorHeight), 0o644,
		))
		check(os.WriteFile(
			filepath.Join(*fixtures, "retargets.bin"), retargets(header), 0o644,
		))
		check(os.WriteFile(
			filepath.Join(*fixtures, "first-headers.bin"), span(0, 11), 0o644,
		))
	}
}

// anchorOf records what a verifier pins to start a step at a state's tip.
func anchorOf(state *chainproof.State) anchor {
	return anchor{
		Height:    state.Height,
		Hash:      display(state.Tip),
		Work:      hex.EncodeToString(state.Work[:]),
		Bits:      fmt.Sprintf("%08x", state.Bits),
		EpochTime: state.EpochTime,
	}
}

// retargets returns one 16-byte record per epoch boundary up to the tip, read
// from the raw headers: the closing epoch's compact target, the timestamps
// of its first and last blocks, and the compact target of the block after.
func retargets(header func(uint32) []byte) []byte {
	var out []byte
	for h := uint32(chainproof.EpochBlocks); h <= tipHeight; h += chainproof.EpochBlocks {
		out = binary.LittleEndian.AppendUint32(out, bitsOf(header(h-1)))
		out = append(out, header(h - chainproof.EpochBlocks)[68:72]...)
		out = append(out, header(h - 1)[68:72]...)
		out = binary.LittleEndian.AppendUint32(out, bitsOf(header(h)))
	}
	return out
}

// load returns the headers from genesis through the tip, fetching each bulk
// file that is not in dir yet.
func load(source, dir string) []byte {
	check(os.MkdirAll(dir, 0o755))
	need := (tipHeight + 1) * chainproof.HeaderSize
	var headers []byte
	client := &http.Client{Timeout: 5 * time.Minute}
	for first := 0; first <= tipHeight; first += fileHeaders {
		path := filepath.Join(dir, fmt.Sprintf("headers-%d.bin", first))
		raw, err := os.ReadFile(path)
		if err != nil {
			url := fmt.Sprintf("%s/headers/%d", source, first)
			resp, err := client.Get(url)
			check(err)
			raw, err = io.ReadAll(io.LimitReader(resp.Body, 16<<20))
			resp.Body.Close()
			check(err)
			if resp.StatusCode != http.StatusOK {
				log.Fatalf("%s: %s", url, resp.Status)
			}
			check(os.WriteFile(path, raw, 0o644))
			log.Printf("fetched %s, %d bytes", url, len(raw))
		}
		want := min(fileHeaders*chainproof.HeaderSize, need-len(headers))
		if len(raw) < want {
			log.Fatalf("%s holds %d bytes, need %d", path, len(raw), want)
		}
		headers = append(headers, raw[:want]...)
	}
	return headers
}

func bitsOf(header []byte) uint32 {
	return binary.LittleEndian.Uint32(header[72:76])
}

// bigWork computes floor(2^256 / (target + 1)) with math/big, decoding the
// compact target on its own.
func bigWork(compact uint32) *big.Int {
	target := big.NewInt(int64(compact & 0x007fffff))
	target.Lsh(target, uint(8*(compact>>24-3)))
	one := big.NewInt(1)
	work := new(big.Int).Lsh(one, 256)
	return work.Quo(work, target.Add(target, one))
}

// display returns a hash in the byte order block explorers print.
func display(hash [32]byte) string {
	reversed := bytes.Clone(hash[:])
	slices.Reverse(reversed)
	return hex.EncodeToString(reversed)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
