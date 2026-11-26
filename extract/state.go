// Package extract builds a Fermion archive from pinned Bitcoin block data.
package extract

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/archive"
)

// Coin supplies a predecessor outpoint and its original output.
type Coin struct {
	OutPoint wire.OutPoint
	Value    int64
	Script   []byte
}

// State is the script and value projection of the UTXO set immediately
// before nextHeight. It owns its data and can be reused for competing forks.
type State struct {
	genesis    chainhash.Hash
	parent     chainhash.Hash
	nextHeight uint64
	outputs    map[wire.OutPoint]wire.TxOut
}

// NewState copies a caller-supplied UTXO projection anchored immediately before
// nextHeight. At height zero the parent and UTXO set must be empty.
func NewState(genesis, parent chainhash.Hash, nextHeight uint32, coins []Coin) (*State, error) {
	if genesis == (chainhash.Hash{}) ||
		(nextHeight == 0 && (parent != (chainhash.Hash{}) || len(coins) != 0)) ||
		(nextHeight != 0 && parent == (chainhash.Hash{})) ||
		(nextHeight == 1 && parent != genesis) {

		return nil, fmt.Errorf("%w: invalid predecessor anchor", ErrInput)
	}
	state := &State{
		genesis:    genesis,
		parent:     parent,
		nextHeight: uint64(nextHeight),
		outputs:    make(map[wire.OutPoint]wire.TxOut, len(coins)),
	}
	for _, coin := range coins {
		if coin.Value < 0 || coin.Value > btcutil.MaxSatoshi ||
			txscript.IsUnspendable(coin.Script) {

			return nil, fmt.Errorf("%w: invalid predecessor output %s", ErrInput, coin.OutPoint)
		}
		if _, duplicate := state.outputs[coin.OutPoint]; duplicate {
			return nil, fmt.Errorf("%w: duplicate predecessor output %s", ErrInput, coin.OutPoint)
		}
		state.outputs[coin.OutPoint] = wire.TxOut{
			Value:    coin.Value,
			PkScript: bytes.Clone(coin.Script),
		}
	}
	return state, nil
}

// Commitment hashes an ordered, unambiguous encoding of this branch anchor
// and its projected predecessor outputs.
func (s *State) Commitment() archive.Hash {
	keys := make([]wire.OutPoint, 0, len(s.outputs))
	for outpoint := range s.outputs {
		keys = append(keys, outpoint)
	}
	slices.SortFunc(keys, func(a, b wire.OutPoint) int {
		if order := bytes.Compare(a.Hash[:], b.Hash[:]); order != 0 {
			return order
		}
		return cmp.Compare(a.Index, b.Index)
	})

	h := sha256.New()
	h.Write([]byte("fermion/extract/utxo/v1\x00"))
	h.Write(s.genesis[:])
	h.Write(s.parent[:])
	h.Write(binary.BigEndian.AppendUint64(nil, s.nextHeight))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(keys))))
	var fields [16]byte
	for _, key := range keys {
		out := s.outputs[key]
		h.Write(key.Hash[:])
		binary.BigEndian.PutUint32(fields[:4], key.Index)
		binary.BigEndian.PutUint64(fields[4:12], uint64(out.Value))
		binary.BigEndian.PutUint32(fields[12:], uint32(len(out.PkScript)))
		h.Write(fields[:])
		h.Write(out.PkScript)
	}
	var root archive.Hash
	h.Sum(root[:0])
	return root
}

func (s *State) apply(block *wire.MsgBlock, height uint32, emit func(archive.Record) error) error {
	for txIndex, tx := range block.Transactions {
		locator, err := archive.NewLocator(uint64(height), uint64(txIndex))
		if err != nil {
			return err
		}
		if !blockchain.IsCoinBaseTx(tx) {
			for i, input := range tx.TxIn {
				key := input.PreviousOutPoint
				out, ok := s.outputs[key]
				if !ok {
					return fmt.Errorf("%w: block %d tx %d input %d outpoint %s",
						ErrMissingPrevout, height, txIndex, i, key)
				}
				delete(s.outputs, key)
				if emit != nil {
					err := emit(archive.Record{
						Script: out.PkScript,
						Event: archive.Event{
							Locator:  locator,
							Kind:     archive.Spend,
							Index:    uint32(i),
							Outpoint: archive.Outpoint{TxID: key.Hash, Index: key.Index},
						},
					})
					if err != nil {
						return err
					}
				}
			}
		}

		txid := tx.TxHash()
		for i, output := range tx.TxOut {
			key := wire.OutPoint{Hash: txid, Index: uint32(i)}
			// Genesis can contribute history, but its coinbase is
			// excluded from Bitcoin's spendable UTXO state.
			if height != 0 && !txscript.IsUnspendable(output.PkScript) {
				if _, exists := s.outputs[key]; exists {
					return fmt.Errorf("%w: block %d overwrites unspent output %s",
						ErrBlock, height, key)
				}
				s.outputs[key] = *output
			}
			if emit != nil {
				err := emit(archive.Record{
					Script: output.PkScript,
					Event: archive.Event{
						Locator:  locator,
						Kind:     archive.Receive,
						Index:    uint32(i),
						Outpoint: archive.Outpoint{TxID: key.Hash, Index: key.Index},
						Value:    uint64(output.Value),
					},
				})
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}
