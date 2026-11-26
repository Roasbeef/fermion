package channelroot

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"sort"
	"testing"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/body"
	"github.com/roasbeef/fermion/utxoproof"
)

const fundingHeight = 100

type fixture struct {
	genesis                 chainhash.Hash
	funding                 *wire.MsgBlock
	previous, closing, fork utxoproof.Checkpoint
	before, after, forkTree utxoproof.Tree
	messages                [][]byte
	scripts                 [][]byte
	keys                    [3][4]*btcec.PrivateKey
	outpoints               []wire.OutPoint
	transitionBytes         int
}

func newFixture(t testing.TB) fixture {
	t.Helper()
	f := fixture{genesis: *chaincfg.RegressionNetParams.GenesisHash}
	funding := wire.NewMsgTx(2)
	funding.AddTxIn(wire.NewTxIn(&wire.OutPoint{Hash: chainhash.Hash{6}}, nil, nil))
	for i := range f.keys {
		for k := range f.keys[i] {
			f.keys[i][k], _ = btcec.PrivKeyFromBytes([]byte{byte(1 + i*4 + k)})
		}
		nodes := f.keys[i][:2]
		sort.Slice(nodes, func(i, j int) bool {
			return bytes.Compare(nodes[i].PubKey().SerializeCompressed(), nodes[j].PubKey().SerializeCompressed()) < 0
		})
		_, witnessScript := fundingKeys(t, f.keys[i][2:])
		digest := sha256.Sum256(witnessScript)
		script := append([]byte{txscript.OP_0, txscript.OP_DATA_32}, digest[:]...)
		f.messages = append(f.messages, signedAnnouncement(f.genesis, uint64(fundingHeight)<<40|1<<16|uint64(i), f.keys[i]))
		f.scripts = append(f.scripts, script)
		funding.AddTxOut(wire.NewTxOut(int64(100_000+i), script))
	}
	f.funding = makeBlock(chainhash.Hash{7}, 100, funding)

	var coins []utxoproof.Entry
	for i, out := range funding.TxOut {
		point := wire.OutPoint{Hash: funding.TxHash(), Index: uint32(i)}
		f.outpoints = append(f.outpoints, point)
		coins = append(coins, utxoproof.Entry{
			Outpoint: point,
			Coin:     utxoproof.Coin{Value: uint64(out.Value), Script: out.PkScript},
		})
	}
	var err error
	f.before, err = utxoproof.BuildTree(coins)
	if err != nil {
		t.Fatal(err)
	}
	parent := f.funding.BlockHash()
	for height := uint32(101); height <= 105; height++ {
		empty := makeBlock(parent, height)
		parent = empty.BlockHash()
	}
	f.previous = utxoproof.Checkpoint{Genesis: f.genesis, Tip: parent, NextHeight: 106, Root: f.before.Root()}

	closeTx := wire.NewMsgTx(2)
	closeTx.AddTxIn(wire.NewTxIn(&f.outpoints[1], nil, nil))
	closeTx.AddTxOut(wire.NewTxOut(99_900, []byte{txscript.OP_TRUE}))
	keys, witnessScript := fundingKeys(t, f.keys[1][2:])
	value := funding.TxOut[1].Value
	fetcher := txscript.NewCannedPrevOutputFetcher(f.scripts[1], value)
	hashes := txscript.NewTxSigHashes(closeTx, fetcher)
	witness := wire.TxWitness{nil}
	for _, key := range keys {
		sig, err := txscript.RawTxInWitnessSignature(closeTx, hashes, 0, value, witnessScript, txscript.SigHashAll, key)
		if err != nil {
			t.Fatal(err)
		}
		witness = append(witness, sig)
	}
	closeTx.TxIn[0].Witness = append(witness, witnessScript)
	engine, err := txscript.NewEngine(f.scripts[1], closeTx, 0, txscript.StandardVerifyFlags, nil, hashes, value, fetcher)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Execute(); err != nil {
		t.Fatalf("close witness: %v", err)
	}
	closeBlock := makeBlock(parent, 106, closeTx)
	addWitnessCommitment(closeBlock)
	if err := blockchain.ValidateWitnessCommitment(btcutil.NewBlock(closeBlock)); err != nil {
		t.Fatalf("close block witness commitment: %v", err)
	}
	f.after, f.closing, f.transitionBytes = advance(t, f.before, f.previous, closeBlock)
	f.forkTree, f.fork, _ = advance(t, f.before, f.previous, makeBlock(parent, 106))
	return f
}

func (f fixture) source(tip chainhash.Hash, height uint32) (AcceptedBlock, error) {
	if height != fundingHeight || (tip != f.previous.Tip && tip != f.closing.Tip && tip != f.fork.Tip) {
		return AcceptedBlock{}, fmt.Errorf("fixture has no block %d under tip %s", height, tip)
	}
	return AcceptedBlock{f.funding.Header, uint32(len(f.funding.Transactions))}, nil
}

func (f fixture) evidence(tree utxoproof.Tree) EvidenceSource {
	return func(scid uint64) (FundingEvidence, error) {
		height, index, output := position(scid)
		if height != fundingHeight || uint64(output) >= uint64(len(f.outpoints)) {
			return FundingEvidence{}, ErrFunding
		}
		locator, proof, err := body.BuildStripped(f.funding, index)
		if err != nil {
			return FundingEvidence{}, err
		}
		return FundingEvidence{locator, proof, tree.Open(f.outpoints[output])}, nil
	}
}

func advance(t testing.TB, tree utxoproof.Tree, prior utxoproof.Checkpoint, block *wire.MsgBlock) (utxoproof.Tree, utxoproof.Checkpoint, int) {
	t.Helper()
	hash := block.BlockHash()
	next, proofs, err := tree.ProveBlock(prior, hash, block)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := utxoproof.Connect(prior, hash, block, proofs)
	if err != nil || verified.Checkpoint().Root != next.Root() {
		t.Fatalf("close or fork transition: %v", err)
	}
	total := 0
	for _, proof := range proofs {
		total += len(proof)
	}
	return next, verified.Checkpoint(), total
}

func signedAnnouncement(genesis chainhash.Hash, scid uint64, keys [4]*btcec.PrivateKey) []byte {
	msg := make([]byte, AnnouncementSize)
	binary.BigEndian.PutUint16(msg[:2], 256)
	copy(msg[260:292], genesis[:])
	binary.BigEndian.PutUint64(msg[292:300], scid)
	for i, key := range keys {
		copy(msg[300+33*i:], key.PubKey().SerializeCompressed())
	}
	digest := chainhash.DoubleHashH(msg[258:])
	for i, key := range keys {
		sig := ecdsa.SignCompact(key, digest[:], true)
		copy(msg[2+i*64:], sig[1:])
	}
	return msg
}

func fundingKeys(t testing.TB, keys []*btcec.PrivateKey) ([]*btcec.PrivateKey, []byte) {
	t.Helper()
	sorted := append([]*btcec.PrivateKey(nil), keys...)
	sort.Slice(sorted, func(i, j int) bool {
		return bytes.Compare(sorted[i].PubKey().SerializeCompressed(), sorted[j].PubKey().SerializeCompressed()) < 0
	})
	script, err := txscript.NewScriptBuilder().AddOp(txscript.OP_2).
		AddData(sorted[0].PubKey().SerializeCompressed()).AddData(sorted[1].PubKey().SerializeCompressed()).
		AddOp(txscript.OP_2).AddOp(txscript.OP_CHECKMULTISIG).Script()
	if err != nil {
		t.Fatal(err)
	}
	return sorted, script
}

func makeBlock(parent chainhash.Hash, height uint32, txs ...*wire.MsgTx) *wire.MsgBlock {
	coinbase := wire.NewMsgTx(2)
	coinbase.AddTxIn(wire.NewTxIn(&wire.OutPoint{Index: wire.MaxPrevOutIndex}, []byte{1, byte(height)}, nil))
	coinbase.AddTxOut(wire.NewTxOut(0, []byte{txscript.OP_RETURN}))
	block := &wire.MsgBlock{Header: wire.BlockHeader{Version: 4, PrevBlock: parent}}
	block.Transactions = append([]*wire.MsgTx{coinbase}, txs...)
	setRoot(block)
	return block
}

func setRoot(block *wire.MsgBlock) {
	block.Header.MerkleRoot = blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), false)
}

func addWitnessCommitment(block *wire.MsgBlock) {
	root := blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), true)
	var preimage [64]byte
	copy(preimage[:], root[:])
	commitment := chainhash.DoubleHashH(preimage[:])
	coinbase := block.Transactions[0]
	coinbase.TxIn[0].Witness = wire.TxWitness{make([]byte, 32)}
	script := append(bytes.Clone(blockchain.WitnessMagicBytes), commitment[:]...)
	coinbase.AddTxOut(wire.NewTxOut(0, script))
	setRoot(block)
}
