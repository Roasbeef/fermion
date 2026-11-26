package neutrinoadapter

import (
	"context"
	"testing"
	"time"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/lightninglabs/neutrino/blockntfns"
	"github.com/lightninglabs/neutrino/headerfs"
	"github.com/roasbeef/fermion/walletrestore"
)

type fixtureChain struct {
	blocks  []*wire.MsgBlock
	filters map[chainhash.Hash]*gcs.Filter
}

func (c fixtureChain) BestBlock() (*headerfs.BlockStamp, error) {
	n := len(c.blocks) - 1
	return &headerfs.BlockStamp{Height: int32(n), Hash: c.blocks[n].BlockHash()}, nil
}

func (c fixtureChain) GetBlockHeaderByHeight(h uint32) (*wire.BlockHeader, error) {
	if int(h) >= len(c.blocks) {
		return nil, walletrestore.ErrChain
	}
	return &c.blocks[h].Header, nil
}

func (c fixtureChain) GetBlockHeader(hash *chainhash.Hash) (*wire.BlockHeader, uint32, error) {
	for height, block := range c.blocks {
		if block.BlockHash() == *hash {
			return &block.Header, uint32(height), nil
		}
	}
	return nil, 0, walletrestore.ErrChain
}

func (c fixtureChain) GetBlock(_ context.Context, hash chainhash.Hash) (*btcutil.Block, error) {
	for i, block := range c.blocks {
		if block.BlockHash() == hash {
			result := btcutil.NewBlock(block)
			result.SetHeight(int32(i))
			return result, nil
		}
	}
	return nil, walletrestore.ErrChain
}

func (c fixtureChain) GetCFilter(_ context.Context, hash chainhash.Hash, _ bool) (*gcs.Filter, error) {
	filter := c.filters[hash]
	if filter == nil {
		return nil, walletrestore.ErrChain
	}
	return filter, nil
}

func (fixtureChain) Subscribe(uint32) (*blockntfns.Subscription, error) {
	return &blockntfns.Subscription{Notifications: make(chan blockntfns.BlockNtfn), Cancel: func() {}}, nil
}

func (fixtureChain) IsCurrent() bool                { return true }
func (fixtureChain) MarkAsConfirmed(chainhash.Hash) {}

var params = &chaincfg.RegressionNetParams

func appendBlock(t *testing.T, chain fixtureChain, tag byte, script []byte,
	count int, spend *wire.MsgTx, prevScript []byte) fixtureChain {

	t.Helper()
	previous := chain.blocks[len(chain.blocks)-1]
	block := &wire.MsgBlock{Header: wire.BlockHeader{
		Version: 1, PrevBlock: previous.BlockHash(),
		Timestamp: previous.Header.Timestamp.Add(time.Minute),
	}}
	tx := wire.NewMsgTx(2)
	tx.AddTxIn(wire.NewTxIn(&wire.OutPoint{Index: ^uint32(0)}, []byte{1, tag}, nil))
	for i := range count {
		tx.AddTxOut(wire.NewTxOut(int64(i)+1, script))
	}
	block.Transactions = append(block.Transactions, tx)
	var prevs [][]byte
	if spend != nil {
		block.Transactions = append(block.Transactions, spend)
		prevs = [][]byte{prevScript}
	}
	tree := blockchain.BuildMerkleTreeStore(btcutil.NewBlock(block).Transactions(), false)
	block.Header.MerkleRoot = *tree[len(tree)-1]
	filter, err := builder.BuildBasicFilter(block, prevs)
	if err != nil {
		t.Fatal(err)
	}
	chain.blocks = append(chain.blocks, block)
	chain.filters[block.BlockHash()] = filter
	return chain
}
