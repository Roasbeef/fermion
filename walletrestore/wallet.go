package walletrestore

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/archive"
)

// Stamp identifies the last covered block. Its successor is the first
// uncovered height.
type Stamp struct {
	Height uint32
	Hash   chainhash.Hash
}

// Headers provides the wallet's accepted header at each height.
type Headers interface {
	GetBlockHeaderByHeight(uint32) (*wire.BlockHeader, error)
}

type frame struct {
	End      Stamp
	Manifest archive.Hash
	Watches  []watch
	Records  []archive.Record
}

type journal struct {
	Base   Stamp
	Frames []frame
}

func (j journal) cursor() Stamp {
	if len(j.Frames) == 0 {
		return j.Base
	}
	return j.Frames[len(j.Frames)-1].End
}

// Wallet serializes durable state transitions for one journal file. A caller
// opens one Wallet per path and uses a network-specific path.
type Wallet struct {
	mu    sync.Mutex
	path  string
	state journal
}

func active(chain Headers, stamp Stamp) error {
	h, err := chain.GetBlockHeaderByHeight(stamp.Height)
	if err != nil {
		return fmt.Errorf("%w: lookup height %d: %w", ErrChain, stamp.Height, err)
	}
	if h == nil || h.BlockHash() != stamp.Hash {
		return fmt.Errorf("%w: height %d", ErrChain, stamp.Height)
	}
	return nil
}

// Cursor returns the last committed block, including for empty blocks.
func (w *Wallet) Cursor() Stamp {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state.cursor()
}

// Records returns a copy of committed wallet events in chain order.
func (w *Wallet) Records() []archive.Record {
	w.mu.Lock()
	defer w.mu.Unlock()
	var records []archive.Record
	for _, frame := range w.state.Frames {
		for _, record := range frame.Records {
			record.Script = slices.Clone(record.Script)
			records = append(records, record)
		}
	}
	return records
}

// ApplyArchive commits the verified history, its watches and stop hash in one
// replacement. The base is the preceding covered birthday checkpoint.
// Both heights are checked against the wallet's current accepted chain.
func (w *Wallet) ApplyArchive(chain Headers, history History) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !history.ok || history.scope.StopHeight >= math.MaxInt32 {
		return ErrIncomplete
	}
	if err := active(chain, Stamp{Hash: chainhash.Hash(history.scope.GenesisHash)}); err != nil {
		return err
	}
	end := Stamp{history.scope.StopHeight, chainhash.Hash(history.scope.StopHash)}
	if err := active(chain, end); err != nil {
		return err
	}
	if len(w.state.Frames) > 0 {
		initial := w.state.Frames[0]
		if initial.End == end && initial.Manifest == history.root &&
			slices.EqualFunc(initial.Watches, history.watches, func(a, b watch) bool {
				return a.Address == b.Address && bytes.Equal(a.Script, b.Script)
			}) {
			return nil
		}
		return fmt.Errorf("%w: archive overlaps committed work", ErrIncomplete)
	}
	base := w.state.Base
	if base.Height >= math.MaxInt32 || base.Height+1 != history.scope.StartHeight {
		return fmt.Errorf("%w: archive leaves a gap", ErrIncomplete)
	}
	if err := active(chain, base); err != nil {
		return err
	}

	next := w.state
	next.Frames = []frame{{end, history.root, history.watches, history.records}}
	return w.save(next)
}

// Rewind discards work beyond an independently identified common ancestor.
// If it cuts through an archive interval, the full archive frame is removed
// and the cursor returns to the prior covered checkpoint.
func (w *Wallet) Rewind(chain Headers, common Stamp) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if common.Height < w.state.Base.Height || common.Height > w.state.cursor().Height {
		return ErrChain
	}
	if err := active(chain, common); err != nil {
		return err
	}
	n := len(w.state.Frames)
	for n > 0 && w.state.Frames[n-1].End.Height > common.Height {
		n--
	}
	next := w.state
	next.Frames = next.Frames[:n]
	if err := active(chain, next.cursor()); err != nil {
		return err
	}
	if n == len(w.state.Frames) {
		return nil
	}
	return w.save(next)
}

// save runs with the wallet lock held. A rename may have committed even if
// directory sync fails, so the live snapshot follows the visible disk state.
func (w *Wallet) save(next journal) error {
	replaced, err := replace(w.path, next)
	if replaced {
		w.state = next
	}
	return err
}

var errNoWatches = errors.New("wallet has no committed discovery watches")
