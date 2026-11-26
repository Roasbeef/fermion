package extract

import (
	"bytes"
	"errors"
	"testing"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

func TestWitnessCommitmentRejectsStrippedAndMutatedBodies(t *testing.T) {
	blocks := loadBlocks(t, "mainnet-0-171.dat")
	block := readBlock(t, blocks[171]).MsgBlock()
	if len(block.Transactions) != 1 {
		t.Fatal("fixture height 171 must contain only the coinbase")
	}
	coinbase := block.Transactions[0]
	nonce := make([]byte, chainhash.HashSize)
	coinbase.TxIn[0].Witness = wire.TxWitness{nonce}
	// BIP141 uses a zero wtxid for the coinbase, which is the only leaf here.
	var witnessPreimage [chainhash.HashSize * 2]byte
	commitment := chainhash.DoubleHashB(witnessPreimage[:])
	script := append(bytes.Clone(blockchain.WitnessMagicBytes), commitment...)
	coinbase.AddTxOut(wire.NewTxOut(0, script))
	block.Header.MerkleRoot = blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), false)

	prior := derivePrior(t, blocks, 170, *readBlock(t, blocks[170]).Hash())
	pin := Pin{prior.Commitment(), 171, block.BlockHash()}
	check := func(raw []byte) error {
		_, err := Build(prior, pin, func(uint32) ([]byte, error) { return raw, nil })
		return err
	}
	if err := check(serializeBlock(t, block, true)); err != nil {
		t.Fatalf("valid witness commitment: %v", err)
	}
	if err := check(serializeBlock(t, block, false)); !errors.Is(err, ErrBlock) {
		t.Fatalf("accepted stripped witness data: %v", err)
	}
	nonce[0] = 1
	if err := check(serializeBlock(t, block, true)); !errors.Is(err, ErrBlock) {
		t.Fatalf("accepted altered witness data: %v", err)
	}
}

func FuzzDecodeGenesisBlock(f *testing.F) {
	var encoded bytes.Buffer
	if err := chaincfg.MainNetParams.GenesisBlock.Serialize(&encoded); err != nil {
		f.Fatal(err)
	}
	f.Add(encoded.Bytes())
	f.Add([]byte(nil))
	f.Fuzz(func(t *testing.T, raw []byte) {
		block, err := decodeBlock(raw)
		if err != nil {
			return
		}
		canonical := serializeBlock(t, block, true)
		if _, err := decodeBlock(canonical); err != nil {
			t.Fatalf("decoded block does not round-trip: %v", err)
		}
		if _, err := decodeBlock(append(canonical, 0)); !errors.Is(err, ErrBlock) {
			t.Fatalf("accepted trailing data: %v", err)
		}
		if _, err := decodeBlock(canonical[:len(canonical)-1]); !errors.Is(err, ErrBlock) {
			t.Fatalf("accepted truncated block: %v", err)
		}
	})
}
