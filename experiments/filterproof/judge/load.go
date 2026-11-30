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
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/filterproof"
)

const (
	// The window is the one the filter floor experiment pins: difficulty
	// epoch 484. Its fetch command downloads the files read here.
	firstHeight  = 975_744
	windowBlocks = 2016
	headersFrom  = 900_000
	filtersEach  = 2000

	// lastHash pins the window. The headers have to link to it.
	lastHash = "000000000000000000014c898e899640328b6cfc5df246cda690e84cedb3ddbf"

	// batchOutputs is how many outputs make a transaction a batch payment.
	batchOutputs = 100
)

var errMismatch = errors.New("the inputs disagree")

// filter names one filter the replay compares.
type filter int

const (
	basic filter = iota
	created
	outpoints
	txids
	outsideTxids
	numFilters
)

var filterNames = [numFilters]string{"basic", "created only", "A", "B", "C"}

var candidates = [numFilters]filterproof.Kind{
	created:      filterproof.CreatedOnly,
	outpoints:    filterproof.Outpoints,
	txids:        filterproof.Txids,
	outsideTxids: filterproof.OutsideTxids,
}

// scriptID stands for a script: the first eight bytes of its SHA-256. A
// collision among the window's scripts is negligible.
type scriptID uint64

func idOf(script []byte) scriptID {
	sum := sha256.Sum256(script)

	return scriptID(binary.BigEndian.Uint64(sum[:]))
}

// record is one output, or one input with the output that it spends. btcd
// parses them, apart from the code that lists the filter elements.
type record struct {
	at     wire.OutPoint
	script scriptID
	spend  bool
	batch  bool
}

// block is one block of the window.
type block struct {
	height int
	hash   chainhash.Hash

	// bytes is the block's full size. stripped leaves out the witnesses.
	bytes, stripped int

	// records holds every output with a script and every input but the
	// coinbase's. A transaction's inputs come before its outputs, and
	// transactions are in block order.
	records []record

	filters  [numFilters][]byte
	elements [numFilters]int
	fuse     [numFilters]fuseSize
}

type fuseSize struct {
	bytes, counter int
}

// spentScripts reads block-dn's list of the outputs a block spends, with
// one list for each transaction.
func spentScripts(raw []byte, msg *wire.MsgBlock) ([][][]byte, error) {
	var lists [][]struct {
		ScriptPubKey struct {
			Hex string `json:"hex"`
		} `json:"scriptPubKey"`
	}
	if err := json.Unmarshal(raw, &lists); err != nil {
		return nil, err
	}
	if len(lists) != len(msg.Transactions) {
		return nil, fmt.Errorf("%w: %d lists for %d transactions",
			errMismatch, len(lists), len(msg.Transactions))
	}
	out := make([][][]byte, len(lists))
	for i, list := range lists {
		want := len(msg.Transactions[i].TxIn)
		if i == 0 {
			want = 0
		}
		if len(list) != want {
			return nil, fmt.Errorf("%w: transaction %d has %d of %d spends",
				errMismatch, i, len(list), want)
		}
		for _, spent := range list {
			script, err := hex.DecodeString(spent.ScriptPubKey.Hex)
			if err != nil {
				return nil, err
			}
			out[i] = append(out[i], script)
		}
	}

	return out, nil
}

// digest parses a block with btcd and with the package under test, builds
// every filter, and checks them. served is block-dn's basic filter.
func digest(height int, rawBlock, rawSpent, served []byte) (*block, error) {
	fail := func(what string) error {
		return fmt.Errorf("%w: %s at height %d", errMismatch, what, height)
	}
	var msg wire.MsgBlock
	if err := msg.Deserialize(bytes.NewReader(rawBlock)); err != nil {
		return nil, err
	}
	spent, err := spentScripts(rawSpent, &msg)
	if err != nil {
		return nil, err
	}
	var stripped bytes.Buffer
	if err := msg.SerializeNoWitness(&stripped); err != nil {
		return nil, err
	}
	parsed, ok := filterproof.ParseBlock(stripped.Bytes())
	if !ok {
		return nil, fail("the parser rejects the block")
	}
	b := &block{
		height: height, hash: msg.BlockHash(), bytes: len(rawBlock),
		stripped: stripped.Len(),
	}
	if !sameParse(parsed, &msg) {
		return nil, fail("the parser and btcd disagree")
	}

	var prev [][]byte
	for i, tx := range msg.Transactions {
		txid := tx.TxHash()
		for j, script := range spent[i] {
			b.records = append(b.records, record{
				at: tx.TxIn[j].PreviousOutPoint, script: idOf(script),
				spend: true,
			})
			if len(script) > 0 {
				prev = append(prev, script)
			}
		}
		for j, out := range tx.TxOut {
			if len(out.PkScript) == 0 ||
				out.PkScript[0] == txscript.OP_RETURN {

				continue
			}
			b.records = append(b.records, record{
				at:     wire.OutPoint{Hash: txid, Index: uint32(j)},
				script: idOf(out.PkScript),
				batch:  len(tx.TxOut) >= batchOutputs,
			})
		}
	}

	hash := parsed.Hash
	for f := range numFilters {
		var elements [][]byte
		if f == basic {
			elements = append(parsed.Elements(filterproof.CreatedOnly), prev...)
		} else {
			elements = parsed.Elements(candidates[f])
		}
		n, positions := filterproof.GCSHint(&hash, elements)
		hinted, ok := filterproof.CheckGCS(&hash, elements, n, positions)
		if !ok {
			return nil, fail("the check rejects an honest hint for " + filterNames[f])
		}
		if !bytes.Equal(hinted, filterproof.BuildGCS(&hash, elements)) {
			return nil, fail("the hint changes the filter for " + filterNames[f])
		}
		// btcd builds every filter over the same elements. block-dn is
		// a second source for the basic one.
		independent := builder.WithKeyHash(&b.hash)
		for _, e := range elements {
			independent.AddEntry(e)
		}
		built, err := independent.Build()
		if err != nil {
			return nil, err
		}
		want, err := built.NBytes()
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(hinted, want) ||
			(f == basic && served != nil && !bytes.Equal(hinted, served)) {

			return nil, fail("another filter for " + filterNames[f])
		}
		b.filters[f], b.elements[f] = hinted, n

		fuse, ok := filterproof.BuildFuse(&hash, elements)
		if !ok || !filterproof.CheckFuse(&hash, elements, fuse) {
			return nil, fail("no valid fuse filter for " + filterNames[f])
		}
		b.fuse[f] = fuseSize{len(fuse.Bytes()), int(fuse.Counter)}
	}

	return b, nil
}

// sameParse reports whether the package under test reads the same block as
// btcd: the hash, every txid, every script that a filter holds and every
// spent outpoint, in order. The filters below are all built from its lists,
// so btcd's filters alone would not notice an element that it dropped.
func sameParse(parsed *filterproof.Block, msg *wire.MsgBlock) bool {
	var ids [][32]byte
	var scripts, spent [][]byte
	for i, tx := range msg.Transactions {
		ids = append(ids, tx.TxHash())
		for _, in := range tx.TxIn {
			if i > 0 {
				at := in.PreviousOutPoint
				spent = append(spent, binary.LittleEndian.AppendUint32(
					at.Hash[:], at.Index,
				))
			}
		}
		for _, out := range tx.TxOut {
			if len(out.PkScript) > 0 && out.PkScript[0] != txscript.OP_RETURN {
				scripts = append(scripts, out.PkScript)
			}
		}
	}

	return parsed.Hash == msg.BlockHash() &&
		slices.Equal(parsed.Txids, ids) &&
		slices.EqualFunc(parsed.Created, scripts, bytes.Equal) &&
		slices.EqualFunc(parsed.Spent, spent, bytes.Equal)
}

// hashes returns the window's block hashes, after checking that the
// headers link to the pinned last one.
func hashes(dir string) ([]chainhash.Hash, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "headers.bin"))
	if err != nil {
		return nil, err
	}
	const size = wire.MaxBlockHeaderPayload
	start := (firstHeight - headersFrom) * size
	if len(raw) < start+windowBlocks*size {
		return nil, fmt.Errorf("%w: the header file is short", errMismatch)
	}
	out := make([]chainhash.Hash, windowBlocks)
	for i := range out {
		var header wire.BlockHeader
		at := start + i*size
		if err := header.Deserialize(
			bytes.NewReader(raw[at : at+size]),
		); err != nil {
			return nil, err
		}
		if i > 0 && header.PrevBlock != out[i-1] {
			return nil, fmt.Errorf("%w: header %d does not link",
				errMismatch, firstHeight+i)
		}
		out[i] = header.BlockHash()
	}
	if out[windowBlocks-1].String() != lastHash {
		return nil, fmt.Errorf("%w: the window ends at %s",
			errMismatch, out[windowBlocks-1])
	}

	return out, nil
}

// servedFilters returns block-dn's basic filter for each block.
func servedFilters(dir string) ([][]byte, error) {
	out := make([][]byte, windowBlocks)
	for start := firstHeight / filtersEach * filtersEach; start < firstHeight+windowBlocks; start += filtersEach {
		raw, err := os.ReadFile(
			filepath.Join(dir, "filters", fmt.Sprintf("basic-%d.bin", start)),
		)
		if err != nil {
			return nil, err
		}
		r := bytes.NewReader(raw)
		for height := start; r.Len() > 0; height++ {
			f, err := wire.ReadVarBytes(r, 0, wire.MaxBlockPayload, "filter")
			if err != nil {
				return nil, err
			}
			if i := height - firstHeight; i >= 0 && i < windowBlocks {
				out[i] = f
			}
		}
	}
	for i, f := range out {
		if f == nil {
			return nil, fmt.Errorf("%w: no filter for height %d",
				errMismatch, firstHeight+i)
		}
	}

	return out, nil
}

func blockFile(dir string, height int) string {
	return filepath.Join(dir, "blocks", fmt.Sprintf("%d.bin", height))
}

// load digests every block of the window.
func load(dir string) ([]*block, error) {
	want, err := hashes(dir)
	if err != nil {
		return nil, err
	}
	served, err := servedFilters(dir)
	if err != nil {
		return nil, err
	}
	out := make([]*block, windowBlocks)
	err = parallel(len(out), func(i int) error {
		height := firstHeight + i
		rawBlock, err := os.ReadFile(blockFile(dir, height))
		if err != nil {
			return err
		}
		rawSpent, err := os.ReadFile(
			filepath.Join(dir, "spent", fmt.Sprintf("%d.json", height)),
		)
		if err != nil {
			return err
		}
		b, err := digest(height, rawBlock, rawSpent, served[i])
		if err != nil {
			return err
		}
		if b.hash != want[i] {
			return fmt.Errorf("%w: block hash at height %d",
				errMismatch, height)
		}
		out[i] = b

		return nil
	})

	return out, err
}

// parallel runs work for each index below n and returns one error. It
// starts no new work after an error.
func parallel(n int, work func(i int) error) error {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		next  int
		first error
	)
	for range min(n, runtime.NumCPU()) {
		wg.Go(func() {
			for {
				mu.Lock()
				i := next
				next++
				stop := first != nil
				mu.Unlock()
				if stop || i >= n {
					return
				}
				if err := work(i); err != nil {
					mu.Lock()
					first = errors.Join(first, err)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()

	return first
}
