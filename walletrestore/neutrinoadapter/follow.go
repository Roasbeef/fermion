// Package neutrinoadapter connects a wallet restore journal to Neutrino.
package neutrinoadapter

import (
	"context"
	"sync"

	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/lightninglabs/neutrino/filtermatch"
	"github.com/lightninglabs/neutrino/headerfs"
	"github.com/lightninglabs/neutrino/rescan"
	"github.com/roasbeef/fermion/walletrestore"
)

// Follow starts a Neutrino rescan using the committed cursor as the last
// covered block. It stops on a disconnect or a rejected callback. Reconcile
// the cursor with the accepted chain before restarting after ErrChain.
func Follow(ctx context.Context, w *walletrestore.Wallet, chain rescan.ChainSource,
	params *chaincfg.Params) error {

	start, header, addresses, coins, err := w.ScanStart(chain, params)
	if err != nil {
		return err
	}
	inputs := make([]filtermatch.InputWithScript, len(coins))
	for i, coin := range coins {
		inputs[i] = filtermatch.InputWithScript{
			OutPoint: coin.OutPoint, PkScript: coin.PkScript,
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var callbackErr error
	var failOnce sync.Once
	fail := func(err error) {
		failOnce.Do(func() {
			callbackErr = err
			cancel()
		})
	}
	scan, err := rescan.NewRescanActor(rescan.ActorConfig{
		Chain: chain,
		StartStamp: headerfs.BlockStamp{
			Height: int32(start.Height), Hash: start.Hash,
		},
		StartHeader: header,
		WatchAddrs:  addresses,
		WatchInputs: inputs,
		Callbacks: rescan.Callbacks{
			OnFilteredBlockConnected: func(height int32,
				header *wire.BlockHeader, txs []*btcutil.Tx) {

				if ctx.Err() == nil {
					if err := w.Connect(chain, height, header, txs); err != nil {
						fail(err)
					}
				}
			},
			OnFilteredBlockDisconnected: func(_ int32, _ *wire.BlockHeader) {
				fail(walletrestore.ErrChain)
			},
		},
	})
	if err != nil {
		return err
	}
	scan.Start()
	select {
	case <-scan.Done():
	case <-ctx.Done():
		scan.Stop()
	}
	scan.WaitForShutdown()
	if callbackErr != nil {
		return callbackErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return scan.Err()
}
