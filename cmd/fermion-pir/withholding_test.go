package main

import (
	"errors"
	"math/bits"
	"testing"
)

// Losing a share after a valid first page must leave the history unresolved.
// Both endpoints still see the full public request schedule.
func TestWithheldShareDiscardsHistory(t *testing.T) {
	manifest, pin, client, target := prepare(t, demoDirectories)
	directoryRounds := bits.Len32(manifest.DirectoryCount)
	withheld := errors.New("replica withheld its answer")
	peer := client.peers[0]
	var calls int
	client.peers[0] = func(request []byte) ([]byte, error) {
		calls++
		if calls == directoryRounds+2 {
			return nil, withheld
		}
		return peer(request)
	}

	events, found, err := restore(&client, manifest, pin, target,
		demoPageRounds)
	if !errors.Is(err, withheld) || found || len(events) != 0 {
		t.Fatalf("withheld page: found %v, events %v, err %v",
			found, events, err)
	}

	rounds := directoryRounds + demoPageRounds
	if calls != rounds || client.budget.Queries != uint64(2*rounds) {
		t.Fatalf("made %d calls to first peer, %d requests total",
			calls, client.budget.Queries)
	}
	width := uint64(client.domain.Shape.RowSize) + frameHeader
	wantBytes := uint64(2*rounds-1) * width
	if client.budget.ResponseBytes != wantBytes {
		t.Fatalf("received %d bytes, want %d",
			client.budget.ResponseBytes, wantBytes)
	}
}
