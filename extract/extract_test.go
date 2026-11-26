package extract

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/archive"
)

const (
	mainnetParent = "00000000567e95797f93675ac23683ae3787b183bb36859c18d9220f3fa66a69"
	mainnetStop   = "00000000c9ec538cab7f38ef9c67a95742f56ab07b0a37c5be6b02808dbfb4e0"
	mainnetPrior  = "a51b17705801a341d297277fe5db42d08cc01aa2bad9feedf581fdea47263d4f"
	mainnetRoot   = "6f7a7e70320a21ba8dd2f4aa20f7adaf230b8e2d62b590cdfe4579a4546209b5"
	fundingTxID   = "0437cd7f8525ceed2324359c2d0ba26006d92d856a9c20fa0241106ee5a597c9"
	spendingTxID  = "f4184fc596403b9d638783cf57adfe4c75c605f6356fbc91338530e9831e9e16"
)

func TestMainnetInterval(t *testing.T) {
	blocks := loadBlocks(t, "mainnet-0-171.dat")
	if len(blocks) != 172 {
		t.Fatalf("want 172 fixture blocks, got %d", len(blocks))
	}
	timeSource := blockchain.NewMedianTime()
	for height, raw := range blocks {
		block := readBlock(t, raw)
		if err := blockchain.CheckBlockSanity(block, chaincfg.MainNetParams.PowLimit, timeSource); err != nil {
			t.Fatalf("btcd block sanity/proof of work at height %d: %v", height, err)
		}
	}

	funding := readBlock(t, blocks[9]).Transactions()[0]
	spending := readBlock(t, blocks[170]).Transactions()[1]
	outpoint := wire.OutPoint{Hash: parseHash(t, fundingTxID)}
	if *funding.Hash() != outpoint.Hash || *spending.Hash() != parseHash(t, spendingTxID) ||
		spending.MsgTx().TxIn[0].PreviousOutPoint != outpoint {

		t.Fatal("historical transaction vector mismatch")
	}
	view := blockchain.NewUtxoViewpoint()
	view.AddTxOut(funding, outpoint.Index, 9)
	if err := blockchain.ValidateTransactionScripts(spending, view, 0, nil, nil); err != nil {
		t.Fatalf("btcd historical spend script: %v", err)
	}

	prior := deriveMainnetPrior(t, blocks)
	coin := funding.MsgTx().TxOut[0]
	entry := prior.outputs[outpoint]
	if entry.Value != coin.Value || !bytes.Equal(entry.PkScript, coin.PkScript) ||
		len(prior.outputs) != 168 {

		t.Fatal("predecessor UTXO projection mismatch")
	}
	pin := mainnetInterval(t)
	snapshot, err := Build(prior, pin, blocks.source(0))
	if err != nil {
		t.Fatal(err)
	}
	root := snapshot.Root()
	t.Logf("prior=%x headers=%x rows=%x manifest=%x", pin.PriorRoot,
		snapshot.Manifest().Scope.HeadersRoot, snapshot.Manifest().RowsRoot, root)
	if root != parseDigest(t, mainnetRoot) {
		t.Fatalf("manifest root %x", root)
	}
	replay, err := Build(deriveMainnetPrior(t, blocks), pin, blocks.source(0))
	if err != nil || replay.Root() != root || !bytes.Equal(replay.Image(), snapshot.Image()) {
		t.Fatalf("replay changed the archive: %v", err)
	}

	fundingEvents := verifyHistory(t, snapshot, root, coin.PkScript)
	want := archive.Event{
		Locator:  archive.Locator(170)<<32 | 1,
		Kind:     archive.Spend,
		Outpoint: archive.Outpoint{TxID: outpoint.Hash},
	}
	if !slices.Contains(fundingEvents, want) {
		t.Fatalf("missing historical spend: %+v", fundingEvents)
	}
	for i, output := range spending.MsgTx().TxOut {
		want := archive.Event{
			Locator:  archive.Locator(170)<<32 | 1,
			Kind:     archive.Receive,
			Index:    uint32(i),
			Outpoint: archive.Outpoint{TxID: *spending.Hash(), Index: uint32(i)},
			Value:    uint64(output.Value),
		}
		if events := verifyHistory(t, snapshot, root, output.PkScript); !slices.Contains(events, want) {
			t.Fatalf("missing historical output %d: %+v", i, events)
		}
	}

	next, err := Replay(prior, pin, blocks.source(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := next.outputs[outpoint]; exists || prior.Commitment() != pin.PriorRoot {
		t.Fatal("replay failed to spend coin or mutated predecessor")
	}

	coins := make([]Coin, 0, len(prior.outputs))
	for key, out := range prior.outputs {
		coins = append(coins, Coin{OutPoint: key, Value: out.Value, Script: out.PkScript})
	}
	reordered, err := NewState(prior.genesis, prior.parent, uint32(prior.nextHeight), coins)
	if err != nil || reordered.Commitment() != pin.PriorRoot {
		t.Fatalf("unordered predecessor export disagrees: %v", err)
	}
	delete(reordered.outputs, outpoint)
	if got, err := Build(reordered, pin, blocks.source(0)); got != nil || !errors.Is(err, ErrBranch) {
		t.Fatalf("accepted incomplete UTXO state with original pin: %v", err)
	}
	pin.PriorRoot = reordered.Commitment()
	if got, err := Build(reordered, pin, blocks.source(0)); got != nil || !errors.Is(err, ErrMissingPrevout) {
		t.Fatalf("accepted incomplete UTXO state under its own pin: %v", err)
	}
}

func TestBTCDCompetingForks(t *testing.T) {
	blocks := loadBlocks(t, "btcd-0-4.dat")
	alternative := loadBlocks(t, "btcd-3a.dat")
	if len(blocks) != 5 || len(alternative) != 1 {
		t.Fatal("wrong fork fixture lengths")
	}
	parent := parseHash(t, "00000000952ccb1bf9b799fcd0cc654dd48363f76781f8b1c61dbf1696c39f97")
	prior := derivePrior(t, blocks, 2, parent)
	priorRoot := parseDigest(t, "c7042206b0717b693ef1eba01ed069c2ab627983e50755b6d889b3500e24dc2f")
	pinA := Pin{priorRoot, 3, parseHash(t, "00000000bc3589303953766cc9364130cb97bc3749bae170f476d45f1e23f850")}
	pinB := Pin{priorRoot, 3, parseHash(t, "00000000474284d20067a4d33f6a02284e6ef70764a3a26d6a5b9df52ef663dd")}
	main, err := Build(prior, pinA, blocks.source(0))
	if err != nil {
		t.Fatal(err)
	}
	fork, err := Build(prior, pinB, alternative.source(3))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("prior=%x branch A=%x branch B=%x", pinA.PriorRoot, main.Root(), fork.Root())
	if main.Root() != parseDigest(t, "63978faf7b030c2e065c1cd9b449edeadcbc37ebd08905ec62770975b0975e15") ||
		fork.Root() != parseDigest(t, "8409a08bca720650cb96cc72f31e777f67b8f170a5d485409a1acbbf3f670748") ||
		main.Manifest().Scope.HeadersRoot == fork.Manifest().Scope.HeadersRoot {
		t.Fatal("competing fork vectors disagree")
	}
	if err := archive.VerifyManifest(fork.Manifest(), main.Root()); !errors.Is(err, archive.ErrManifest) {
		t.Fatalf("accepted fork under original manifest root: %v", err)
	}
	if got, err := Build(prior, pinA, alternative.source(3)); got != nil || !errors.Is(err, ErrBranch) {
		t.Fatalf("accepted branch substitution: %v", err)
	}

	forkState, err := Replay(prior, pinB, alternative.source(3))
	if err != nil {
		t.Fatal(err)
	}
	nextPin := Pin{forkState.Commitment(), 4, *readBlock(t, blocks[4]).Hash()}
	if got, err := Build(forkState, nextPin, blocks.source(0)); got != nil || !errors.Is(err, ErrBranch) {
		t.Fatalf("accepted disconnected successor: %v", err)
	}
}

func TestRejectMutatedMainnetBody(t *testing.T) {
	blocks := loadBlocks(t, "mainnet-0-171.dat")
	prior := deriveMainnetPrior(t, blocks)
	pin := mainnetInterval(t)
	block := readBlock(t, blocks[170]).MsgBlock()
	block.Transactions[1].TxOut[0].Value--
	blocks[170] = serializeBlock(t, block, true)
	if got, err := Build(prior, pin, blocks.source(0)); got != nil || !errors.Is(err, ErrBlock) {
		t.Fatalf("accepted mutated body with original header: %v", err)
	}
}

func BenchmarkMainnetInterval(b *testing.B) {
	blocks := loadBlocks(b, "mainnet-0-171.dat")
	prior := deriveMainnetPrior(b, blocks)
	pin := mainnetInterval(b)
	source := blocks.source(0)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Build(prior, pin, source); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMainnetPrefixAndInterval(b *testing.B) {
	blocks := loadBlocks(b, "mainnet-0-171.dat")
	for b.Loop() {
		prior := deriveMainnetPrior(b, blocks)
		if _, err := Build(prior, mainnetInterval(b), blocks.source(0)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
}

func deriveMainnetPrior(t testing.TB, blocks blockFile) *State {
	t.Helper()
	return derivePrior(t, blocks, 168, parseHash(t, mainnetParent))
}

func derivePrior(t testing.TB, blocks blockFile, height uint32, hash chainhash.Hash) *State {
	t.Helper()
	initial, err := NewState(*chaincfg.MainNetParams.GenesisHash, chainhash.Hash{}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := Replay(initial, Pin{initial.Commitment(), height, hash}, blocks.source(0))
	if err != nil {
		t.Fatal(err)
	}
	return prior
}

func mainnetInterval(t testing.TB) Pin {
	t.Helper()
	return Pin{parseDigest(t, mainnetPrior), 171, parseHash(t, mainnetStop)}
}

func verifyHistory(t *testing.T, snapshot *archive.Snapshot, root archive.Hash, script []byte) []archive.Event {
	t.Helper()
	index, found := snapshot.Lookup(script)
	if !found {
		t.Fatalf("missing script %x", script)
	}
	read := func(index uint32) archive.ProvenRow {
		row, err := snapshot.Row(index)
		if err != nil {
			t.Fatal(err)
		}
		proof, err := snapshot.Proof(index)
		if err != nil {
			t.Fatal(err)
		}
		return archive.ProvenRow{Data: row, Proof: proof}
	}
	dir, err := archive.VerifyDirectory(snapshot.Manifest(), root, script, read(index))
	if err != nil {
		t.Fatal(err)
	}
	first, count := dir.PageRange()
	rows := make([]archive.ProvenRow, count)
	for i := range rows {
		rows[i] = read(first + uint32(i))
	}
	events, err := archive.VerifyPages(dir, rows)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

type blockFile [][]byte

func (blocks blockFile) source(start uint32) BlockSource {
	return func(height uint32) ([]byte, error) {
		if height < start || uint64(height-start) >= uint64(len(blocks)) {
			return nil, fmt.Errorf("height %d outside fixture", height)
		}
		return blocks[height-start], nil
	}
}

func loadBlocks(t testing.TB, name string) blockFile {
	t.Helper()
	file, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var blocks blockFile
	for {
		raw, err := ReadBlockRecord(file, wire.MainNet)
		if err == io.EOF {
			return blocks
		}
		if err != nil {
			t.Fatal(err)
		}
		blocks = append(blocks, raw)
	}
}

func readBlock(t testing.TB, raw []byte) *btcutil.Block {
	t.Helper()
	block, err := btcutil.NewBlockFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	return block
}

func serializeBlock(t testing.TB, block *wire.MsgBlock, witness bool) []byte {
	t.Helper()
	var buffer bytes.Buffer
	var err error
	if witness {
		err = block.Serialize(&buffer)
	} else {
		err = block.SerializeNoWitness(&buffer)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func parseHash(t testing.TB, text string) chainhash.Hash {
	t.Helper()
	value, err := chainhash.NewHashFromStr(text)
	if err != nil || len(text) != chainhash.MaxHashStringSize {
		t.Fatalf("invalid Bitcoin hash %q: %v", text, err)
	}
	return *value
}

func parseDigest(t testing.TB, text string) archive.Hash {
	t.Helper()
	value, err := hex.DecodeString(text)
	if err != nil || len(value) != chainhash.HashSize {
		t.Fatalf("invalid digest %q: %v", text, err)
	}
	return archive.Hash(value)
}
