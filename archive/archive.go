// Package archive builds and verifies bounded fixed-row script histories.
// Merkle proofs authenticate the committed rows and the completeness of a
// script's declared extent under an independently accepted canonical root.
// Bitcoin chain validation, prevout resolution, body verification and trust
// in the projection are responsibilities of the caller.
package archive

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sort"
)

var (
	ErrInput      = errors.New("invalid archive input")
	ErrManifest   = errors.New("invalid archive manifest")
	ErrProof      = errors.New("invalid archive row proof")
	ErrShape      = errors.New("noncanonical archive row")
	ErrKey        = errors.New("archive script key mismatch")
	ErrIncomplete = errors.New("incomplete archive history")
)

// Snapshot holds a canonical image and Merkle tree built from a projection.
// Its accessors return values or independent copies.
type Snapshot struct {
	manifest Manifest
	image    []byte
	nodes    []Hash
}

// Build packs an ordered script directory followed by each script's ordered
// event pages. The returned root commits the supplied projection. Obtaining
// a complete projection from the accepted chain is a separate operation.
func Build(scope Scope, records []Record) (*Snapshot, error) {
	if scope.StartHeight > scope.StopHeight || len(records) > MaxEvents {
		return nil, fmt.Errorf("%w: invalid scope or record count", ErrInput)
	}

	type position struct {
		locator Locator
		kind    Kind
		index   uint32
	}
	seen := make(map[position]struct{}, len(records))
	for _, record := range records {
		event := record.Event
		if len(record.Script) > MaxScriptSize || !validEvent(scope, event) {
			return nil, fmt.Errorf("%w: script size or event fields", ErrInput)
		}
		key := position{event.Locator, event.Kind, event.Index}
		if _, duplicate := seen[key]; duplicate {
			return nil, fmt.Errorf("%w: duplicate event position", ErrInput)
		}
		seen[key] = struct{}{}
	}

	ordered := slices.Clone(records)
	slices.SortFunc(ordered, func(a, b Record) int {
		if order := bytes.Compare(a.Script, b.Script); order != 0 {
			return order
		}
		return compareEvents(a.Event, b.Event)
	})

	type group struct {
		start int
		end   int
		pages uint32
	}
	var groups []group
	var rowCount uint32
	for start := 0; start < len(ordered); {
		end := start + 1
		for end < len(ordered) && bytes.Equal(ordered[start].Script, ordered[end].Script) {
			end++
		}
		pages := pagesFor(uint32(end - start))
		if pages+1 > MaxRows-rowCount {
			return nil, fmt.Errorf("%w: snapshot row limit", ErrInput)
		}
		rowCount += pages + 1
		groups = append(groups, group{start, end, pages})
		start = end
	}

	s := &Snapshot{
		manifest: Manifest{
			Version:        Version,
			Scope:          scope,
			DirectoryCount: uint32(len(groups)),
			RowCount:       rowCount,
		},
		image: make([]byte, rowCount*RowSize),
	}
	next := s.manifest.DirectoryCount
	for index, group := range groups {
		script := ordered[group.start].Script
		e := extent{first: next, pages: group.pages, events: uint32(group.end - group.start)}
		encodeDirectory(s.row(uint32(index)), script, e)
		for ordinal := uint32(0); ordinal < group.pages; ordinal++ {
			start := group.start + int(ordinal)*EventsPerPage
			end := min(start+EventsPerPage, group.end)
			encodePage(s.row(next+ordinal), script, ordinal, ordered[start:end])
		}
		next += group.pages
	}
	s.nodes, s.manifest.RowsRoot = makeTree(s.image, rowCount, s.manifest.ProofDepth())
	return s, nil
}

// Manifest returns the committed address-space and branch metadata.
func (s *Snapshot) Manifest() Manifest { return s.manifest }

// Root returns the snapshot commitment for its canonical manifest.
func (s *Snapshot) Root() Hash { return s.manifest.Root() }

// Image returns a copy of the concatenated fixed-size rows.
func (s *Snapshot) Image() []byte { return bytes.Clone(s.image) }

// Rows returns each fixed-size row as an independent copy.
func (s *Snapshot) Rows() [][]byte {
	rows := make([][]byte, s.manifest.RowCount)
	for i := range rows {
		rows[i] = bytes.Clone(s.row(uint32(i)))
	}
	return rows
}

// Row returns a copy of one committed row.
func (s *Snapshot) Row(index uint32) ([]byte, error) {
	if index >= s.manifest.RowCount {
		return nil, fmt.Errorf("%w: row index %d", ErrInput, index)
	}
	return bytes.Clone(s.row(index)), nil
}

func (s *Snapshot) row(index uint32) []byte {
	start := index * RowSize
	return s.image[start : start+RowSize]
}

// Lookup searches the local directory. A miss returns the insertion index.
// A remote wallet can instead search the authenticated directory by privately
// reading rows at indices between zero and DirectoryCount.
func (s *Snapshot) Lookup(script []byte) (uint32, bool) {
	limit := int(s.manifest.DirectoryCount)
	keyAt := func(index int) []byte {
		row := s.row(uint32(index))
		size := binary.BigEndian.Uint16(row[1:3])
		return row[3 : 3+size]
	}
	index := sort.Search(limit, func(i int) bool {
		return bytes.Compare(keyAt(i), script) >= 0
	})
	return uint32(index), index < limit && bytes.Equal(keyAt(index), script)
}

// Proof returns an independent copy of the path for a physical row index.
func (s *Snapshot) Proof(index uint32) (Proof, error) {
	if index >= s.manifest.RowCount {
		return Proof{}, fmt.Errorf("%w: row index %d", ErrInput, index)
	}
	siblings := make([]Hash, 0, s.manifest.ProofDepth())
	position := len(s.nodes)/2 + int(index)
	for position > 1 {
		siblings = append(siblings, s.nodes[position^1])
		position >>= 1
	}
	return Proof{Index: index, Siblings: siblings}, nil
}

// VerifiedDirectory is an immutable script extent tied to its manifest.
// A zero value does not authorize reading or accepting any history.
type VerifiedDirectory struct {
	manifest Manifest
	script   []byte
	extent   extent
}

// Script returns a copy of the verified exact script key.
func (d VerifiedDirectory) Script() []byte { return bytes.Clone(d.script) }

// PageRange returns the first physical page index and the number of pages.
func (d VerifiedDirectory) PageRange() (uint32, uint32) {
	return d.extent.first, d.extent.pages
}

// EventCount returns the declared number of events in the extent.
func (d VerifiedDirectory) EventCount() uint32 { return d.extent.events }

// VerifyManifest checks canonical metadata against an independent trusted root.
func VerifyManifest(m Manifest, trustedRoot Hash) error {
	return m.authenticate(trustedRoot)
}

// VerifyDirectoryRow authenticates and parses a directory row for ordered
// discovery. VerifyDirectory also matches the returned key to a requested key.
func VerifyDirectoryRow(m Manifest, trustedRoot Hash, row ProvenRow) (VerifiedDirectory, error) {
	if err := m.authenticate(trustedRoot); err != nil {
		return VerifiedDirectory{}, err
	}
	script, e, err := checkDirectory(m, row)
	if err != nil {
		return VerifiedDirectory{}, err
	}
	return VerifiedDirectory{manifest: m, script: bytes.Clone(script), extent: e}, nil
}

// VerifyDirectory authenticates the extent for one requested script.
func VerifyDirectory(m Manifest, trustedRoot Hash, script []byte, row ProvenRow) (VerifiedDirectory, error) {
	directory, err := VerifyDirectoryRow(m, trustedRoot, row)
	if err != nil {
		return VerifiedDirectory{}, err
	}
	if !bytes.Equal(script, directory.script) {
		return VerifiedDirectory{}, ErrKey
	}
	return directory, nil
}

// VerifyAbsence checks adjacent authenticated directory rows bracketing the
// requested exact key. A nil bound denotes the corresponding end of the
// directory. An empty snapshot uses two nil bounds.
func VerifyAbsence(m Manifest, trustedRoot Hash, script []byte, lower, upper *ProvenRow) error {
	if len(script) > MaxScriptSize {
		return fmt.Errorf("%w: script exceeds profile size", ErrInput)
	}
	if err := m.authenticate(trustedRoot); err != nil {
		return err
	}
	if lower == nil && upper == nil {
		if m.DirectoryCount == 0 {
			return nil
		}
		return fmt.Errorf("%w: missing directory bounds", ErrIncomplete)
	}
	if lower != nil {
		key, _, err := checkDirectory(m, *lower)
		if err != nil {
			return err
		}
		if bytes.Compare(key, script) >= 0 {
			return ErrKey
		}
	}
	if upper != nil {
		key, _, err := checkDirectory(m, *upper)
		if err != nil {
			return err
		}
		if bytes.Compare(script, key) >= 0 {
			return ErrKey
		}
	}
	switch {
	case lower == nil && upper.Proof.Index == 0:
		return nil
	case upper == nil && lower.Proof.Index+1 == m.DirectoryCount:
		return nil
	case lower != nil && upper != nil && lower.Proof.Index+1 == upper.Proof.Index:
		return nil
	default:
		return fmt.Errorf("%w: directory bounds are not adjacent", ErrIncomplete)
	}
}

func checkDirectory(m Manifest, row ProvenRow) ([]byte, extent, error) {
	if row.Proof.Index >= m.DirectoryCount {
		return nil, extent{}, fmt.Errorf("%w: row index outside directory", ErrShape)
	}
	if err := m.checkRow(row); err != nil {
		return nil, extent{}, err
	}
	return decodeDirectory(m, row.Data)
}

// VerifyPages authenticates every page of a verified extent in ordinal order.
// On error it returns no events. Canonical row shape, exact keys, event counts
// and strict event order must all agree with the committed directory.
func VerifyPages(directory VerifiedDirectory, rows []ProvenRow) ([]Event, error) {
	e := directory.extent
	if e.events == 0 || len(rows) != int(e.pages) {
		return nil, fmt.Errorf("%w: wrong page count or unverified directory", ErrIncomplete)
	}
	events := make([]Event, 0, e.events)
	for i, row := range rows {
		ordinal := uint32(i)
		if row.Proof.Index != e.first+ordinal {
			return nil, fmt.Errorf("%w: page index differs from its extent", ErrShape)
		}
		if err := directory.manifest.checkRow(row); err != nil {
			return nil, err
		}
		script, err := decodeKey(row.Data, pageRow)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(script, directory.script) {
			return nil, ErrKey
		}
		count := min(EventsPerPage, int(e.events)-len(events))
		if binary.BigEndian.Uint32(row.Data[keyHeaderSize:]) != ordinal ||
			binary.BigEndian.Uint32(row.Data[keyHeaderSize+4:]) != uint32(count) ||
			!zero(row.Data[pageHeaderSize+count*eventSize:]) {

			return nil, fmt.Errorf("%w: page ordinal, count or padding", ErrShape)
		}
		for j := 0; j < count; j++ {
			start := pageHeaderSize + j*eventSize
			event := decodeEvent(row.Data[start : start+eventSize])
			if !validEvent(directory.manifest.Scope, event) ||
				(len(events) > 0 && compareEvents(events[len(events)-1], event) >= 0) {

				return nil, fmt.Errorf("%w: event fields or order", ErrShape)
			}
			events = append(events, event)
		}
	}
	return events, nil
}
