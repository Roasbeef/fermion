package archive

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestVerifiedAbsence(t *testing.T) {
	snapshot, _, _ := fixture(t)
	m, root := snapshot.Manifest(), snapshot.Root()
	first := proven(t, snapshot, 0)
	middle := proven(t, snapshot, 1)
	last := proven(t, snapshot, 2)
	page := proven(t, snapshot, 3)
	corrupt := proven(t, snapshot, 1)
	corrupt.Proof.Siblings[0][0] ^= 1
	for _, test := range []struct {
		name         string
		script       byte
		lower, upper *ProvenRow
		wantErr      error
	}{
		{"before first", 0x08, nil, &first, nil},
		{"between entries", 0x18, &first, &middle, nil},
		{"after last", 0x38, &last, nil, nil},
		{"skips present key", 0x20, &first, &last, ErrIncomplete},
		{"equal to bound", 0x20, &first, &middle, ErrKey},
		{"misplaced first bound", 0x18, nil, &middle, ErrIncomplete},
		{"misplaced last bound", 0x28, &middle, nil, ErrIncomplete},
		{"bounds missing", 0x15, nil, nil, ErrIncomplete},
		{"page used as directory", 0x38, &page, nil, ErrShape},
		{"tampered neighbor", 0x18, &first, &corrupt, ErrProof},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := VerifyAbsence(m, root, []byte{test.script},
				test.lower, test.upper)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("VerifyAbsence = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestEmptySnapshot(t *testing.T) {
	snapshot, err := Build(fixtureScope, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, root := snapshot.Manifest(), snapshot.Root()
	if m.DirectoryCount != 0 || m.RowCount != 0 ||
		m.ProofDepth() != 0 || len(snapshot.Image()) != 0 {

		t.Fatalf("unexpected empty manifest: %+v", m)
	}
	if index, found := snapshot.Lookup([]byte{0x51}); found || index != 0 {
		t.Fatalf("empty lookup = %d, %v", index, found)
	}
	if err := VerifyAbsence(m, root, []byte{0x51}, nil, nil); err != nil {
		t.Fatalf("canonical empty snapshot failed verification: %v", err)
	}
	if err := VerifyAbsence(m, Hash{}, []byte{0x51},
		nil, nil); !errors.Is(err, ErrManifest) {

		t.Fatalf("empty snapshot without root returned %v", err)
	}
	if err := VerifyAbsence(m, root, make([]byte, MaxScriptSize+1),
		nil, nil); !errors.Is(err, ErrInput) {

		t.Fatalf("unsupported script returned %v", err)
	}
	m.RowsRoot[0] ^= 1
	if err := VerifyAbsence(m, m.Root(), []byte{0x51},
		nil, nil); !errors.Is(err, ErrManifest) {

		t.Fatalf("noncanonical empty root returned %v", err)
	}
}

func TestPageOmissionAndSubstitution(t *testing.T) {
	snapshot, records, _ := fixture(t)
	dir := authenticatedExtent(t, snapshot, []byte{0x20})
	pages := extentPages(t, snapshot, dir)
	otherDir := authenticatedExtent(t, snapshot, []byte{0x30})
	otherPage := extentPages(t, snapshot, otherDir)[0]
	first := pages[0].Proof.Index
	malformed := proven(t, snapshot, first)
	malformed.Data = malformed.Data[:RowSize-1]
	badPath := proven(t, snapshot, first)
	badPath.Proof.Siblings = append(badPath.Proof.Siblings, Hash{})
	forged := proven(t, snapshot, first)
	forged.Data[pageHeaderSize+56] ^= 1
	for _, test := range []struct {
		name    string
		rows    []ProvenRow
		wantErr error
	}{
		{"missing final page", pages[:1], ErrIncomplete},
		{"repeated ordinal", []ProvenRow{pages[0], pages[0]}, ErrShape},
		{"swapped pages", []ProvenRow{pages[1], pages[0]}, ErrShape},
		{"other script's page", []ProvenRow{pages[0], otherPage}, ErrShape},
		{"wrong index for data", []ProvenRow{
			{pages[1].Data, pages[0].Proof}, pages[1],
		}, ErrProof},
		{"short row", []ProvenRow{malformed, pages[1]}, ErrProof},
		{"path has extra sibling", []ProvenRow{badPath, pages[1]}, ErrProof},
		{"changed event", []ProvenRow{forged, pages[1]}, ErrProof},
	} {
		t.Run(test.name, func(t *testing.T) {
			events, err := VerifyPages(dir, test.rows)
			if events != nil || !errors.Is(err, test.wantErr) {
				t.Fatalf("VerifyPages = %v, err = %v, want %v",
					events, err, test.wantErr)
			}
		})
	}
	if events, err := VerifyPages(VerifiedDirectory{}, nil); events != nil || !errors.Is(err, ErrIncomplete) {

		t.Fatalf("zero directory produced events %v or wrong error %v", events, err)
	}

	// Omitting a real event creates a different commitment. A presenter can
	// construct that commitment, but it cannot satisfy the root already
	// independently accepted by the wallet.
	omitted, err := Build(fixtureScope, records[1:])
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyManifest(omitted.Manifest(),
		snapshot.Root()); !errors.Is(err, ErrManifest) {

		t.Fatalf("truncated projection accepted under original root: %v", err)
	}
}

// altered constructs an internally consistent Merkle path for malformed row
// content to ensure the parser rejects it even under a newly supplied root.
func altered(snapshot *Snapshot, index uint32, mutate func([]byte)) *Snapshot {
	copy := *snapshot
	copy.image = snapshot.Image()
	mutate(copy.row(index))
	m := &copy.manifest
	copy.nodes, m.RowsRoot = makeTree(copy.image, m.RowCount, m.ProofDepth())
	return &copy
}

func TestRejectCommittedMalformedDirectory(t *testing.T) {
	snapshot, _, _ := fixture(t)
	script := []byte{0x20}
	const index = 1
	for name, mutate := range map[string]func([]byte){
		"wrong row kind": func(row []byte) { row[0] = pageRow },
		"key length":     func(row []byte) { row[2] = MaxScriptSize + 1 },
		"key padding":    func(row []byte) { row[4] = 1 },
		"row padding":    func(row []byte) { row[RowSize-1] = 1 },
		"extent in directory": func(row []byte) {
			binary.BigEndian.PutUint32(row[keyHeaderSize:], 0)
		},
		"extent beyond image": func(row []byte) {
			binary.BigEndian.PutUint32(row[keyHeaderSize:], math.MaxUint32)
		},
		"wrong page count": func(row []byte) {
			binary.BigEndian.PutUint32(row[keyHeaderSize+4:], 1)
		},
		"event count overflow": func(row []byte) {
			binary.BigEndian.PutUint32(row[keyHeaderSize+8:], math.MaxUint32)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := altered(snapshot, index, mutate)
			_, err := VerifyDirectory(s.Manifest(), s.Root(), script,
				proven(t, s, index))
			if !errors.Is(err, ErrShape) {
				t.Fatalf("VerifyDirectory = %v, want ErrShape", err)
			}
		})
	}
}

func TestRejectCommittedMalformedPage(t *testing.T) {
	snapshot, _, _ := fixture(t)
	dir := authenticatedExtent(t, snapshot, []byte{0x20})
	first, _ := dir.PageRange()
	for _, test := range []struct {
		name    string
		ordinal uint32
		mutate  func([]byte)
		want    error
	}{
		{"wrong key", 0, func(row []byte) { row[3] ^= 1 }, ErrKey},
		{"row padding", 1, func(row []byte) { row[RowSize-1] = 1 }, ErrShape},
		{"wrong ordinal", 0, func(row []byte) {
			binary.BigEndian.PutUint32(row[keyHeaderSize:], 1)
		}, ErrShape},
		{"truncated committed count", 0, func(row []byte) {
			binary.BigEndian.PutUint32(row[keyHeaderSize+4:], 5)
		}, ErrShape},
		{"unknown event kind", 0, func(row []byte) {
			row[pageHeaderSize+8] = byte(Spend + 1)
		}, ErrShape},
		{"outside interval", 0, func(row []byte) {
			binary.BigEndian.PutUint64(row[pageHeaderSize:], 0)
		}, ErrShape},
		{"duplicate event", 0, func(row []byte) {
			copy(row[pageHeaderSize+eventSize:], row[pageHeaderSize:pageHeaderSize+eventSize])
		}, ErrShape},
		{"duplicate across pages", 1, func(row []byte) {
			previous := pageHeaderSize + (EventsPerPage-1)*eventSize
			copy(row[pageHeaderSize:], snapshot.row(first)[previous:previous+eventSize])
		}, ErrShape},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := altered(snapshot, first+test.ordinal, test.mutate)
			dir := authenticatedExtent(t, s, []byte{0x20})
			got, err := VerifyPages(dir, extentPages(t, s, dir))
			if got != nil || !errors.Is(err, test.want) {
				t.Fatalf("VerifyPages returned %v, %v, want %v", got, err, test.want)
			}
		})
	}
}
