package walletrestore

import (
	"bytes"
	"fmt"
	"math"

	"github.com/btcsuite/btcd/address/v2"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/archive"
)

// WatchedCoin carries a previously received output and its payment script.
type WatchedCoin struct {
	OutPoint wire.OutPoint
	PkScript []byte
}

// ScanStart returns trusted wallet configuration for a chain scan.
func (w *Wallet) ScanStart(chain Headers, params *chaincfg.Params) (Stamp,
	wire.BlockHeader, []address.Address, []WatchedCoin, error) {

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.state.Frames) == 0 {
		return Stamp{}, wire.BlockHeader{}, nil, nil, errNoWatches
	}
	start := w.state.cursor()
	if start.Height >= math.MaxInt32 {
		return Stamp{}, wire.BlockHeader{}, nil, nil, ErrChain
	}
	header, err := chain.GetBlockHeaderByHeight(start.Height)
	if err != nil || header == nil || header.BlockHash() != start.Hash {

		return Stamp{}, wire.BlockHeader{}, nil, nil, ErrChain
	}

	if params == nil {
		return Stamp{}, wire.BlockHeader{}, nil, nil, ErrChain
	}
	addresses := make([]address.Address, 0, len(w.state.Frames[0].Watches))
	for _, watch := range w.state.Frames[0].Watches {
		addr, err := address.DecodeAddress(watch.Address, params)
		if err != nil {
			return Stamp{}, wire.BlockHeader{}, nil, nil, err
		}
		if !addr.IsForNet(params) {
			return Stamp{}, wire.BlockHeader{}, nil, nil, ErrChain
		}
		addresses = append(addresses, addr)
	}
	var inputs []WatchedCoin
	for out, script := range unspent(w.state) {
		inputs = append(inputs, WatchedCoin{
			OutPoint: out,
			PkScript: bytes.Clone(script),
		})
	}
	return start, *header, addresses, inputs, nil
}

// Connect applies a successful scan callback from a trusted filter scanner.
func (w *Wallet) Connect(chain Headers, height int32, header *wire.BlockHeader,
	txs []*btcutil.Tx) error {

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.state.Frames) == 0 || height < 0 || header == nil {
		return ErrChain
	}
	end := Stamp{uint32(height), header.BlockHash()}
	if err := active(chain, end); err != nil {
		return err
	}
	current := w.state.cursor()
	if current == end {
		return nil
	}
	if end.Height != current.Height+1 || header.PrevBlock != current.Hash {
		return ErrChain
	}

	watches := make(map[string]bool)
	for _, watch := range w.state.Frames[0].Watches {
		watches[string(watch.Script)] = true
	}
	coins := unspent(w.state)
	var records []archive.Record
	last := -1
	for _, tx := range txs {
		pos := tx.Index()
		if pos <= last || uint64(pos) > math.MaxUint32 {
			return fmt.Errorf("%w: invalid scan transaction index", ErrIncomplete)
		}
		last = pos
		locator, err := archive.NewLocator(uint64(end.Height), uint64(pos))
		if err != nil {
			return err
		}
		msg := tx.MsgTx()
		for index, out := range msg.TxOut {
			if !watches[string(out.PkScript)] {
				continue
			}
			outpoint := wire.OutPoint{Hash: *tx.Hash(), Index: uint32(index)}
			coins[outpoint] = out.PkScript
			records = append(records, archive.Record{
				Script: bytes.Clone(out.PkScript),
				Event: archive.Event{
					Locator: locator, Kind: archive.Receive, Index: uint32(index),
					Outpoint: archive.Outpoint{TxID: *tx.Hash(), Index: uint32(index)},
					Value:    uint64(out.Value),
				},
			})
		}
		for index, in := range msg.TxIn {
			out := in.PreviousOutPoint
			if script, ok := coins[out]; ok {
				delete(coins, out)
				records = append(records, archive.Record{
					Script: bytes.Clone(script),
					Event: archive.Event{
						Locator: locator, Kind: archive.Spend, Index: uint32(index),
						Outpoint: archive.Outpoint{TxID: out.Hash, Index: out.Index},
					},
				})
			}
		}
	}
	next := w.state
	next.Frames = append(next.Frames, frame{End: end, Records: records})
	return w.save(next)
}

func unspent(state journal) map[wire.OutPoint][]byte {
	coins := make(map[wire.OutPoint][]byte)
	for _, frame := range state.Frames {
		for _, record := range frame.Records {
			event := record.Event
			out := wire.OutPoint{
				Hash: chainhash.Hash(event.Outpoint.TxID), Index: event.Outpoint.Index,
			}
			if event.Kind == archive.Receive {
				coins[out] = record.Script
			} else {
				delete(coins, out)
			}
		}
	}
	return coins
}
