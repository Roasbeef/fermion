// Package walletrestore verifies archive history before handing the first
// uncovered height to a wallet's Neutrino scan.
package walletrestore

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/btcsuite/btcd/address/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/roasbeef/fermion/archive"
)

var (
	ErrIncomplete = errors.New("wallet history is incomplete")
	ErrChain      = errors.New("wallet cursor does not match the active chain")
)

// Branch identifies an external receive or internal change branch.
type Branch uint8

const (
	Receive Branch = iota
	Change
)

// Derive obtains an address from the wallet's configured descriptor.
type Derive func(Branch, uint32) (address.Address, error)

// Evidence contains either an exact directory and all its pages, or
// neighboring directory rows establishing absence.
type Evidence struct {
	Directory *archive.ProvenRow
	Pages     []archive.ProvenRow
	Lower     *archive.ProvenRow
	Upper     *archive.ProvenRow
}

// FetchEvidence selects rows for one script from an already chosen snapshot.
// The caller arranges private transport, fixed retrieval budgets and retries.
type FetchEvidence func(script []byte) (Evidence, error)

type watch struct {
	Address string
	Script  []byte
}

// History is a complete, verified archive result for a wallet discovery run.
// A zero or failed result is ineligible to move the cursor.
type History struct {
	root    archive.Hash
	scope   archive.Scope
	watches []watch
	records []archive.Record
	ok      bool
}

// Discover verifies every derived script up through each branch's trailing
// gap. An authenticated history, including a spend alone, resets the gap.
func Discover(m archive.Manifest, pin archive.Hash, gap, limit uint32,
	derive Derive, fetch FetchEvidence) (History, error) {

	if err := archive.VerifyManifest(m, pin); err != nil {
		return History{}, err
	}
	if gap == 0 || limit < gap || limit > archive.MaxRows ||
		derive == nil || fetch == nil {

		return History{}, fmt.Errorf("%w: invalid discovery policy", ErrIncomplete)
	}

	history := History{root: pin, scope: m.Scope}
	used := make(map[string]bool)
	for _, branch := range []Branch{Receive, Change} {
		var empty uint32
		for index := uint32(0); index < limit && empty < gap; index++ {
			addr, err := derive(branch, index)
			if err != nil {
				return History{}, err
			}
			if addr == nil {
				return History{}, fmt.Errorf("%w: empty address", ErrIncomplete)
			}
			script, err := txscript.PayToAddrScript(addr)
			if err != nil {
				return History{}, err
			}
			key := string(script)
			present, seen := used[key]
			if !seen {
				evidence, err := fetch(bytes.Clone(script))
				if err != nil {
					return History{}, fmt.Errorf("%w: branch %d index %d: %w",
						ErrIncomplete, branch, index, err)
				}
				events, err := verifyEvidence(m, pin, script, evidence)
				if err != nil {
					return History{}, fmt.Errorf("%w: branch %d index %d: %w",
						ErrIncomplete, branch, index, err)
				}
				present = len(events) != 0
				used[key] = present
				history.watches = append(history.watches, watch{addr.EncodeAddress(), script})
				for _, event := range events {
					history.records = append(history.records, archive.Record{Script: script, Event: event})
				}
			}

			if present {
				empty = 0
			} else {
				empty++
			}
		}
		if empty != gap {
			return History{}, fmt.Errorf("%w: branch %d reached derivation limit", ErrIncomplete, branch)
		}
	}
	sortRecords(history.records)
	history.ok = true
	return history, nil
}

func verifyEvidence(manifest archive.Manifest, pin archive.Hash, script []byte,
	evidence Evidence) ([]archive.Event, error) {

	if evidence.Directory == nil {
		if len(evidence.Pages) != 0 {
			return nil, ErrIncomplete
		}
		return nil, archive.VerifyAbsence(manifest, pin, script, evidence.Lower, evidence.Upper)
	}
	if evidence.Lower != nil || evidence.Upper != nil {
		return nil, ErrIncomplete
	}
	directory, err := archive.VerifyDirectory(manifest, pin, script, *evidence.Directory)
	if err != nil {
		return nil, err
	}
	return archive.VerifyPages(directory, evidence.Pages)
}

func sortRecords(records []archive.Record) {
	slices.SortFunc(records, func(a, b archive.Record) int {
		switch {
		case a.Event.Locator < b.Event.Locator:
			return -1
		case a.Event.Locator > b.Event.Locator:
			return 1
		case a.Event.Kind < b.Event.Kind:
			return -1
		case a.Event.Kind > b.Event.Kind:
			return 1
		case a.Event.Index < b.Event.Index:
			return -1
		case a.Event.Index > b.Event.Index:
			return 1
		default:
			return bytes.Compare(a.Script, b.Script)
		}
	})
}
