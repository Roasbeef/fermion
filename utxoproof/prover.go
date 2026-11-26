package utxoproof

import (
	"fmt"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

type node struct {
	child [2]*node
	hash  Hash
	coin  *Coin
}

func (n *node) digest(level int) Hash {
	if n == nil {
		return empty[level]
	}
	return n.hash
}

// Tree is an immutable, in-memory proving reference.
type Tree struct{ root *node }

type Entry struct {
	Outpoint wire.OutPoint
	Coin     Coin
}

// BuildTree builds a caller-supplied projection. Its root requires independent
// authentication before the verifier can use it as a starting checkpoint.
func BuildTree(entries []Entry) (Tree, error) {
	var tree Tree
	for _, entry := range entries {
		if tree.Open(entry.Outpoint).Coin != nil {
			return Tree{}, ErrExists
		}
		var err error
		tree, err = tree.replace(entry.Outpoint, &entry.Coin)
		if err != nil {
			return Tree{}, err
		}
	}
	return tree, nil
}

func (t Tree) Root() Hash { return t.root.digest(0) }

func (t Tree) Open(outpoint wire.OutPoint) Proof {
	var proof Proof
	path := key(outpoint)
	n := t.root
	for level := 0; level < depth && n != nil; level++ {
		direction := bit(path, level)
		if sibling := n.child[direction^1]; sibling != nil {
			proof.Bitmap[level/8] |= 1 << (7 - level%8)
			proof.Siblings = append(proof.Siblings, sibling.hash)
		}
		n = n.child[direction]
	}
	if n != nil {
		proof.Coin = copyCoin(n.coin)
	}
	return proof
}

func (n *node) replace(level int, path Hash, replacement *node) *node {
	if level == depth {
		return replacement
	}
	var children [2]*node
	if n != nil {
		children = n.child
	}
	direction := bit(path, level)
	children[direction] = children[direction].replace(level+1, path, replacement)
	if children[0] == nil && children[1] == nil {
		return nil
	}
	return &node{
		child: children, hash: branch(children[0].digest(level+1), children[1].digest(level+1)),
	}
}

func (t Tree) replace(outpoint wire.OutPoint, coin *Coin) (Tree, error) {
	path := key(outpoint)
	var replacement *node
	if coin != nil {
		hash, err := leaf(path, coin)
		if err != nil {
			return Tree{}, err
		}
		replacement = &node{hash: hash, coin: copyCoin(coin)}
	}
	return Tree{root: t.root.replace(0, path, replacement)}, nil
}

// ProveBlock supplies openings in Connect order. The original tree can
// also be used to prove an alternative child of the same checkpoint.
func (t Tree) ProveBlock(prior Checkpoint, accepted chainhash.Hash,
	block *wire.MsgBlock) (Tree, [][]byte, error) {

	if t.Root() != prior.Root {
		return Tree{}, nil, ErrAnchor
	}
	ops, err := operations(prior, accepted, block)
	if err != nil {
		return Tree{}, nil, err
	}
	openings := make([][]byte, 0, len(ops))
	budget := MaxBlockProofBytes
	for i, op := range ops {
		proof := t.Open(op.key)
		switch {
		case op.created == nil && proof.Coin == nil:
			return Tree{}, nil, fmt.Errorf("operation %d: %w", i, ErrMissing)
		case op.created != nil && proof.Coin != nil:
			return Tree{}, nil, fmt.Errorf("operation %d: %w", i, ErrExists)
		}
		encoded, err := proof.MarshalBinary()
		if err != nil {
			return Tree{}, nil, err
		}
		budget -= len(encoded)
		if budget < 0 {
			return Tree{}, nil, ErrEncoding
		}
		openings = append(openings, encoded)
		t, err = t.replace(op.key, op.created)
		if err != nil {
			return Tree{}, nil, err
		}
	}
	return t, openings, nil
}
