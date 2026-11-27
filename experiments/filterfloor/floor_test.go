package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	mrand "math/rand/v2"
	"os"
	"testing"

	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

// script builds a standard script of the given class from a counter.
func script(k kind, n uint32) []byte {
	seed := chainhash.DoubleHashB([]byte{
		byte(k), byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24),
	})
	switch k {
	case kindP2PKH:
		return append(append([]byte{0x76, 0xa9, 20}, seed[:20]...),
			0x88, 0xac)
	case kindP2SH:
		return append(append([]byte{0xa9, 20}, seed[:20]...), 0x87)
	case kindP2WPKH:
		return append([]byte{0x00, 20}, seed[:20]...)
	case kindP2WSH:
		return append([]byte{0x00, 32}, seed...)
	case kindP2TR:
		return append([]byte{0x51, 32}, seed...)
	default:
		return append([]byte{0x52, 3}, seed[:3]...)
	}
}

// TestClassify checks every class and that the flavors partition them
// as the source's filter sets do.
func TestClassify(t *testing.T) {
	for k := kind(0); k < numKinds; k++ {
		if got := classify(script(k, 1)); got != k {
			t.Fatalf("%s classified as %s", kindNames[k], kindNames[got])
		}
	}
	for flavor, want := range map[string][]kind{
		"segwit": {kindP2WPKH, kindP2WSH, kindP2TR},
		"p2wpkh": {kindP2WPKH}, "p2wsh": {kindP2WSH}, "p2tr": {kindP2TR},
	} {
		for k := kind(0); k < numKinds; k++ {
			in := false
			for _, w := range want {
				in = in || w == k
			}
			if inFlavor(flavor, k) != in {
				t.Fatalf("%s membership of %s", flavor, kindNames[k])
			}
		}
	}
}

// fixtureBlock builds a small block, its spent-output list and the
// filters an honest source would serve for it.
func fixtureBlock(t *testing.T) (raw, spent, basic []byte, served [4][]byte) {
	t.Helper()
	msg := wire.NewMsgBlock(&wire.BlockHeader{Version: 2, Nonce: 7})
	coinbase := wire.NewMsgTx(2)
	coinbase.AddTxIn(wire.NewTxIn(
		&wire.OutPoint{Index: math.MaxUint32}, []byte{1, 2}, nil,
	))
	coinbase.AddTxOut(wire.NewTxOut(50, script(kindP2TR, 1)))
	coinbase.AddTxOut(wire.NewTxOut(0, []byte{0x6a, 2, 9, 9}))
	if err := msg.AddTransaction(coinbase); err != nil {
		t.Fatal(err)
	}

	// The second transaction spends two outputs of one script and pays
	// that script again, so the element is both spent and created.
	spend := wire.NewMsgTx(2)
	for i := range uint32(3) {
		spend.AddTxIn(wire.NewTxIn(&wire.OutPoint{Index: i}, nil, nil))
	}
	spend.AddTxOut(wire.NewTxOut(1, script(kindP2WPKH, 1)))
	spend.AddTxOut(wire.NewTxOut(2, script(kindP2WSH, 1)))
	spend.AddTxOut(wire.NewTxOut(3, script(kindP2PKH, 1)))
	if err := msg.AddTransaction(spend); err != nil {
		t.Fatal(err)
	}
	prev := [][]byte{
		script(kindP2WPKH, 1), script(kindP2WPKH, 1), script(kindP2SH, 1),
	}

	var buf bytes.Buffer
	if err := msg.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	type out struct {
		ScriptPubKey map[string]string `json:"scriptPubKey"`
	}
	lists := [][]out{{}, {}}
	for _, s := range prev {
		lists[1] = append(lists[1], out{map[string]string{
			"hex": hex.EncodeToString(s),
		}})
	}
	spent, err := json.Marshal(lists)
	if err != nil {
		t.Fatal(err)
	}

	filter, err := builder.BuildBasicFilter(msg, prev)
	if err != nil {
		t.Fatal(err)
	}
	if basic, err = filter.NBytes(); err != nil {
		t.Fatal(err)
	}
	hash := msg.BlockHash()
	for i, flavor := range flavors {
		b := builder.WithKeyHash(&hash)
		for _, s := range append([][]byte{
			script(kindP2TR, 1), script(kindP2WPKH, 1),
			script(kindP2WSH, 1), script(kindP2PKH, 1),
		}, prev...) {
			if inFlavor(flavor, classify(s)) {
				b.AddEntry(s)
			}
		}
		f, err := b.Build()
		if err != nil {
			t.Fatal(err)
		}
		if served[i], err = f.NBytes(); err != nil {
			t.Fatal(err)
		}
	}

	return buf.Bytes(), spent, basic, served
}

// TestDigestMatchesSourceFilters accepts honest inputs and rejects a
// changed filter, a changed flavor and a short spent-output list.
func TestDigestMatchesSourceFilters(t *testing.T) {
	raw, spent, basic, served := fixtureBlock(t)
	b, err := digest(5, raw, spent, basic, served)
	if err != nil {
		t.Fatal(err)
	}

	// Five distinct scripts: the OP_RETURN output is excluded and the
	// twice-spent script counts once.
	if b.txs != 2 || b.outputs != 4 || b.inputs != 3 ||
		len(b.elements) != 5 {

		t.Fatalf("unexpected digest: %+v", b)
	}
	both, spentOnly := 0, 0
	for _, e := range b.elements {
		if e.created && e.spent {
			both++
		}
		if !e.created {
			spentOnly++
		}
	}
	if both != 1 || spentOnly != 1 {
		t.Fatalf("%d created and spent, %d spent only", both, spentOnly)
	}

	bad := bytes.Clone(basic)
	bad[len(bad)-1] ^= 1
	if _, err := digest(5, raw, spent, bad, served); !errors.Is(
		err, errMismatch,
	) {
		t.Fatalf("accepted a different basic filter: %v", err)
	}
	wrong := served
	wrong[3] = bytes.Clone(served[0])
	if _, err := digest(5, raw, spent, basic, wrong); !errors.Is(
		err, errMismatch,
	) {
		t.Fatalf("accepted a different flavor filter: %v", err)
	}
	if _, err := digest(5, raw, []byte("[[],[]]"), basic, served); !errors.Is(
		err, errMismatch,
	) {
		t.Fatalf("accepted a short spent list: %v", err)
	}
	if _, err := digest(5, raw, []byte("[[]]"), basic, served); !errors.Is(
		err, errMismatch,
	) {
		t.Fatalf("accepted a missing transaction: %v", err)
	}
}

// syntheticBlocks builds blocks of random elements. A share of each
// block's elements repeats from a shared pool, so unions deduplicate.
func syntheticBlocks(n, perBlock int, reuse float64) []*block {
	rng := mrand.New(mrand.NewPCG(11, 13))
	pool := make([]uint64, 5000)
	for i := range pool {
		pool[i] = rng.Uint64()
	}
	blocks := make([]*block, n)
	for i := range blocks {
		b := &block{height: i, bytes: 1_500_000, basicBytes: 1}
		b.hash[0], b.hash[1] = byte(i), byte(i>>8)
		seen := map[uint64]bool{}
		for len(b.elements) < perBlock {
			id := rng.Uint64()
			if rng.Float64() < reuse {
				id = pool[rng.IntN(len(pool))]
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			b.elements = append(b.elements, element{
				id: id, kind: kind(id % uint64(numKinds)),
				created: rng.IntN(2) == 0, spent: true,
			})
		}
		blocks[i] = b
	}

	return blocks
}

// TestDedupCurve checks the union ratio on sets with known overlap.
func TestDedupCurve(t *testing.T) {
	rows := dedupCurve(syntheticBlocks(2016, 200, 0))
	for _, row := range rows {
		if math.Abs(row.AllRatio-1) > 1e-9 {
			t.Fatalf("disjoint blocks deduplicated at %d: %f",
				row.RangeBlocks, row.AllRatio)
		}
	}

	rows = dedupCurve(syntheticBlocks(2016, 200, 0.25))
	if rows[0].AllRatio != 1 {
		t.Fatalf("single blocks deduplicated: %f", rows[0].AllRatio)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].AllRatio > rows[i-1].AllRatio {
			t.Fatalf("ratio rose at %d blocks", rows[i].RangeBlocks)
		}
	}

	// A quarter of the elements come from a pool of five thousand
	// scripts, so a long union keeps about three quarters of the total.
	if last := rows[len(rows)-1].AllRatio; last < 0.74 || last > 0.78 {
		t.Fatalf("full-window ratio %f", last)
	}
}

// TestFilterSizesFollowPrecision checks real filter sizes against the
// Golomb-Rice cost of about P + 2 bits per element.
func TestFilterSizesFollowPrecision(t *testing.T) {
	blocks := syntheticBlocks(8, 5000, 0)
	sizes, err := perBlockSizes(blocks)
	if err != nil {
		t.Fatal(err)
	}
	table := summarize(blocks, sizes)
	for p, precision := range precisions {
		bits := table.bytes[0][p] * 8 / table.elements[0]
		if bits < float64(precision)+1.5 || bits > float64(precision)+2.5 {
			t.Fatalf("P=%d costs %.2f bits per element", precision, bits)
		}
	}
	if modulus(basicP) != 784931 || modulus(10) != 1533 {
		t.Fatalf("unexpected moduli %d, %d", modulus(basicP), modulus(10))
	}
}

// TestTuningFollowsWalletSize checks that a larger wallet tunes to a
// higher precision and that no priced design beats its floor.
func TestTuningFollowsWalletSize(t *testing.T) {
	blocks := syntheticBlocks(1152, 2000, 0.1)
	result, err := analyzeBlocks(blocks)
	if err != nil {
		t.Fatal(err)
	}

	tuned := map[int]uint8{}
	for _, wallet := range result.Wallets {
		if wallet.HitRate != 0.001 {
			continue
		}
		for _, d := range wallet.Designs {
			if d.Selector != "all scripts" {
				continue
			}
			if d.Name == "one tuned filter per block" {
				tuned[wallet.Scripts] = d.Precision
				if d.OverFloor < 1 {
					t.Fatalf("%d scripts beat the floor: %f",
						wallet.Scripts, d.OverFloor)
				}
			}
			if d.RequestsPerYear == 0 != (d.Name ==
				"one filter per block at P=19" ||
				d.Name == "one tuned filter per block") {

				t.Fatalf("%s: %f wallet-dependent requests",
					d.Name, d.RequestsPerYear)
			}
		}
	}
	if !(tuned[1] < tuned[41] && tuned[41] <= tuned[1001]) {
		t.Fatalf("tuned precisions %v", tuned)
	}
}

// TestReplayFindsEveryBlock is the guard: no design may miss a block
// that holds a wallet script.
func TestReplayFindsEveryBlock(t *testing.T) {
	blocks := syntheticBlocks(320, 1500, 0.05)
	for _, sample := range [][2]int{{1, 1}, {41, 3}, {300, 40}} {
		got, err := runReplay(
			blocks, sample[0], sample[1], 12, 6, 16, 10, 7,
		)
		if err != nil {
			t.Fatal(err)
		}
		if got.TrueBlocks == 0 {
			t.Fatal("the sampled wallet has no history")
		}
		for _, r := range got.Results {
			if r.MissedBlocks != 0 {
				t.Fatalf("%v: %s missed %d blocks",
					sample, r.Design, r.MissedBlocks)
			}
			if r.BlocksFetched-r.FalseBlocks != got.TrueBlocks {
				t.Fatalf("%v: %s fetched %d true blocks of %d",
					sample, r.Design,
					r.BlocksFetched-r.FalseBlocks, got.TrueBlocks)
			}
		}

		// The staged design fetches a second filter exactly where
		// its first stage matched, which is never less often than a
		// block holds a wallet script.
		if got.Results[2].SecondFetches < got.TrueBlocks {
			t.Fatalf("%v: %d second fetches", sample,
				got.Results[2].SecondFetches)
		}
	}
}

// TestPeerQuery checks the batched read's size against its parts.
func TestPeerQuery(t *testing.T) {
	q := pricePeerQuery(41, 12.8e6)

	// 12.8 million scripts fill one million 1 KiB rows.
	if q.TableBytes != 1_000_000*1024+(2<<20-2)*32 {
		t.Fatalf("table is %d bytes", q.TableBytes)
	}
	if q.TransferBytes < 185*2*1024 || q.TransferBytes > 185*2*2048 {
		t.Fatalf("transfer is %d bytes", q.TransferBytes)
	}
	if q.PeerScanBytes < 5*q.TableBytes ||
		q.PeerScanBytes > 9*q.TableBytes {

		t.Fatalf("scan is %d bytes", q.PeerScanBytes)
	}
	if got := pricePeerQuery(1001, 12.8e6); got.PeerScanBytes >
		q.PeerScanBytes*5/4 {

		t.Fatal("the scan grew with the wallet")
	}
}

// TestReceiptCoversPinnedWindow ties the checked-in receipt to the pinned
// window and to a complete filter cross-check and replay guard.
func TestReceiptCoversPinnedWindow(t *testing.T) {
	raw, err := os.ReadFile("receipt.json")
	if err != nil {
		t.Fatal(err)
	}
	var got receipt
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.FirstHeight != firstHeight || got.LastHeight != lastHeight ||
		got.LastHash != pinnedLastHash {

		t.Fatalf("receipt covers %d to %d ending %s",
			got.FirstHeight, got.LastHeight, got.LastHash)
	}
	if got.VerifiedBasicFilters != windowBlocks ||
		got.VerifiedFlavorFilters != windowBlocks*len(flavors) {

		t.Fatalf("verified %d basic and %d flavor filters",
			got.VerifiedBasicFilters, got.VerifiedFlavorFilters)
	}
	if len(got.Replays) == 0 {
		t.Fatal("no replay recorded")
	}
	for _, replay := range got.Replays {
		for _, result := range replay.Results {
			if result.MissedBlocks != 0 {
				t.Fatalf("%s missed %d blocks",
					result.Design, result.MissedBlocks)
			}
		}
	}
}
