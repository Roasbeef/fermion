package main

import (
	"encoding/hex"
	"os"
	"slices"
	"testing"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"

	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/extract"
)

// TestHistoricalSpendThroughPIR starts from Bitcoin block data and finishes
// at the wallet-facing history. At height 170 the same script spent its coin
// from height 9 and received change in the spending transaction.
func TestHistoricalSpendThroughPIR(t *testing.T) {
	hash := func(display string) chainhash.Hash {
		t.Helper()
		h, err := chainhash.NewHashFromStr(display)
		if err != nil {
			t.Fatal(err)
		}
		return *h
	}

	file, err := os.Open("../../extract/testdata/mainnet-0-171.dat")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	source := func(_ uint32) ([]byte, error) {
		return extract.ReadBlockRecord(file, wire.MainNet)
	}
	initial, err := extract.NewState(hash(
		"000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f",
	), chainhash.Hash{}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}

	anchor := extract.Pin{
		PriorRoot:  initial.Commitment(),
		StopHeight: 168,
		StopHash:   hash("00000000567e95797f93675ac23683ae3787b183bb36859c18d9220f3fa66a69"),
	}
	prior, err := extract.Replay(initial, anchor, source)
	if err != nil {
		t.Fatal(err)
	}
	pin := extract.Pin{
		PriorRoot:  prior.Commitment(),
		StopHeight: 171,
		StopHash:   hash("00000000c9ec538cab7f38ef9c67a95742f56ab07b0a37c5be6b02808dbfb4e0"),
	}
	snapshot, err := extract.Build(prior, pin, source)
	if err != nil {
		t.Fatal(err)
	}

	domain, peers, err := replicaTable(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	client := transport{domain: domain, peers: peers}
	script, err := hex.DecodeString("410411db93e1dcdb8a016b49840f8c53bc1eb68a382e97b1482ecad7b148a69" +
		"09a5cb2e0eaddfb84ccf9744464f82e160bfa9b8b64f9d4c03f999b8643f656b412a3ac")
	if err != nil {
		t.Fatal(err)
	}
	// Pin this fixture independently of both replica responses.
	root := archive.Hash{
		0x6f, 0x7a, 0x7e, 0x70, 0x32, 0x0a, 0x21, 0xba,
		0x8d, 0xd2, 0xf4, 0xaa, 0x20, 0xf7, 0xad, 0xaf,
		0x23, 0x0b, 0x8e, 0x2d, 0x62, 0xb5, 0x90, 0xcd,
		0xfe, 0x45, 0x79, 0xa4, 0x54, 0x62, 0x09, 0xb5,
	}
	got, found, err := restore(&client, snapshot.Manifest(), root, script, 1)
	if err != nil || !found {
		t.Fatalf("restore: found %v, err %v", found, err)
	}

	position, err := archive.NewLocator(170, 1)
	if err != nil {
		t.Fatal(err)
	}
	changeTx := hash("f4184fc596403b9d638783cf57adfe4c75c605f6356fbc91338530e9831e9e16")
	fundingTx := hash("0437cd7f8525ceed2324359c2d0ba26006d92d856a9c20fa0241106ee5a597c9")
	want := []archive.Event{
		{
			Locator: position, Kind: archive.Receive, Index: 1,
			Outpoint: archive.Outpoint{TxID: changeTx, Index: 1},
			Value:    4_000_000_000,
		},
		{
			Locator: position, Kind: archive.Spend, Index: 0,
			Outpoint: archive.Outpoint{TxID: fundingTx, Index: 0},
		},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("history for the funding script: got %+v, want %+v", got, want)
	}
}
