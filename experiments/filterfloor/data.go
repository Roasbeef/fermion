package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

// kind is the script class a filter flavor can be restricted to.
type kind uint8

const (
	kindP2PKH kind = iota
	kindP2SH
	kindP2WPKH
	kindP2WSH
	kindP2TR
	kindOther
	numKinds
)

var kindNames = [numKinds]string{
	"p2pkh", "p2sh", "p2wpkh", "p2wsh", "p2tr", "other",
}

// errMismatch indicates raw inputs that disagree with each other or with
// the source's own filters.
var errMismatch = errors.New("raw inputs disagree")

// classify returns the script class.
func classify(script []byte) kind {
	switch {
	case txscript.IsPayToPubKeyHash(script):
		return kindP2PKH
	case txscript.IsPayToScriptHash(script):
		return kindP2SH
	case txscript.IsPayToWitnessPubKeyHash(script):
		return kindP2WPKH
	case txscript.IsPayToWitnessScriptHash(script):
		return kindP2WSH
	case txscript.IsPayToTaproot(script):
		return kindP2TR
	default:
		return kindOther
	}
}

// inFlavor reports whether a script class belongs to one of the source's
// type-restricted filter sets.
func inFlavor(flavor string, k kind) bool {
	switch flavor {
	case "segwit":
		return k == kindP2WPKH || k == kindP2WSH || k == kindP2TR
	case "p2wpkh":
		return k == kindP2WPKH
	case "p2wsh":
		return k == kindP2WSH
	case "p2tr":
		return k == kindP2TR
	default:
		return false
	}
}

// scriptID identifies a script by the first eight bytes of its SHA-256
// hash. Collisions among the tens of millions of scripts in a window are
// negligible.
func scriptID(script []byte) uint64 {
	sum := sha256.Sum256(script)

	return binary.BigEndian.Uint64(sum[:])
}

// element is one distinct basic-filter element of a block.
type element struct {
	id      uint64
	kind    kind
	created bool
	spent   bool
}

// block is what the analysis keeps of one mainnet block.
type block struct {
	height  int
	hash    chainhash.Hash
	bytes   int
	txs     int
	outputs int
	inputs  int

	// elements are the distinct scripts of the BIP158 basic filter:
	// created output scripts other than OP_RETURN, and spent previous
	// output scripts.
	elements []element

	// basicBytes and flavorBytes are the sizes of the source's own
	// filters, each verified equal to a filter rebuilt here.
	basicBytes  int
	flavorBytes [4]int
}

// spentOutput is the part of a spent-output record the analysis reads.
type spentOutput struct {
	ScriptPubKey struct {
		Hex string `json:"hex"`
	} `json:"scriptPubKey"`
}

// parseSpent decodes the source's spent-output list: one list per
// transaction, in block order, with an empty list for the coinbase.
func parseSpent(raw []byte, msg *wire.MsgBlock) ([][]byte, error) {
	var perTx [][]spentOutput
	if err := json.Unmarshal(raw, &perTx); err != nil {
		return nil, err
	}
	if len(perTx) != len(msg.Transactions) {
		return nil, fmt.Errorf("%w: %d spent lists for %d transactions",
			errMismatch, len(perTx), len(msg.Transactions))
	}

	var scripts [][]byte
	for i, tx := range msg.Transactions {
		want := len(tx.TxIn)
		if i == 0 {
			want = 0
		}
		if len(perTx[i]) != want {
			return nil, fmt.Errorf("%w: transaction %d spends %d of %d",
				errMismatch, i, len(perTx[i]), want)
		}
		for _, out := range perTx[i] {
			script, err := hex.DecodeString(out.ScriptPubKey.Hex)
			if err != nil {
				return nil, err
			}
			scripts = append(scripts, script)
		}
	}

	return scripts, nil
}

// digest reduces a block and its spent outputs to distinct elements. It
// rebuilds the basic filter and each flavor with btcd's builder and
// requires them to equal the source's bytes. A nil served filter skips
// that comparison.
func digest(height int, rawBlock, rawSpent, basic []byte,
	served [4][]byte) (*block, error) {

	var msg wire.MsgBlock
	if err := msg.Deserialize(bytes.NewReader(rawBlock)); err != nil {
		return nil, err
	}
	prevScripts, err := parseSpent(rawSpent, &msg)
	if err != nil {
		return nil, err
	}

	out := &block{
		height: height, hash: msg.BlockHash(), bytes: len(rawBlock),
		txs: len(msg.Transactions), inputs: len(prevScripts),
		basicBytes: len(basic),
	}

	if basic != nil {
		filter, err := builder.BuildBasicFilter(&msg, prevScripts)
		if err != nil {
			return nil, err
		}
		rebuilt, err := filter.NBytes()
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(rebuilt, basic) {
			return nil, fmt.Errorf("%w: basic filter at height %d",
				errMismatch, height)
		}
	}

	index := make(map[uint64]int)
	add := func(script []byte, created bool) kind {
		k := classify(script)
		id := scriptID(script)
		at, seen := index[id]
		if !seen {
			at = len(out.elements)
			index[id] = at
			out.elements = append(out.elements, element{id: id, kind: k})
		}
		if created {
			out.elements[at].created = true
		} else {
			out.elements[at].spent = true
		}

		return k
	}

	builders := [4]*builder.GCSBuilder{}
	for i := range builders {
		builders[i] = builder.WithKeyHash(&out.hash)
	}
	flavor := func(script []byte, k kind) {
		for i, name := range flavors {
			if inFlavor(name, k) {
				builders[i].AddEntry(script)
			}
		}
	}

	for _, tx := range msg.Transactions {
		for _, txOut := range tx.TxOut {
			script := txOut.PkScript
			if len(script) == 0 || script[0] == txscript.OP_RETURN {
				continue
			}
			out.outputs++
			flavor(script, add(script, true))
		}
	}
	for _, script := range prevScripts {
		if len(script) == 0 {
			continue
		}
		flavor(script, add(script, false))
	}

	for i := range builders {
		if served[i] == nil {
			continue
		}
		filter, err := builders[i].Build()
		if err != nil {
			return nil, err
		}
		rebuilt, err := filter.NBytes()
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(rebuilt, served[i]) {
			return nil, fmt.Errorf("%w: %s filter at height %d",
				errMismatch, flavors[i], height)
		}
		out.flavorBytes[i] = len(served[i])
	}

	return out, nil
}

// servedFilters reads the bulk filter files of one flavor and returns one
// filter per window height.
func servedFilters(dir, flavor string) ([][]byte, error) {
	out := make([][]byte, windowBlocks)
	first := firstHeight / filterFileBlocks * filterFileBlocks
	for start := first; start <= lastHeight; start += filterFileBlocks {
		raw, err := os.ReadFile(filterPath(dir, flavor, start))
		if err != nil {
			return nil, err
		}
		reader := bytes.NewReader(raw)
		for height := start; reader.Len() > 0; height++ {
			filter, err := wire.ReadVarBytes(
				reader, 0, wire.MaxBlockPayload, "filter",
			)
			if err != nil {
				return nil, err
			}
			if height >= firstHeight && height <= lastHeight {
				out[height-firstHeight] = filter
			}
		}
	}
	for i, filter := range out {
		if filter == nil {
			return nil, fmt.Errorf("%w: no %s filter for height %d",
				errMismatch, flavor, firstHeight+i)
		}
	}

	return out, nil
}

// loadWindow digests every block of the pinned window from the raw
// inputs and checks each against the pinned header chain.
func loadWindow(dir string, workers int) ([]*block, error) {
	hashes, err := windowHashes("", dir)
	if err != nil {
		return nil, err
	}
	basic, err := servedFilters(dir, "basic")
	if err != nil {
		return nil, err
	}
	var served [4][][]byte
	for i, flavor := range flavors {
		if served[i], err = servedFilters(dir, flavor); err != nil {
			return nil, err
		}
	}

	blocks := make([]*block, windowBlocks)
	failures := make(chan error, windowBlocks)
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range next {
				height := firstHeight + i
				rawBlock, err := os.ReadFile(blockPath(dir, height))
				if err != nil {
					failures <- err
					continue
				}
				rawSpent, err := os.ReadFile(spentPath(dir, height))
				if err != nil {
					failures <- err
					continue
				}
				b, err := digest(
					height, rawBlock, rawSpent, basic[i],
					[4][]byte{
						served[0][i], served[1][i],
						served[2][i], served[3][i],
					},
				)
				if err == nil && b.hash != hashes[i] {
					err = fmt.Errorf("%w: block hash at height %d",
						errMismatch, height)
				}
				if err != nil {
					failures <- err
					continue
				}
				blocks[i] = b
			}
		})
	}
	for i := range blocks {
		next <- i
	}
	close(next)
	wg.Wait()
	close(failures)
	if err := <-failures; err != nil {
		return nil, err
	}

	return blocks, nil
}
