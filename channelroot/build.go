package channelroot

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/body"
	"github.com/roasbeef/fermion/utxoproof"
)

var (
	ErrScope        = errors.New("invalid channel registry scope")
	ErrAnnouncement = errors.New("invalid channel announcement")
	ErrFunding      = errors.New("invalid channel funding evidence")
	ErrConflict     = errors.New("conflicting channel announcements")
	ErrProof        = errors.New("invalid channel registry proof")
)

const (
	// MaxAnnouncements bounds the number of supplied announcements, including duplicates.
	MaxAnnouncements = 1 << 16
)

type Hash [32]byte

// Scope names an independently accepted UTXO checkpoint and gossip corpus.
type Scope struct {
	utxoproof.Checkpoint
	CorpusRoot Hash
}

// AcceptedBlock is supplied by the caller's accepted branch for the named
// checkpoint. TxCount comes from independent block metadata.
type AcceptedBlock struct {
	Header  wire.BlockHeader
	TxCount uint32
}

// BlockSource looks up accepted block metadata at height on the branch ending
// in tip. The caller owns header chain selection and transaction count trust.
type BlockSource func(tip chainhash.Hash, height uint32) (AcceptedBlock, error)

// FundingEvidence supplies the SCID's transaction inclusion and a UTXO proof
// for that funding outpoint at the accepted checkpoint.
type FundingEvidence struct {
	Locator body.Locator
	Body    body.StrippedBody
	UTXO    utxoproof.Proof
}

type EvidenceSource func(scid uint64) (FundingEvidence, error)

// Entry commits the confirmed outpoint, its original value in satoshis, the
// announced node pair and the hash of the signed BOLT 7 payload.
type Entry struct {
	OutPoint     wire.OutPoint
	SCID         uint64
	Value        uint64
	NodeIDs      [2][keySize]byte
	Announcement Hash
}

// CorpusCommitment hashes distinct complete messages in ascending byte order.
// It commits exact wire bytes, including all four signatures.
func CorpusCommitment(messages [][]byte) (Hash, error) {
	_, root, err := canonicalCorpus(messages)
	return root, err
}

func canonicalCorpus(messages [][]byte) ([][]byte, Hash, error) {
	if len(messages) > MaxAnnouncements {
		return nil, Hash{}, ErrScope
	}
	ordered := slices.Clone(messages)
	for i, raw := range ordered {
		if len(raw) != AnnouncementSize {
			return nil, Hash{}, fmt.Errorf("%w: message %d size", ErrAnnouncement, i)
		}
	}
	slices.SortFunc(ordered, bytes.Compare)
	ordered = slices.CompactFunc(ordered, bytes.Equal)
	h := sha256.New()
	h.Write([]byte("fermion/channel-root/v1\x00"))
	h.Write([]byte{1})
	h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(ordered))))
	for _, raw := range ordered {
		h.Write(raw)
	}
	return ordered, Hash(h.Sum(nil)), nil
}

// Build checks every distinct corpus message. A proven absence removes a
// previously funded channel from the registry. Missing evidence is an error.
// The caller independently authenticates the checkpoint and block source.
func Build(scope Scope, messages [][]byte, blocks BlockSource,
	evidence EvidenceSource) (*Registry, error) {

	if !scope.valid() || blocks == nil || evidence == nil {
		return nil, ErrScope
	}
	ordered, root, err := canonicalCorpus(messages)
	if err != nil {
		return nil, err
	}
	if root != scope.CorpusRoot {
		return nil, fmt.Errorf("%w: corpus commitment", ErrScope)
	}

	validated := make([]announcement, len(ordered))
	for i, raw := range ordered {
		ann, err := parseAnnouncement(raw, scope)
		if err != nil {
			return nil, fmt.Errorf("corpus message %d: %w", i, err)
		}
		validated[i] = ann
	}

	entries := make([]Entry, 0, len(validated))
	seen := make(map[wire.OutPoint]Hash, len(validated))
	for _, ann := range validated {
		entry, open, err := confirmFunding(scope, ann, blocks, evidence)
		if err != nil {
			return nil, fmt.Errorf("scid %d: %w", ann.scid, err)
		}
		if digest, exists := seen[entry.OutPoint]; exists {
			if digest != entry.Announcement {
				return nil, fmt.Errorf("%w: %s", ErrConflict, entry.OutPoint)
			}
			continue
		}
		seen[entry.OutPoint] = entry.Announcement
		if open {
			entries = append(entries, entry)
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return compareOutpoints(a.OutPoint, b.OutPoint)
	})
	return newRegistry(scope, entries), nil
}

func (s Scope) valid() bool {
	return s.Genesis != (chainhash.Hash{}) && s.Tip != (chainhash.Hash{}) &&
		s.NextHeight > 0 && s.NextHeight <= 1<<32 &&
		s.Root != (utxoproof.Hash{}) && s.CorpusRoot != (Hash{})
}

func confirmFunding(scope Scope, ann announcement, blocks BlockSource,
	source EvidenceSource) (Entry, bool, error) {

	height, txIndex, outputIndex := position(ann.scid)
	block, err := blocks(scope.Tip, height)
	if err != nil {
		return Entry{}, false, fmt.Errorf("%w: accepted block: %w", ErrFunding, err)
	}
	ev, err := source(ann.scid)
	if err != nil {
		return Entry{}, false, fmt.Errorf("%w: missing input: %w", ErrFunding, err)
	}
	if ev.Locator.Position != txIndex || ev.Locator.Count != block.TxCount {
		return Entry{}, false, fmt.Errorf("%w: SCID transaction position or count", ErrFunding)
	}
	tx, err := body.VerifyStripped(block.Header, ev.Locator, ev.Body)
	if err != nil || uint64(outputIndex) >= uint64(len(tx.TxOut)) {
		return Entry{}, false, fmt.Errorf("%w: funding transaction or output", ErrFunding)
	}
	output := tx.TxOut[outputIndex]
	script := ann.fundingScript()
	if !bytes.Equal(output.PkScript, script[:]) || output.Value < 0 ||
		output.Value > btcutil.MaxSatoshi {

		return Entry{}, false, fmt.Errorf("%w: original output does not match funding keys", ErrFunding)
	}
	entry := Entry{
		OutPoint:     wire.OutPoint{Hash: ev.Locator.TxID, Index: outputIndex},
		SCID:         ann.scid,
		Value:        uint64(output.Value),
		NodeIDs:      [2][keySize]byte{ann.keys[0], ann.keys[1]},
		Announcement: ann.digest,
	}
	coin, err := utxoproof.Verify(scope.Root, entry.OutPoint, ev.UTXO)
	if err != nil || (coin != nil && (coin.Value != entry.Value ||
		!bytes.Equal(coin.Script, script[:]))) {

		return Entry{}, false, fmt.Errorf("%w: UTXO opening", ErrFunding)
	}
	return entry, coin != nil, nil
}
