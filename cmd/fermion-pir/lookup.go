package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/bits"

	"github.com/roasbeef/fermion/archive"
)

// restore returns a fully authenticated history or an authenticated absence.
// The caller supplies an independent pin and a public page budget. A history
// that exceeds the budget is unresolved and no events are returned.
func restore(t *transport, manifest archive.Manifest, pin archive.Hash,
	script []byte, pageRounds uint32) ([]archive.Event, bool, error) {

	return restoreRows(t.read, manifest, pin, script, pageRounds, func() error {
		shape := t.domain.Shape
		rowWidth := archive.RowSize + sha256.Size*manifest.ProofDepth()
		if t.domain.SnapshotID != pin || shape.RowCount != manifest.RowCount ||
			shape.RowSize != uint32(rowWidth) {

			return fmt.Errorf("replicas do not match the pin")
		}

		return nil
	})
}

type rowReader func(index uint32, padding bool) (archive.ProvenRow, error)

func restoreRows(read rowReader, manifest archive.Manifest, pin archive.Hash,
	script []byte, pageRounds uint32, checkShape func() error) ([]archive.Event, bool, error) {

	if err := archive.VerifyManifest(manifest, pin); err != nil {
		return nil, false, err
	}
	if manifest.RowCount == 0 {
		err := archive.VerifyAbsence(manifest, pin, script, nil, nil)
		return nil, false, err
	}
	if checkShape != nil {
		if err := checkShape(); err != nil {
			return nil, false, err
		}
	}
	directory, found, lookupErr := findDirectory(read, manifest, pin, script)
	first, count := directory.PageRange()
	if lookupErr == nil && count > pageRounds {
		lookupErr = fmt.Errorf("history needs %d pages, budget is %d",
			count, pageRounds)
	}
	var pages []archive.ProvenRow
	for ordinal := range pageRounds {
		padding := lookupErr != nil || !found || ordinal >= count
		var index uint32
		if !padding {
			index = first + ordinal
		}
		row, err := read(index, padding)
		if lookupErr == nil && err != nil {
			lookupErr = fmt.Errorf("fetch page %d: %w",
				ordinal, err)
		}
		if lookupErr == nil && !padding {
			pages = append(pages, row)
		}
	}
	if lookupErr != nil || !found {
		return nil, false, lookupErr
	}
	events, err := archive.VerifyPages(directory, pages)
	if err != nil {
		return nil, false, fmt.Errorf("verify history: %w", err)
	}
	return events, true, nil
}

// findDirectory privately probes authenticated rows. The search retains the
// two bounds needed to prove absence, including nil at either end. Every
// lookup uses the same public number of directory slots.
func findDirectory(read rowReader, manifest archive.Manifest, pin archive.Hash,
	script []byte) (archive.VerifiedDirectory, bool, error) {

	var directory archive.VerifiedDirectory
	var lower, upper *archive.ProvenRow
	var lookupErr error
	var found bool
	lo, hi := uint32(0), manifest.DirectoryCount
	for range bits.Len32(manifest.DirectoryCount) {
		padding := lookupErr != nil || found || lo == hi
		var index uint32
		if !padding {
			index = lo + (hi-lo)/2
		}
		row, err := read(index, padding)
		if lookupErr == nil && err != nil {
			lookupErr = fmt.Errorf("fetch directory row: %w", err)
		}
		if lookupErr != nil || padding {
			continue
		}
		entry, err := archive.VerifyDirectoryRow(manifest, pin, row)
		if err != nil {
			lookupErr = fmt.Errorf("verify directory row: %w", err)
			continue
		}
		switch bytes.Compare(entry.Script(), script) {
		case -1:
			lower, lo = &row, index+1
		case 1:
			upper, hi = &row, index
		default:
			directory, found = entry, true
		}
	}
	if lookupErr != nil || found {
		return directory, found, lookupErr
	}
	err := archive.VerifyAbsence(manifest, pin, script, lower, upper)
	return directory, false, err
}
