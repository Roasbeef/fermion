package walletrestore

import (
	"errors"
	"testing"

	"github.com/btcsuite/btcd/address/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/roasbeef/fermion/archive"
)

func TestDiscoveryRejectsMissingCoverage(t *testing.T) {
	snapshot, err := archive.Build(archive.Scope{StartHeight: 1, StopHeight: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var calls [2]uint32
	derive := func(branch Branch, index uint32) (address.Address, error) {
		calls[branch]++
		key := [20]byte{byte(branch), byte(index)}
		return address.NewAddressWitnessPubKeyHash(key[:], &chaincfg.MainNetParams)
	}
	var fetched int
	fetch := func([]byte) (Evidence, error) {
		fetched++
		return Evidence{}, nil
	}
	complete, err := Discover(snapshot.Manifest(), snapshot.Root(), 2, 2, derive, fetch)
	if err != nil || !complete.ok || calls != [2]uint32{2, 2} || fetched != 4 || len(complete.records) != 0 {
		t.Fatalf("wrong canonical empty discovery: calls %v, fetched %d, error %v",
			calls, fetched, err)
	}

	incomplete, err := Discover(snapshot.Manifest(), snapshot.Root(), 2, 1, derive, fetch)
	if !errors.Is(err, ErrIncomplete) || incomplete.ok || fetched != 4 {
		t.Fatalf("discovery accepted a limit below the gap: %v", err)
	}

	incomplete, err = Discover(snapshot.Manifest(), snapshot.Root(), 2, 2, derive,
		func([]byte) (Evidence, error) {
			return Evidence{Pages: []archive.ProvenRow{{}}}, nil
		})
	if !errors.Is(err, ErrIncomplete) || incomplete.ok {
		t.Fatalf("discovery accepted malformed absence evidence: %v", err)
	}
}
