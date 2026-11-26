// Package body authenticates transaction bodies against accepted Bitcoin
// headers. Callers own header selection, fork handling and retrieval policy.
package body

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

var ErrEvidence = errors.New("invalid transaction body evidence")

const (
	maxBodyBytes = 4_000_000
	maxTxCount   = maxBodyBytes / 60
)

// Locator identifies a transaction on the wallet's accepted branch.
// Count comes from independently trusted block metadata. The header alone
// does not commit unambiguously to tree width. Position is zero-based.
type Locator struct {
	BlockHash chainhash.Hash
	TxID      chainhash.Hash
	Position  uint32
	Count     uint32
}

// StrippedBody contains canonical legacy serialization and one hash per
// Merkle level. An odd final node carries its own hash as the sibling.
type StrippedBody struct {
	Transaction []byte
	Siblings    []chainhash.Hash
}

// VerifyStripped authenticates a stripped transaction at its stated position.
func VerifyStripped(header wire.BlockHeader, locator Locator, body StrippedBody) (*wire.MsgTx, error) {
	if header.BlockHash() != locator.BlockHash || locator.Count == 0 ||
		locator.Count > maxTxCount || locator.Position >= locator.Count ||
		len(body.Transaction) == 0 || len(body.Transaction) > maxBodyBytes ||
		len(body.Siblings) != proofDepth(locator.Count) {
		return nil, ErrEvidence
	}

	var tx wire.MsgTx
	reader := bytes.NewReader(body.Transaction)
	if err := tx.DeserializeNoWitness(reader); err != nil || reader.Len() != 0 ||
		len(tx.TxIn) == 0 || len(tx.TxOut) == 0 {
		return nil, ErrEvidence
	}
	var canonical bytes.Buffer
	if err := tx.SerializeNoWitness(&canonical); err != nil ||
		!bytes.Equal(canonical.Bytes(), body.Transaction) || tx.TxHash() != locator.TxID {
		return nil, ErrEvidence
	}

	node, pos, width := locator.TxID, locator.Position, locator.Count
	for _, sibling := range body.Siblings {
		oddTail := pos%2 == 0 && pos+1 == width
		if (node == sibling) != oddTail {
			return nil, ErrEvidence
		}
		if pos%2 == 0 {
			node = parent(node, sibling)
		} else {
			node = parent(sibling, node)
		}
		pos, width = pos/2, (width+1)/2
	}
	if node != header.MerkleRoot {
		return nil, ErrEvidence
	}

	return &tx, nil
}

// VerifyBlock verifies the block hash, ordered txid root and BIP141 witness
// commitment before returning the transaction.
func VerifyBlock(header wire.BlockHeader, locator Locator, raw []byte) (*wire.MsgTx, error) {
	if header.BlockHash() != locator.BlockHash || len(raw) == 0 || len(raw) > maxBodyBytes {
		return nil, ErrEvidence
	}
	reader := bytes.NewReader(raw)
	var block wire.MsgBlock
	if err := block.Deserialize(reader); err != nil || reader.Len() != 0 ||
		block.BlockHash() != locator.BlockHash || len(block.Transactions) != int(locator.Count) ||
		locator.Count == 0 || locator.Count > maxTxCount || locator.Position >= locator.Count {
		return nil, ErrEvidence
	}

	hashes := make([]chainhash.Hash, len(block.Transactions))
	for i, tx := range block.Transactions {
		if len(tx.TxIn) == 0 || len(tx.TxOut) == 0 {
			return nil, ErrEvidence
		}
		hashes[i] = tx.TxHash()
	}
	root, _, err := reduce(hashes, 0)
	if err != nil || root != header.MerkleRoot ||
		block.Transactions[locator.Position].TxHash() != locator.TxID {
		return nil, ErrEvidence
	}

	wrapped := btcutil.NewBlock(&block)
	if !blockchain.IsCoinBase(wrapped.Transactions()[0]) {
		return nil, ErrEvidence
	}
	if err := blockchain.ValidateWitnessCommitment(wrapped); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEvidence, err)
	}

	return block.Transactions[locator.Position], nil
}

// BuildStripped prepares a proof using a complete block. The wallet must
// independently bind it to its accepted header.
func BuildStripped(block *wire.MsgBlock, position uint32) (Locator, StrippedBody, error) {
	if block == nil || len(block.Transactions) > maxTxCount ||
		position >= uint32(len(block.Transactions)) {
		return Locator{}, StrippedBody{}, ErrEvidence
	}

	hashes := make([]chainhash.Hash, len(block.Transactions))
	for i, tx := range block.Transactions {
		if tx == nil {
			return Locator{}, StrippedBody{}, ErrEvidence
		}
		hashes[i] = tx.TxHash()
	}
	locator := Locator{block.BlockHash(), hashes[position], position, uint32(len(hashes))}
	root, siblings, err := reduce(hashes, int(position))
	if err != nil || root != block.Header.MerkleRoot {
		return Locator{}, StrippedBody{}, ErrEvidence
	}
	var tx bytes.Buffer
	if err := block.Transactions[position].SerializeNoWitness(&tx); err != nil {
		return Locator{}, StrippedBody{}, err
	}

	return locator, StrippedBody{Transaction: tx.Bytes(), Siblings: siblings}, nil
}

func proofDepth(count uint32) int {
	depth := 0
	for count > 1 {
		count = (count + 1) / 2
		depth++
	}

	return depth
}

func parent(left, right chainhash.Hash) chainhash.Hash {
	var data [2 * chainhash.HashSize]byte
	copy(data[:chainhash.HashSize], left[:])
	copy(data[chainhash.HashSize:], right[:])

	return chainhash.DoubleHashH(data[:])
}

// reduce consumes hashes and rejects equal real sibling subtrees. Bitcoin
// duplicates the final node only when the number of nodes at that level is odd.
func reduce(hashes []chainhash.Hash, position int) (chainhash.Hash, []chainhash.Hash, error) {
	var path []chainhash.Hash
	for len(hashes) > 1 {
		sibling := min(position^1, len(hashes)-1)
		path = append(path, hashes[sibling])
		for left := 0; left < len(hashes); left += 2 {
			right := min(left+1, len(hashes)-1)
			if right != left && hashes[left] == hashes[right] {
				return chainhash.Hash{}, nil, ErrEvidence
			}
			hashes[left/2] = parent(hashes[left], hashes[right])
		}
		hashes = hashes[:(len(hashes)+1)/2]
		position /= 2
	}

	return hashes[0], path, nil
}
