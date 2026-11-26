package body

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/pir/xor"
)

func fixture(t *testing.T) (*wire.MsgBlock, Locator, StrippedBody) {
	t.Helper()

	block := &wire.MsgBlock{Header: wire.BlockHeader{
		Version: 4, Timestamp: time.Unix(1_700_000_000, 0),
	}}
	coinbase := wire.NewMsgTx(2)
	coinbase.AddTxIn(wire.NewTxIn(
		&wire.OutPoint{Index: ^uint32(0)}, []byte{1, 1},
		wire.TxWitness{make([]byte, 32)},
	))
	coinbase.AddTxOut(wire.NewTxOut(10, []byte{0x51}))
	block.AddTransaction(coinbase)
	for i := byte(1); i <= 2; i++ {
		tx := wire.NewMsgTx(2)
		tx.AddTxIn(wire.NewTxIn(&wire.OutPoint{Hash: chainhash.Hash{i}}, nil,
			wire.TxWitness{[]byte{i}}))
		tx.AddTxOut(wire.NewTxOut(int64(i), bytes.Repeat([]byte{0x51}, 150)))
		block.AddTransaction(tx)
	}
	witnessRoot := blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), true)
	var preimage [64]byte
	copy(preimage[:32], witnessRoot[:])
	commitment := append(bytes.Clone(blockchain.WitnessMagicBytes), chainhash.DoubleHashB(preimage[:])...)
	coinbase.AddTxOut(wire.NewTxOut(0, commitment))
	block.Header.MerkleRoot = blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), false)

	locator, proof, err := BuildStripped(block, 2)
	if err != nil {
		t.Fatal(err)
	}
	return block, locator, proof
}

func TestInclusionAndWitness(t *testing.T) {
	block, locator, proof := fixture(t)
	for pos := range block.Transactions {
		loc, stripped, err := BuildStripped(block, uint32(pos))
		if err != nil {
			t.Fatal(err)
		}
		got, err := VerifyStripped(block.Header, loc, stripped)
		if err != nil || got.HasWitness() || got.TxHash() != loc.TxID {
			t.Fatalf("position %d stripped proof: %v", pos, err)
		}
	}
	bad := locator
	bad.Count++
	if _, err := VerifyStripped(block.Header, bad, proof); !errors.Is(err, ErrEvidence) {
		t.Fatalf("padded width ambiguity accepted: %v", err)
	}
	bad = locator
	bad.Position--
	if _, err := VerifyStripped(block.Header, bad, proof); !errors.Is(err, ErrEvidence) {
		t.Fatalf("wrong position accepted: %v", err)
	}
	fork := block.Header
	fork.Nonce++
	if _, err := VerifyStripped(fork, locator, proof); !errors.Is(err, ErrEvidence) {
		t.Fatalf("fork accepted: %v", err)
	}

	rawBlock := func() []byte {
		var dst bytes.Buffer
		if err := block.Serialize(&dst); err != nil {
			t.Fatal(err)
		}
		return dst.Bytes()
	}
	raw := rawBlock()
	got, err := VerifyBlock(block.Header, locator, raw)
	if err != nil || !got.HasWitness() || got.TxHash() != locator.TxID {
		t.Fatalf("whole block witness proof: %v", err)
	}
	if locator.BlockHash.String() != "bb3bf05de199dacbc7edd9e341a5ef3a0286326611021d6a95feddd243e5b144" ||
		locator.TxID.String() != "e42aa073f095bc1f36a00655b37b9d739fdf6b796d4d39bbcff637308b1e9c98" ||
		len(raw) != 657 {
		t.Fatalf("fixture changed: block-hash=%s txid=%s block-bytes=%d",
			locator.BlockHash, locator.TxID, len(raw))
	}
	t.Logf("block-hash=%s txid=%s block-bytes=%d", locator.BlockHash, locator.TxID, len(raw))

	block.Transactions[2].TxIn[0].Witness[0][0] ^= 0xff
	if block.Transactions[2].TxHash() != locator.TxID {
		t.Fatal("witness mutation changed txid")
	}
	if _, err := VerifyBlock(block.Header, locator, rawBlock()); !errors.Is(err, ErrEvidence) {
		t.Fatalf("witness mutation accepted: %v", err)
	}
	block.Transactions[2].TxIn[0].Witness = nil
	if _, err := VerifyBlock(block.Header, locator, rawBlock()); !errors.Is(err, ErrEvidence) {
		t.Fatalf("witness stripping accepted: %v", err)
	}

	block.AddTransaction(block.Transactions[2])
	if _, _, err := BuildStripped(block, 2); !errors.Is(err, ErrEvidence) {
		t.Fatalf("duplicated txid sibling accepted: %v", err)
	}
}

func TestRetrievalProfiles(t *testing.T) {
	block, locator, proof := fixture(t)
	encoded, err := proof.Encoding()
	if err != nil {
		t.Fatal(err)
	}
	direct := DirectRequestBytes(locator)
	if got, err := VerifyEncoding(block.Header, locator, encoded); err != nil || got.TxHash() != locator.TxID {
		t.Fatalf("direct profile: %v", err)
	}
	t.Logf("direct request=%d response=%d", len(direct), len(encoded))
	if len(direct) != 36 || len(encoded) != 278 {
		t.Fatalf("direct wire sizes: %d/%d", len(direct), len(encoded))
	}
	other, _, err := BuildStripped(block, 1)
	if err != nil {
		t.Fatal(err)
	}
	unique, err := UniqueLocators([]Locator{locator, other, locator})
	if err != nil || len(unique) != 2 || unique[0] != locator || unique[1] != other {
		t.Fatalf("duplicate events: %v %v", unique, err)
	}
	conflict := locator
	conflict.TxID[0] ^= 1
	if _, err := UniqueLocators([]Locator{locator, conflict}); !errors.Is(err, ErrEvidence) {
		t.Fatalf("conflicting locators: %v", err)
	}

	for _, tc := range []struct {
		name      string
		first     uint32
		rounds    int
		tableRows uint32
		want      Transfer
	}{
		{"script-pages", 6, 4, 16, Transfer{728, 1736}},
		{"second-lookup", 15, 3, 32, Transfer{558, 1302}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			domain := xor.Domain{
				SnapshotID: [32]byte{1}, TableID: [32]byte{byte(tc.first)},
				Shape: xor.Shape{RowCount: tc.tableRows, RowSize: 128},
			}
			pages, err := Pages(encoded, 128, tc.rounds)
			if err != nil {
				t.Fatal(err)
			}
			run := func(rows [][]byte, withhold bool) (*wire.MsgTx, Transfer, error) {
				image := make([]byte, int(domain.Shape.RowCount)*128)
				for i, page := range rows {
					copy(image[(int(tc.first)+i)*128:], page)
				}
				left, err := xor.NewDatabase(domain, image)
				if err != nil {
					t.Fatal(err)
				}
				right, err := xor.NewDatabase(domain, image)
				if err != nil {
					t.Fatal(err)
				}
				calls := 0
				replicas := [2]Replica{left.Answer, func(q xor.Query) (xor.Answer, error) {
					calls++
					if withhold && calls == 2 {
						return xor.Answer{}, errors.New("replica timed out")
					}
					return right.Answer(q)
				}}
				got, transfer, err := ReadPadded(block.Header, locator, domain, tc.first, tc.rounds, replicas)
				if calls != tc.rounds {
					t.Fatalf("reads=%d, want %d", calls, tc.rounds)
				}
				return got, transfer, err
			}
			got, transfer, err := run(pages, false)
			if err != nil || got.TxHash() != locator.TxID || transfer != tc.want {
				t.Fatalf("retrieval: %v, transfer=%+v want %+v", err, transfer, tc.want)
			}
			t.Logf("request=%d response=%d", transfer.Request, transfer.Reply)
			got, transfer, err = run(pages, true)
			if got != nil || !errors.Is(err, ErrPage) || transfer.Request != tc.want.Request ||
				transfer.Reply != tc.want.Reply-217 {
				t.Fatalf("withholding: %+v %+v %v", got, transfer, err)
			}
			pages[0], pages[1] = pages[1], pages[0]
			if got, _, err := run(pages, false); got != nil || !errors.Is(err, ErrPage) {
				t.Fatalf("swapped ordinals accepted: %v", err)
			}
			pages[0], pages[1] = pages[1], pages[0]
			pages[0][pageHeader+4] ^= 1
			if got, _, err := run(pages, false); got != nil || !errors.Is(err, ErrEvidence) {
				t.Fatalf("corrupted payload accepted: %v", err)
			}
		})
	}
}
