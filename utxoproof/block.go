package utxoproof

import (
	"encoding/binary"
	"fmt"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

const (
	MaxOperations      = 1 << 15
	MaxBlockProofBytes = 64 << 20
)

// Checkpoint identifies the UTXO projection immediately before NextHeight.
// The caller must authenticate the starting checkpoint independently.
type Checkpoint struct {
	Genesis    chainhash.Hash
	Tip        chainhash.Hash
	NextHeight uint64
	Root       Hash
}

// Commitment binds the snapshot root, height and branch to one digest.
func (c Checkpoint) Commitment() Hash {
	var height [8]byte
	binary.BigEndian.PutUint64(height[:], c.NextHeight)
	return sum(4, c.Genesis[:], c.Tip[:], height[:], c.Root[:])
}

func GenesisCheckpoint(genesis chainhash.Hash) Checkpoint {
	return Checkpoint{Genesis: genesis, Root: empty[0]}
}

// Spend records a verified input's exact previous output.
type Spend struct {
	TxPosition uint32
	Input      uint32
	Outpoint   wire.OutPoint
	Coin       Coin
}

type operation struct {
	txPosition uint32
	index      uint32
	key        wire.OutPoint
	created    *Coin
}

func operations(prior Checkpoint, accepted chainhash.Hash, block *wire.MsgBlock) ([]operation, error) {
	var zero chainhash.Hash
	switch {
	case prior.Genesis == zero || prior.Root == (Hash{}) ||
		prior.NextHeight > uint64(^uint32(0)):
		return nil, ErrAnchor
	case prior.NextHeight == 0:
		if prior != GenesisCheckpoint(prior.Genesis) || accepted != prior.Genesis {
			return nil, ErrAnchor
		}
	case prior.Tip == zero || (prior.NextHeight == 1 && prior.Tip != prior.Genesis):
		return nil, ErrAnchor
	}
	if block == nil || accepted == zero || block.Header.PrevBlock != prior.Tip ||
		block.BlockHash() != accepted || len(block.Transactions) == 0 ||
		len(block.Transactions) > MaxOperations {

		return nil, ErrBlock
	}

	seen := make(map[chainhash.Hash]struct{}, len(block.Transactions))
	var result []operation
	elementBudget := MaxOperations
	byteBudget := wire.MaxBlockPayload
	for txIndex, tx := range block.Transactions {
		if tx == nil || len(tx.TxIn) == 0 || len(tx.TxOut) == 0 ||
			len(tx.TxIn) > elementBudget ||
			len(tx.TxOut) > elementBudget-len(tx.TxIn) {

			return nil, ErrBlock
		}
		elementBudget -= len(tx.TxIn) + len(tx.TxOut)
		for _, input := range tx.TxIn {
			if input == nil || len(input.SignatureScript) > byteBudget {
				return nil, ErrBlock
			}
			byteBudget -= len(input.SignatureScript)
		}
		for _, output := range tx.TxOut {
			if output == nil || output.Value < 0 || output.Value > btcutil.MaxSatoshi ||
				len(output.PkScript) > byteBudget {

				return nil, ErrBlock
			}
			byteBudget -= len(output.PkScript)
		}
		coinbase := blockchain.IsCoinBaseTx(tx)
		if coinbase != (txIndex == 0) {
			return nil, ErrBlock
		}
		txid := tx.TxHash()
		if _, duplicate := seen[txid]; duplicate {
			return nil, ErrBlock
		}
		seen[txid] = struct{}{}
		if !coinbase {
			for i, input := range tx.TxIn {
				result = append(result, operation{
					txPosition: uint32(txIndex), index: uint32(i),
					key: input.PreviousOutPoint,
				})
			}
		}
		for i, output := range tx.TxOut {
			if prior.NextHeight == 0 || txscript.IsUnspendable(output.PkScript) {
				continue
			}
			result = append(result, operation{
				key:     wire.OutPoint{Hash: txid, Index: uint32(i)},
				created: &Coin{Value: uint64(output.Value), Script: output.PkScript},
			})
		}
	}
	if blockchain.CalcMerkleRoot(btcutil.NewBlock(block).Transactions(), false) != block.Header.MerkleRoot {
		return nil, ErrBlock
	}
	return result, nil
}

// Transition binds a verified result to its exact parent and child. It can
// only be populated by Connect.
type Transition struct {
	parent Checkpoint
	child  Checkpoint
	spends []Spend
}

func (t Transition) Checkpoint() Checkpoint { return t.child }

func (t Transition) Spends() []Spend {
	spends := make([]Spend, len(t.spends))
	for i, spend := range t.spends {
		spends[i] = spend
		spends[i].Coin = *copyCoin(&spend.Coin)
	}
	return spends
}

// Rollback restores the verified parent only from this transition's child.
func (t Transition) Rollback(current Checkpoint) (Checkpoint, error) {
	if t.child == (Checkpoint{}) || current != t.child {
		return Checkpoint{}, ErrAnchor
	}
	return t.parent, nil
}

// Connect verifies one proof for every operation in an independently
// accepted block. It returns no partially updated state on failure.
func Connect(prior Checkpoint, accepted chainhash.Hash, block *wire.MsgBlock,
	openings [][]byte) (Transition, error) {

	ops, err := operations(prior, accepted, block)
	if err != nil {
		return Transition{}, err
	}
	if len(openings) != len(ops) {
		return Transition{}, ErrProof
	}
	child := prior
	child.Tip = accepted
	child.NextHeight++
	var spends []Spend
	budget := MaxBlockProofBytes
	for i, op := range ops {
		budget -= len(openings[i])
		if budget < 0 {
			return Transition{}, ErrEncoding
		}
		proof, err := ParseProof(openings[i])
		if err != nil {
			return Transition{}, fmt.Errorf("operation %d: %w", i, err)
		}
		path, err := verifiedPath(child.Root, op.key, proof)
		if err != nil {
			return Transition{}, fmt.Errorf("operation %d: %w", i, err)
		}
		switch {
		case op.created == nil && proof.Coin == nil:
			return Transition{}, fmt.Errorf("operation %d: %w", i, ErrMissing)
		case op.created != nil && proof.Coin != nil:
			return Transition{}, fmt.Errorf("operation %d: %w", i, ErrExists)
		case op.created == nil:
			spends = append(spends, Spend{
				TxPosition: op.txPosition, Input: op.index, Outpoint: op.key,
				Coin: *proof.Coin,
			})
		}
		newLeaf, err := leaf(path, op.created)
		if err != nil {
			return Transition{}, err
		}
		child.Root = open(path, newLeaf, proof)
	}
	return Transition{parent: prior, child: child, spends: spends}, nil
}
