package utxoproof

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/extract"
)

func historical(tb testing.TB) (Tree, Checkpoint, *wire.MsgBlock, wire.OutPoint) {
	tb.Helper()
	f, err := os.Open("../extract/testdata/mainnet-0-171.dat")
	if err != nil {
		tb.Fatal(err)
	}
	defer f.Close()
	checkpoint := GenesisCheckpoint(*chaincfg.MainNetParams.GenesisHash)
	var tree Tree
	var funding wire.OutPoint
	for height := range 171 {
		raw, err := extract.ReadBlockRecord(f, wire.MainNet)
		if err != nil {
			tb.Fatal(err)
		}
		var block wire.MsgBlock
		if err := block.Deserialize(bytes.NewReader(raw)); err != nil {
			tb.Fatal(err)
		}
		if height == 9 {
			funding.Hash = block.Transactions[0].TxHash()
		}
		if height == 170 {
			return tree, checkpoint, &block, funding
		}
		next, _, transition := apply(tb, tree, checkpoint, &block)
		tree, checkpoint = next, transition.Checkpoint()
	}
	tb.Fatal(io.ErrUnexpectedEOF)
	return Tree{}, Checkpoint{}, nil, wire.OutPoint{}
}

func apply(tb testing.TB, tree Tree, checkpoint Checkpoint, block *wire.MsgBlock) (Tree, [][]byte, Transition) {
	tb.Helper()
	hash := block.BlockHash()
	next, openings, err := tree.ProveBlock(checkpoint, hash, block)
	if err != nil {
		tb.Fatal(err)
	}
	transition, err := Connect(checkpoint, hash, block, openings)
	if err != nil || transition.Checkpoint().Root != next.Root() {
		tb.Fatalf("proof transition mismatch: %v", err)
	}
	return next, openings, transition
}

func TestHistoricalCrossInterval(t *testing.T) {
	tree, prior, block, funding := historical(t)
	if prior.NextHeight != 170 || prior.Tip.String() != "000000002a22cfee1f2c846adbd12b3e183d4f97683f85dad08a79780a84bd55" ||
		block.BlockHash().String() != "00000000d1145790a8694403d4063f323d499e655c83426834d4ce2f8dd4a2ee" {
		t.Fatalf("wrong historical fixture interval: %d %s %s", prior.NextHeight, prior.Tip, block.BlockHash())
	}
	coin, err := Verify(prior.Root, funding, tree.Open(funding))
	if err != nil || coin == nil || coin.Value != 50*100_000_000 {
		t.Fatalf("historical funding opening: %v, %v", coin, err)
	}
	next, openings, transition := apply(t, tree, prior, block)
	spends := transition.Spends()
	if len(spends) != 1 || spends[0].TxPosition != 1 || spends[0].Input != 0 ||
		spends[0].Outpoint != funding || spends[0].Coin.Value != coin.Value ||
		!bytes.Equal(spends[0].Coin.Script, coin.Script) {

		t.Fatal("incorrect verified history spend")
	}
	absence, err := Verify(next.Root(), funding, next.Open(funding))
	if err != nil || absence != nil {
		t.Fatalf("spent outpoint opening: %v, %v", absence, err)
	}
	rolled, err := transition.Rollback(transition.Checkpoint())
	if err != nil || rolled != prior {
		t.Fatalf("rollback: %v, %v", rolled, err)
	}
	if _, err := Connect(prior, block.BlockHash(), block, openings[:len(openings)-1]); !errors.Is(err, ErrProof) {
		t.Fatalf("truncated transition: %v", err)
	}
	if got := fmt.Sprintf("%x", prior.Commitment()); got != "ba13d87d1722cc2b2bc2ba2f8c788dbebca4d4c206e41f326a83af2471e1d369" {
		t.Fatalf("unexpected predecessor pin %s", got)
	}
	if got := fmt.Sprintf("%x", next.Root()); got != "dbdb7d93918e580e18079ac864cd67b155ec606876ee530f26aecfb0462eca16" {
		t.Fatalf("unexpected successor root %s", got)
	}
	length := 0
	for _, opening := range openings {
		length += len(opening)
	}
	if length != 1141 || len(openings) != 4 {
		t.Fatalf("proof size mismatch: %d bytes, %d openings", length, len(openings))
	}
	t.Logf("prior root=%x next root=%x bound prior=%x bytes=%d openings=%d", prior.Root,
		next.Root(), prior.Commitment(), length, len(openings))
}

func tx(input wire.OutPoint, sig byte, script []byte) *wire.MsgTx {
	tx := wire.NewMsgTx(1)
	tx.AddTxIn(wire.NewTxIn(&input, []byte{sig}, nil))
	tx.AddTxOut(wire.NewTxOut(5000, script))
	return tx
}

func synthetic(parent chainhash.Hash, txs ...*wire.MsgTx) *wire.MsgBlock {
	block := wire.NewMsgBlock(&wire.BlockHeader{PrevBlock: parent})
	block.Transactions = txs
	block.Header.MerkleRoot = blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), false)
	return block
}

func TestSameBlockRollbackAndMissing(t *testing.T) {
	coinbase := wire.OutPoint{Index: ^uint32(0)}
	// A toy pre-interval coin; these branches exercise the projection.
	priorKey := wire.OutPoint{Hash: chainhash.Hash{1}}
	script := []byte{0x51}
	tree, err := BuildTree([]Entry{{Outpoint: priorKey, Coin: Coin{Value: 5000, Script: script}}})
	if err != nil {
		t.Fatal(err)
	}
	prior := Checkpoint{Genesis: chainhash.Hash{2}, Tip: chainhash.Hash{3}, NextHeight: 200, Root: tree.Root()}
	first := tx(priorKey, 0, script)
	sameBlockKey := wire.OutPoint{Hash: first.TxHash()}
	second := tx(sameBlockKey, 0, script)
	reward := tx(coinbase, 0, script)
	left := synthetic(prior.Tip, reward, first, second)
	leftTree, proofs, connected := apply(t, tree, prior, left)
	spends := connected.Spends()
	if len(spends) != 2 || spends[0].Outpoint != priorKey || spends[1].Outpoint != sameBlockKey {
		t.Fatal("incorrect cross-interval or same-block spend")
	}
	finalKey := wire.OutPoint{Hash: second.TxHash()}
	if coin, err := Verify(leftTree.Root(), finalKey, leftTree.Open(finalKey)); err != nil || coin == nil {
		t.Fatalf("unspent final output: %v, %v", coin, err)
	}
	for _, spent := range []wire.OutPoint{priorKey, sameBlockKey} {
		if coin, err := Verify(leftTree.Root(), spent, leftTree.Open(spent)); err != nil || coin != nil {
			t.Fatalf("spent output: %v, %v", coin, err)
		}
	}
	right := synthetic(prior.Tip, tx(coinbase, 1, script))
	_, rightProofs, alternate := apply(t, tree, prior, right)
	if _, err := connected.Rollback(alternate.Checkpoint()); !errors.Is(err, ErrAnchor) {
		t.Fatalf("cross-fork rollback: %v", err)
	}
	restored, err := connected.Rollback(connected.Checkpoint())
	if err != nil || restored != prior {
		t.Fatalf("rollback: %v, %v", restored, err)
	}
	if replay, err := Connect(restored, right.BlockHash(), right, rightProofs); err != nil ||
		replay.Checkpoint() != alternate.Checkpoint() {

		t.Fatalf("competing fork replay: %v", err)
	}
	if _, err := Connect(prior, right.BlockHash(), left, proofs); !errors.Is(err, ErrBlock) {
		t.Fatalf("branch substitution: %v", err)
	}
	missing := wire.OutPoint{Hash: chainhash.Hash{9}}
	bad := synthetic(prior.Tip, reward, tx(missing, 0, script))
	afterReward, _, _ := apply(t, tree, prior, synthetic(prior.Tip, reward))
	absent, err := afterReward.Open(missing).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if state, err := Connect(prior, bad.BlockHash(), bad, [][]byte{proofs[0], absent, proofs[2]}); !errors.Is(err, ErrMissing) ||
		state.Checkpoint() != (Checkpoint{}) {

		t.Fatalf("missing prevout returned state %v, error %v", state.Checkpoint(), err)
	}
	leftWithMutatedBody := *left
	leftWithMutatedBody.Transactions = []*wire.MsgTx{reward, first, tx(sameBlockKey, 1, script)}
	if _, err := Connect(prior, left.BlockHash(), &leftWithMutatedBody, proofs); !errors.Is(err, ErrBlock) {
		t.Fatalf("mutated body with accepted header: %v", err)
	}
}

func TestRejectTamperedOpening(t *testing.T) {
	key := wire.OutPoint{Hash: chainhash.Hash{1}, Index: 0x01020304}
	coin := Coin{Value: 1000, Script: []byte{0x51}}
	tree, err := BuildTree([]Entry{{Outpoint: key, Coin: coin}})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := tree.Open(key).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) != 45 || !bytes.Equal(encoded[34:], []byte{0, 0, 0, 0, 0, 0, 3, 232, 0, 1, 0x51}) {
		t.Fatalf("wrong canonical amount or script: %x", encoded)
	}
	encoded[41] ^= 1
	proof, err := ParseProof(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(tree.Root(), key, proof); !errors.Is(err, ErrProof) {
		t.Fatalf("changed value opening: %v", err)
	}
	if _, err := ParseProof(append(encoded, 0)); !errors.Is(err, ErrEncoding) {
		t.Fatalf("trailing byte: %v", err)
	}
	var explicitEmpty Proof
	explicitEmpty.Bitmap[0] = 0x80
	explicitEmpty.Siblings = []Hash{empty[1]}
	if _, err := explicitEmpty.MarshalBinary(); !errors.Is(err, ErrEncoding) {
		t.Fatalf("noncanonical explicit empty sibling: %v", err)
	}
}

func BenchmarkHistorical(b *testing.B) {
	tree, prior, block, funding := historical(b)
	next, openings, transition := apply(b, tree, prior, block)
	for _, sample := range []struct {
		name string
		tree Tree
	}{
		{"membership", tree},
		{"nonmembership", next},
	} {
		b.Run(sample.name, func(b *testing.B) {
			data, err := sample.tree.Open(funding).MarshalBinary()
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				proof, err := ParseProof(data)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := Verify(sample.tree.Root(), funding, proof); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(data)), "proof-B")
		})
	}
	b.Run("verify-block-170", func(b *testing.B) {
		b.ReportAllocs()
		hash := transition.Checkpoint().Tip
		for b.Loop() {
			got, err := Connect(prior, hash, block, openings)
			if err != nil || got.Checkpoint() != transition.Checkpoint() {
				b.Fatalf("transition mismatch: %v", err)
			}
		}
		var size int
		for _, opening := range openings {
			size += len(opening)
		}
		b.ReportMetric(float64(size), "proof-B")
	})
	b.Run("prove-block-170", func(b *testing.B) {
		b.ReportAllocs()
		hash := transition.Checkpoint().Tip
		for b.Loop() {
			got, _, err := tree.ProveBlock(prior, hash, block)
			if err != nil || got.Root() != next.Root() {
				b.Fatalf("prover mismatch: %v", err)
			}
		}
	})
}
