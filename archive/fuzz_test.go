package archive

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
)

// FuzzAuthenticatedHistory pins both the manifest and its root before
// mutating directory and page replies. A failed page can never release an
// authenticated prefix of the history.
func FuzzAuthenticatedHistory(f *testing.F) {
	script := []byte{0x51}
	want := make([]Event, EventsPerPage+1)
	records := make([]Record, len(want))
	for i := range want {
		want[i] = eventAt(1, 2, Receive, uint32(i))
		records[i] = Record{Script: script, Event: want[i]}
	}
	snapshot, err := Build(fixtureScope, records)
	if err != nil {
		f.Fatal(err)
	}
	manifest, root := snapshot.Manifest(), snapshot.Root()
	directory := encodeFuzzRow(f, snapshot, 0)
	first := encodeFuzzRow(f, snapshot, 1)
	final := encodeFuzzRow(f, snapshot, 2)
	f.Add(directory, first, final)
	f.Add(directory, final, first)

	// Change the declared event count while retaining a two-page extent.
	extent := bytes.Clone(directory)
	binary.BigEndian.PutUint32(extent[4+keyHeaderSize+8:], uint32(len(want)+1))
	f.Add(extent, first, final)

	badEvent := bytes.Clone(final)
	badEvent[4+pageHeaderSize+eventSize-1] ^= 1
	f.Add(directory, first, badEvent)

	badIndex := bytes.Clone(final)
	binary.BigEndian.PutUint32(badIndex[:4], 1)
	f.Add(directory, first, badIndex)

	badPath := bytes.Clone(final)
	badPath[len(badPath)-1] ^= 1
	f.Add(directory, first, badPath)
	f.Add(directory, first, final[:len(final)-len(Hash{})])

	f.Fuzz(func(t *testing.T, dirBytes, firstBytes, finalBytes []byte) {
		exact := bytes.Equal(dirBytes, directory) &&
			bytes.Equal(firstBytes, first) && bytes.Equal(finalBytes, final)

		dirRow, dirOK := decodeFuzzRow(dirBytes, manifest.ProofDepth())
		firstRow, firstOK := decodeFuzzRow(firstBytes, manifest.ProofDepth())
		finalRow, finalOK := decodeFuzzRow(finalBytes, manifest.ProofDepth())
		if !dirOK || !firstOK || !finalOK {
			if exact {
				t.Fatal("fixture failed test framing")
			}
			return
		}
		dir, err := VerifyDirectory(manifest, root, script, dirRow)
		if err != nil {
			if exact {
				t.Fatalf("fixture directory failed verification: %v", err)
			}
			if dir.EventCount() != 0 {
				t.Fatal("invalid directory released a verified extent")
			}
			return
		}
		got, err := VerifyPages(dir, []ProvenRow{firstRow, finalRow})
		if exact {
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("fixture history changed: %v, %v", got, err)
			}
		} else if err == nil || got != nil {
			t.Fatalf("mutated reply released history: %v, %v", got, err)
		}
	})
}

// The fuzz fixture uses a test-only envelope of index, row and siblings.
func encodeFuzzRow(f *testing.F, snapshot *Snapshot, index uint32) []byte {
	f.Helper()
	row, err := snapshot.Row(index)
	if err != nil {
		f.Fatal(err)
	}
	proof, err := snapshot.Proof(index)
	if err != nil {
		f.Fatal(err)
	}
	data := binary.BigEndian.AppendUint32(nil, proof.Index)
	data = append(data, row...)
	for _, sibling := range proof.Siblings {
		data = append(data, sibling[:]...)
	}
	return data
}

func decodeFuzzRow(data []byte, depth int) (ProvenRow, bool) {
	const indexSize = 4
	const hashSize = len(Hash{})

	// Allow a missing or extra full sibling and leave proof shape checks
	// to the verifier. Bound all allocations before interpreting bytes.
	if len(data) < indexSize ||
		len(data) > indexSize+RowSize+(depth+1)*hashSize {

		return ProvenRow{}, false
	}
	rowEnd := min(len(data), indexSize+RowSize)
	path := data[rowEnd:]
	if len(path)%hashSize != 0 {
		return ProvenRow{}, false
	}
	proof := Proof{
		Index:    binary.BigEndian.Uint32(data[:indexSize]),
		Siblings: make([]Hash, len(path)/hashSize),
	}
	for i := range proof.Siblings {
		proof.Siblings[i] = Hash(path[i*hashSize : (i+1)*hashSize])
	}
	return ProvenRow{Data: data[indexSize:rowEnd], Proof: proof}, true
}
