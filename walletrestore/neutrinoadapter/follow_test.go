package neutrinoadapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/btcsuite/btcd/address/v2"
	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/walletrestore"
)

func followTip(t *testing.T, wallet *walletrestore.Wallet, chain fixtureChain) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Follow(ctx, wallet, chain, params) }()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	best, _ := chain.BestBlock()
	for wallet.Cursor() != (walletrestore.Stamp{Height: uint32(best.Height), Hash: best.Hash}) {
		select {
		case err := <-done:
			t.Fatalf("rescan stopped at %+v: %v", wallet.Cursor(), err)
		case <-ticker.C:
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected rescan result: %v", err)
	}
}

func TestArchiveHandoffReplay(t *testing.T) {
	base := walletrestore.Stamp{Hash: params.GenesisBlock.BlockHash()}
	addr, err := derive(walletrestore.Receive, 0)
	if err != nil {
		t.Fatal(err)
	}
	watched, err := txscript.PayToAddrScript(addr)
	if err != nil {
		t.Fatal(err)
	}
	foreign := []byte{txscript.OP_TRUE}
	prefix := fixtureChain{[]*wire.MsgBlock{params.GenesisBlock}, make(map[chainhash.Hash]*gcs.Filter)}
	prefix = appendBlock(t, prefix, 1, watched, 24, nil, nil)
	stale := appendBlock(t, prefix, 2, watched, 1, nil, nil)
	spend := wire.NewMsgTx(2)
	coin := prefix.blocks[1].Transactions[0].TxHash()
	spend.AddTxIn(wire.NewTxIn(&wire.OutPoint{Hash: coin}, nil, nil))
	spend.AddTxOut(wire.NewTxOut(1, foreign))
	stale = appendBlock(t, stale, 3, foreign, 1, spend, watched)
	stale = appendBlock(t, stale, 4, foreign, 1, nil, nil)
	snapshot := buildArchive(t, stale, 2)
	path := filepath.Join(t.TempDir(), "restore.json")
	open := func() *walletrestore.Wallet {
		wallet, err := walletrestore.Open(path, base)
		if err != nil {
			t.Fatal(err)
		}
		return wallet
	}
	wallet := open()
	failed, err := walletrestore.Discover(snapshot.Manifest(), snapshot.Root(), 2, 5,
		derive, evidence(t, snapshot, true))
	if !errors.Is(err, walletrestore.ErrIncomplete) ||
		!errors.Is(wallet.ApplyArchive(stale, failed), walletrestore.ErrIncomplete) ||
		wallet.Cursor() != base || len(wallet.Records()) != 0 {

		t.Fatalf("withheld history moved wallet: %v", err)
	}

	var derived []string
	tracked := func(branch walletrestore.Branch, index uint32) (address.Address, error) {
		derived = append(derived, fmt.Sprintf("%d/%d", branch, index))
		return derive(branch, index)
	}
	history, err := walletrestore.Discover(snapshot.Manifest(), snapshot.Root(), 2, 5,
		tracked, evidence(t, snapshot, false))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(derived, []string{"0/0", "0/1", "0/2", "1/0", "1/1"}) {
		t.Fatalf("wrong receive or empty change gap: %v", derived)
	}
	// Interruption before publication leaves neither history nor cursor
	// visible. Force the atomic rename to fail and then reopen.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := wallet.ApplyArchive(stale, history); err == nil {
		t.Fatal("atomic replacement unexpectedly succeeded")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	wallet = open()
	if wallet.Cursor() != base || len(wallet.Records()) != 0 {
		t.Fatal("interrupted commit exposed partial state")
	}
	if err := wallet.ApplyArchive(stale, history); err != nil {
		t.Fatal(err)
	}
	wallet = open()
	if wallet.Cursor().Height != 2 || len(wallet.Records()) != 25 {
		t.Fatalf("restart lost cursor or archive events: %+v", wallet.Cursor())
	}
	if err := wallet.ApplyArchive(stale, history); err != nil {
		t.Fatal(err)
	}
	followTip(t, wallet, stale)
	if got, want := wallet.Records(), oracle(t, stale, watched); !reflect.DeepEqual(got, want) {
		t.Fatalf("old chain oracle mismatch: got %d records, want %d", len(got), len(want))
	}

	replacement := appendBlock(t, prefix, 12, foreign, 1, nil, nil)
	replacement = appendBlock(t, replacement, 13, watched, 1, spend, watched)
	if err := Follow(context.Background(), wallet, replacement, params); !errors.Is(err, walletrestore.ErrChain) {
		t.Fatalf("orphaned persisted start was accepted: %v", err)
	}
	common := walletrestore.Stamp{Height: 1, Hash: prefix.blocks[1].BlockHash()}
	if err := wallet.Rewind(replacement, common); err != nil {
		t.Fatal(err)
	}
	if wallet.Cursor() != base || len(wallet.Records()) != 0 {
		t.Fatal("reorg through archive retained an incomplete archive prefix")
	}
	if err := wallet.ApplyArchive(replacement, history); !errors.Is(err, walletrestore.ErrChain) {
		t.Fatalf("orphaned archive reply was accepted: %v", err)
	}

	snapshot = buildArchive(t, replacement, 2)
	history, err = walletrestore.Discover(snapshot.Manifest(), snapshot.Root(), 2, 5,
		derive, evidence(t, snapshot, false))
	if err != nil {
		t.Fatal(err)
	}
	if err := wallet.ApplyArchive(replacement, history); err != nil {
		t.Fatal(err)
	}
	followTip(t, wallet, replacement)
	wallet = open()
	if got, want := wallet.Records(), oracle(t, replacement, watched); !reflect.DeepEqual(got, want) {
		t.Fatalf("new chain oracle mismatch: got %d records, want %d", len(got), len(want))
	}
	if want := (walletrestore.Stamp{Height: 3, Hash: replacement.blocks[3].BlockHash()}); wallet.Cursor() != want {
		t.Fatalf("cursor %v, want %v", wallet.Cursor(), want)
	}
}
