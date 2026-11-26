package archive

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"testing"
)

var fixtureScope = Scope{
	GenesisHash: Hash{1}, StartHeight: 1, StopHeight: 3, StopHash: Hash{2},
	PriorStateRoot: Hash{3}, HeadersRoot: Hash{4},
}

func eventAt(height, tx uint32, kind Kind, index uint32) Event {
	event := Event{
		Locator:  Locator(uint64(height)<<32 | uint64(tx)),
		Kind:     kind,
		Index:    index,
		Outpoint: Outpoint{TxID: Hash{byte(height), byte(tx)}, Index: index},
	}
	if kind == Receive {
		event.Value = uint64(index) + 10
	} else {
		event.Outpoint = Outpoint{TxID: Hash{0xaa}, Index: index + 1}
	}
	return event
}

func fixture(t *testing.T) (*Snapshot, []Record, []Event) {
	t.Helper()
	events := []Event{
		eventAt(1, 1, Receive, 0),
		eventAt(1, 1, Receive, 1),
		eventAt(1, 1, Spend, 0),
		eventAt(1, 1, Spend, 1),
		eventAt(1, 2, Spend, 0),
		eventAt(2, 1, Receive, 0),
		eventAt(2, 1, Spend, 0),
	}
	records := []Record{
		{[]byte{0x30}, eventAt(3, 0, Receive, 0)},
		{[]byte{0x10}, eventAt(1, 1, Receive, 2)},
	}
	for _, event := range events {
		records = append(records, Record{[]byte{0x20}, event})
	}
	slices.Reverse(records)
	snapshot, err := Build(fixtureScope, records)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot, records, events
}

func proven(t *testing.T, snapshot *Snapshot, index uint32) ProvenRow {
	t.Helper()
	data, err := snapshot.Row(index)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := snapshot.Proof(index)
	if err != nil {
		t.Fatal(err)
	}
	return ProvenRow{data, proof}
}

func authenticatedExtent(t *testing.T, snapshot *Snapshot, script []byte) VerifiedDirectory {
	t.Helper()
	index, found := snapshot.Lookup(script)
	if !found {
		t.Fatalf("fixture script %x was missing", script)
	}
	dir, err := VerifyDirectory(snapshot.Manifest(), snapshot.Root(), script,
		proven(t, snapshot, index))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func extentPages(t *testing.T, snapshot *Snapshot, dir VerifiedDirectory) []ProvenRow {
	t.Helper()
	first, count := dir.PageRange()
	pages := make([]ProvenRow, count)
	for i := range pages {
		pages[i] = proven(t, snapshot, first+uint32(i))
	}
	return pages
}

func TestCanonicalPagination(t *testing.T) {
	snapshot, records, want := fixture(t)
	manifest := snapshot.Manifest()
	if manifest.DirectoryCount != 3 || manifest.RowCount != 7 ||
		manifest.ProofDepth() != 3 {

		t.Fatalf("unexpected padded Merkle tree shape: %+v", manifest)
	}

	slices.Reverse(records)
	again, err := Build(fixtureScope, records)
	if err != nil || again.Root() != snapshot.Root() ||
		!bytes.Equal(again.Image(), snapshot.Image()) {

		t.Fatalf("input permutation changed the image: %v", err)
	}

	dir := authenticatedExtent(t, snapshot, []byte{0x20})
	first, pages := dir.PageRange()
	if first != 4 || pages != 2 || dir.EventCount() != 7 {
		t.Fatalf("extent starts at %d, has %d pages and %d events",
			first, pages, dir.EventCount())
	}
	got, err := VerifyPages(dir, extentPages(t, snapshot, dir))
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("history = %+v, err = %v, want %+v", got, err, want)
	}

	// Full and partial pages both have the same physical row size.
	for _, row := range snapshot.Rows() {
		if len(row) != RowSize {
			t.Fatalf("row is %d bytes, want %d", len(row), RowSize)
		}
	}
}

func TestRootAndLocatorVector(t *testing.T) {
	locator, err := NewLocator(1, 2)
	if err != nil || locator.Height() != 1 || locator.TxPosition() != 2 {
		t.Fatalf("locator %v, err = %v", locator, err)
	}
	encoded := locator.Bytes()
	if got := hex.EncodeToString(encoded[:]); got != "0000000100000002" {
		t.Fatalf("locator wire bytes = %s", got)
	}
	max, err := NewLocator(math.MaxUint32, math.MaxUint32)
	if err != nil || max != Locator(math.MaxUint64) {
		t.Fatalf("NewLocator at limit = %v, err = %v", max, err)
	}
	for _, pair := range [][2]uint64{{1 << 32, 0}, {0, 1 << 32}} {
		if _, err := NewLocator(pair[0], pair[1]); !errors.Is(err, ErrInput) {
			t.Fatalf("NewLocator overflow %v returned %v", pair, err)
		}
	}

	// Hash vector independently computed from the v1 serialization.
	scope := fixtureScope
	scope.StopHeight = 2
	snapshot, err := Build(scope, []Record{{
		Script: []byte{0x51},
		Event: Event{
			Locator: locator, Kind: Receive, Index: 3, Value: 45,
			Outpoint: Outpoint{TxID: Hash{0xaa}, Index: 3},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	root := snapshot.Root()
	const expected = "a8db6b53e45f1865547fbf2e673f49bf05925344e399ac69ce2856a50b235038"
	if got := hex.EncodeToString(root[:]); got != expected {
		t.Fatalf("manifest root = %s, want %s", got, expected)
	}
}

func TestScopeAndImmutableCopies(t *testing.T) {
	snapshot, input, want := fixture(t)
	m := snapshot.Manifest()
	root := snapshot.Root()
	for _, entry := range input {
		clear(entry.Script)
	}
	clear(snapshot.Image())
	for _, row := range snapshot.Rows() {
		clear(row)
	}
	row := proven(t, snapshot, 1)
	directory, err := VerifyDirectoryRow(m, root, row)
	if err != nil {
		t.Fatal(err)
	}
	clear(row.Data)
	clear(row.Proof.Siblings)
	clear(directory.Script())
	got, err := VerifyPages(directory, extentPages(t, snapshot, directory))
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("copies changed the history: %+v, err = %v", got, err)
	}
	if !bytes.Equal(directory.Script(), []byte{0x20}) ||
		!bytes.Equal(snapshot.Image(), bytes.Join(snapshot.Rows(), nil)) {

		t.Fatal("copy changed stored script or image")
	}

	otherBranch := m
	otherBranch.Scope.StopHash[0] ^= 1
	if err := VerifyManifest(otherBranch, root); !errors.Is(err, ErrManifest) {
		t.Fatalf("manifest on another branch returned %v", err)
	}
	if _, err := VerifyDirectory(otherBranch, root, []byte{0x20},
		proven(t, snapshot, 1)); !errors.Is(err, ErrManifest) {

		t.Fatalf("accepted directory with another branch: %v", err)
	}
}

func TestExactScriptKeys(t *testing.T) {
	scripts := [][]byte{nil, {0}, {0, 0}, make([]byte, MaxScriptSize)}
	records := make([]Record, len(scripts))
	for i, script := range scripts {
		records[i] = Record{script, eventAt(1, 0, Receive, uint32(i))}
	}
	snapshot, err := Build(fixtureScope, records)
	if err != nil {
		t.Fatal(err)
	}
	for i, script := range scripts {
		index, found := snapshot.Lookup(script)
		if !found || index != uint32(i) {
			t.Fatalf("key %x at wrong index: %d, %v", script, index, found)
		}
		dir := authenticatedExtent(t, snapshot, script)
		pages := extentPages(t, snapshot, dir)
		got, err := VerifyPages(dir, pages)
		if err != nil || len(got) != 1 || got[0] != records[i].Event {
			t.Fatalf("key %x returned %+v: %v", script, got, err)
		}
	}
	if _, err := VerifyDirectory(snapshot.Manifest(), snapshot.Root(),
		scripts[2], proven(t, snapshot, 1)); !errors.Is(err, ErrKey) {

		t.Fatalf("directory for a different exact key returned %v", err)
	}
}

func TestRejectInvalidProjection(t *testing.T) {
	valid := Record{[]byte{0xaa}, eventAt(1, 0, Receive, 0)}
	longScript := Record{make([]byte, MaxScriptSize+1), valid.Event}
	wrongKind := valid
	wrongKind.Event.Kind = Spend + 1
	early := valid
	early.Event.Locator = 0
	badReceive := valid
	badReceive.Event.Outpoint.Index++
	badSpend := Record{valid.Script, eventAt(1, 0, Spend, 0)}
	badSpend.Event.Value++
	otherScript := Record{[]byte{0xbb}, valid.Event}
	rowOverflow := make([]Record, MaxRows/2+1)
	for i := range rowOverflow {
		key := binary.BigEndian.AppendUint32(nil, uint32(i))
		rowOverflow[i] = Record{key, eventAt(1, 0, Receive, uint32(i))}
	}
	for name, records := range map[string][]Record{
		"long script":           {longScript},
		"unknown kind":          {wrongKind},
		"outside interval":      {early},
		"wrong receive index":   {badReceive},
		"nonzero spend value":   {badSpend},
		"duplicate position":    {valid, valid},
		"duplicate across keys": {valid, otherScript},
		"too many rows":         rowOverflow,
		"too many events":       make([]Record, MaxEvents+1),
	} {
		t.Run(name, func(t *testing.T) {
			if snapshot, err := Build(fixtureScope, records); snapshot != nil ||
				!errors.Is(err, ErrInput) {

				t.Fatalf("Build returned %v, err = %v", snapshot != nil, err)
			}
		})
	}
	reversed := fixtureScope
	reversed.StartHeight = reversed.StopHeight + 1
	if _, err := Build(reversed, nil); !errors.Is(err, ErrInput) {
		t.Fatalf("Build reversed scope returned %v", err)
	}
}
