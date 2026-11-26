// Package utxoproof implements an authenticated projection of Bitcoin's
// spendable outpoints for research use.
package utxoproof

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/btcsuite/btcd/btcutil/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

const (
	depth = 256
	// ProofBytes bounds a single canonical opening, including its coin.
	ProofBytes = 1 + 1 + 32 + 10 + txscript.MaxScriptSize + depth*32
)

type Hash [32]byte

type Coin struct {
	Value  uint64
	Script []byte
}

type Proof struct {
	Coin *Coin
	// Bitmap uses most significant bit first; siblings are root to leaf.
	Bitmap   [32]byte
	Siblings []Hash
}

var (
	ErrEncoding = errors.New("invalid UTXO proof encoding")
	ErrProof    = errors.New("invalid UTXO proof")
	ErrMissing  = errors.New("missing prevout")
	ErrExists   = errors.New("outpoint already exists")
	ErrBlock    = errors.New("invalid UTXO transition block")
	ErrAnchor   = errors.New("invalid UTXO anchor")
	empty       = emptyHashes()
)

func sum(tag byte, data ...[]byte) Hash {
	h := sha256.New()
	h.Write([]byte("fermion/utxo/smt/v1\x00"))
	h.Write([]byte{tag})
	for _, value := range data {
		h.Write(value)
	}
	var result Hash
	h.Sum(result[:0])
	return result
}

func key(outpoint wire.OutPoint) Hash {
	var index [4]byte
	binary.BigEndian.PutUint32(index[:], outpoint.Index)
	return sum(0, outpoint.Hash[:], index[:])
}

func branch(left, right Hash) Hash { return sum(3, left[:], right[:]) }

func emptyHashes() [depth + 1]Hash {
	var hashes [depth + 1]Hash
	hashes[depth] = sum(1)
	for level := depth - 1; level >= 0; level-- {
		hashes[level] = branch(hashes[level+1], hashes[level+1])
	}
	return hashes
}

func coinEncoding(coin *Coin) ([10]byte, error) {
	var buf [10]byte
	if coin.Value > btcutil.MaxSatoshi || txscript.IsUnspendable(coin.Script) {
		return buf, ErrEncoding
	}
	binary.BigEndian.PutUint64(buf[:8], coin.Value)
	binary.BigEndian.PutUint16(buf[8:], uint16(len(coin.Script)))
	return buf, nil
}

func leaf(path Hash, coin *Coin) (Hash, error) {
	if coin == nil {
		return empty[depth], nil
	}
	header, err := coinEncoding(coin)
	if err != nil {
		return Hash{}, err
	}
	return sum(2, path[:], header[:], coin.Script), nil
}

func bit(value Hash, level int) int {
	return int((value[level/8] >> (7 - level%8)) & 1)
}

func siblingCount(bitmap [32]byte) int {
	count := 0
	for _, value := range bitmap {
		count += bits.OnesCount8(value)
	}
	return count
}

func (p Proof) validate() error {
	if len(p.Siblings) != siblingCount(p.Bitmap) {
		return ErrEncoding
	}
	index := 0
	for level := range depth {
		if bit(p.Bitmap, level) == 0 {
			continue
		}
		if p.Siblings[index] == empty[level+1] {
			return ErrEncoding
		}
		index++
	}
	if p.Coin != nil {
		_, err := coinEncoding(p.Coin)
		return err
	}
	return nil
}

// MarshalBinary encodes version, presence, bitmap, optional coin and path.
func (p Proof) MarshalBinary() ([]byte, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	data := append([]byte{1, 0}, p.Bitmap[:]...)
	if p.Coin != nil {
		data[1] = 1
		header, err := coinEncoding(p.Coin)
		if err != nil {
			return nil, err
		}
		data = append(data, header[:]...)
		data = append(data, p.Coin.Script...)
	}
	for _, sibling := range p.Siblings {
		data = append(data, sibling[:]...)
	}
	return data, nil
}

// ParseProof validates the canonical representation and owns its buffers.
func ParseProof(data []byte) (Proof, error) {
	var proof Proof
	if len(data) < 34 || len(data) > ProofBytes || data[0] != 1 || data[1] > 1 {
		return proof, ErrEncoding
	}
	present := data[1] == 1
	copy(proof.Bitmap[:], data[2:34])
	data = data[34:]
	if present {
		if len(data) < 10 {
			return Proof{}, ErrEncoding
		}
		length := int(binary.BigEndian.Uint16(data[8:10]))
		if length > txscript.MaxScriptSize || length > len(data)-10 {
			return Proof{}, ErrEncoding
		}
		proof.Coin = &Coin{
			Value:  binary.BigEndian.Uint64(data[:8]),
			Script: bytes.Clone(data[10 : 10+length]),
		}
		data = data[10+length:]
	}
	if len(data) != 32*siblingCount(proof.Bitmap) {
		return Proof{}, ErrEncoding
	}
	proof.Siblings = make([]Hash, len(data)/32)
	for i := range proof.Siblings {
		copy(proof.Siblings[i][:], data[i*32:(i+1)*32])
	}
	if err := proof.validate(); err != nil {
		return Proof{}, err
	}
	return proof, nil
}

func open(path Hash, value Hash, proof Proof) Hash {
	index := len(proof.Siblings)
	for level := depth - 1; level >= 0; level-- {
		sibling := empty[level+1]
		if bit(proof.Bitmap, level) == 1 {
			index--
			sibling = proof.Siblings[index]
		}
		if bit(path, level) == 0 {
			value = branch(value, sibling)
		} else {
			value = branch(sibling, value)
		}
	}
	return value
}

func verifiedPath(root Hash, outpoint wire.OutPoint, proof Proof) (Hash, error) {
	if err := proof.validate(); err != nil {
		return Hash{}, err
	}
	path := key(outpoint)
	hash, err := leaf(path, proof.Coin)
	if err != nil {
		return Hash{}, err
	}
	if open(path, hash, proof) != root {
		return Hash{}, ErrProof
	}
	return path, nil
}

// Verify authenticates either a present coin or an empty slot for outpoint.
func Verify(root Hash, outpoint wire.OutPoint, proof Proof) (*Coin, error) {
	if _, err := verifiedPath(root, outpoint, proof); err != nil {
		return nil, err
	}
	return copyCoin(proof.Coin), nil
}

func copyCoin(coin *Coin) *Coin {
	if coin == nil {
		return nil
	}
	return &Coin{Value: coin.Value, Script: bytes.Clone(coin.Script)}
}
