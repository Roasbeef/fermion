package extract

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/archive"
)

var (
	ErrInput          = errors.New("invalid extraction input")
	ErrBlock          = errors.New("invalid extraction block")
	ErrBranch         = errors.New("extraction branch mismatch")
	ErrMissingPrevout = errors.New("unresolved extraction prevout")
)

// BlockSource returns the canonical wire serialization of the full block,
// including any witness bytes, at a height on the requested branch.
type BlockSource func(height uint32) ([]byte, error)

// Pin commits an independently chosen predecessor state and inclusive branch
// endpoint. The start height, genesis and predecessor are bound by PriorRoot.
type Pin struct {
	PriorRoot  archive.Hash
	StopHeight uint32
	StopHash   chainhash.Hash
}

// Replay derives the projected UTXO set at the end of a pinned interval.
// It does not impose archive size or script limits on the prefix.
func Replay(prior *State, pin Pin, source BlockSource) (*State, error) {
	state, _, err := replay(prior, pin, source, nil)
	return state, err
}

// Build replays a pinned interval into a bounded archive. It returns no
// snapshot on failure and leaves the caller's predecessor state untouched.
func Build(prior *State, pin Pin, source BlockSource) (*archive.Snapshot, error) {
	var records []archive.Record
	emit := func(record archive.Record) error {
		if len(records) >= archive.MaxEvents {
			return fmt.Errorf("%w: interval exceeds archive event capacity", archive.ErrInput)
		}
		if len(record.Script) > archive.MaxScriptSize {
			return fmt.Errorf("%w: script at %d:%d exceeds archive script capacity",
				archive.ErrInput, record.Event.Locator.Height(), record.Event.Locator.TxPosition())
		}
		records = append(records, record)
		return nil
	}
	_, headersRoot, err := replay(prior, pin, source, emit)
	if err != nil {
		return nil, err
	}
	scope := archive.Scope{
		GenesisHash:    prior.genesis,
		StartHeight:    uint32(prior.nextHeight),
		StopHeight:     pin.StopHeight,
		StopHash:       pin.StopHash,
		PriorStateRoot: pin.PriorRoot,
		HeadersRoot:    headersRoot,
	}
	return archive.Build(scope, records)
}

func replay(prior *State, pin Pin, source BlockSource,
	emit func(archive.Record) error) (*State, archive.Hash, error) {

	if prior == nil || prior.genesis == (chainhash.Hash{}) ||
		source == nil || prior.nextHeight > uint64(pin.StopHeight) ||
		pin.StopHash == (chainhash.Hash{}) {

		return nil, archive.Hash{}, fmt.Errorf("%w: missing state, source or interval", ErrInput)
	}
	if prior.Commitment() != pin.PriorRoot {
		return nil, archive.Hash{}, fmt.Errorf("%w: predecessor commitment mismatch", ErrBranch)
	}

	next := *prior
	next.outputs = maps.Clone(prior.outputs)
	headers := sha256.New()
	headers.Write([]byte("fermion/extract/headers/v1\x00"))
	headers.Write(binary.BigEndian.AppendUint32(nil, uint32(prior.nextHeight)))
	headers.Write(binary.BigEndian.AppendUint32(nil, pin.StopHeight))
	stop := uint64(pin.StopHeight)
	for height := prior.nextHeight; height <= stop; height++ {
		raw, err := source(uint32(height))
		if err != nil {
			return nil, archive.Hash{}, fmt.Errorf("read block %d: %w", height, err)
		}
		block, err := decodeBlock(raw)
		if err != nil {
			return nil, archive.Hash{}, fmt.Errorf("decode block %d: %w", height, err)
		}
		hash := block.BlockHash()
		if block.Header.PrevBlock != next.parent ||
			(height == 0 && hash != next.genesis) ||
			(height == stop && hash != pin.StopHash) {

			return nil, archive.Hash{}, fmt.Errorf("%w: block %d (%s)", ErrBranch, height, hash)
		}
		if err := next.apply(block, uint32(height), emit); err != nil {
			return nil, archive.Hash{}, err
		}
		headers.Write(raw[:wire.MaxBlockHeaderPayload])
		next.parent = hash
	}
	next.nextHeight = stop + 1
	var root archive.Hash
	headers.Sum(root[:0])
	return &next, root, nil
}

// decodeBlock verifies the ordered transaction and witness commitments. Chain
// selection, activation rules and contextual consensus validation belong to
// the source of the pins.
func decodeBlock(raw []byte) (*wire.MsgBlock, error) {
	if len(raw) > wire.MaxBlockPayload {
		return nil, fmt.Errorf("%w: oversized payload", ErrBlock)
	}
	reader := bytes.NewReader(raw)
	var msg wire.MsgBlock
	if err := msg.Deserialize(reader); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBlock, err)
	}
	if reader.Len() != 0 || len(msg.Transactions) == 0 {
		return nil, fmt.Errorf("%w: trailing data or missing transactions", ErrBlock)
	}

	block := btcutil.NewBlock(&msg)
	seen := make(map[chainhash.Hash]struct{}, len(msg.Transactions))
	for i, tx := range block.Transactions() {
		if err := blockchain.CheckTransactionSanity(tx); err != nil {
			return nil, fmt.Errorf("%w: transaction %d: %v", ErrBlock, i, err)
		}
		if blockchain.IsCoinBase(tx) != (i == 0) {
			return nil, fmt.Errorf("%w: misplaced coinbase at transaction %d", ErrBlock, i)
		}
		txid := *tx.Hash()
		if _, duplicate := seen[txid]; duplicate {
			return nil, fmt.Errorf("%w: duplicate transaction %s", ErrBlock, txid)
		}
		seen[txid] = struct{}{}
	}
	if root := blockchain.CalcMerkleRoot(block.Transactions(), false); root != msg.Header.MerkleRoot {
		return nil, fmt.Errorf("%w: transaction root mismatch", ErrBlock)
	}
	if err := blockchain.ValidateWitnessCommitment(block); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBlock, err)
	}
	return &msg, nil
}
