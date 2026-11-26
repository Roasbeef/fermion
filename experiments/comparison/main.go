// Command comparison exports the common locator and compact-filter fixture.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/archive"
)

type workload struct {
	Name    string
	Scripts []string
	Events  [][]archive.Event
}

type workloads struct {
	PageRounds uint32
	Cases      []workload
}

func script(id uint32) []byte {
	hash := sha256.Sum256(binary.BigEndian.AppendUint32(nil, id))
	return append([]byte{0, 20}, hash[:20]...)
}

const (
	blockCount  = 64
	startHeight = 100
	reusedID    = 1 << 30
	value       = 50 * 100_000_000
)

type blockData struct {
	block       *wire.MsgBlock
	prevScripts [][]byte
	records     []archive.Record
}

func blocks(spendingTransactions int, replacement bool) ([]blockData, error) {
	var result []blockData
	predecessor := chainhash.DoubleHashH([]byte("comparison predecessor"))
	previousHash := predecessor
	fundingOutpoint := wire.OutPoint{
		Hash: chainhash.DoubleHashH([]byte("comparison predecessor outpoint")),
	}
	previousOutpoint := fundingOutpoint
	previousScript := script(0)
	utxos := map[wire.OutPoint][]byte{fundingOutpoint: previousScript}
	var scriptID uint32
	for i := range blockCount {
		height := uint32(startHeight + i)
		block := wire.NewMsgBlock(&wire.BlockHeader{
			Version: 1, PrevBlock: previousHash, Bits: 0x207fffff,
			Nonce: height, Timestamp: time.Unix(1_700_000_000+600*int64(i), 0),
		})
		row := blockData{block: block}
		for position := 0; position <= spendingTransactions; position++ {
			tx := wire.NewMsgTx(2)
			// The coinbase is separate from the one-input spend chain.
			if position == 0 {
				coinbase := wire.OutPoint{Index: ^uint32(0)}
				tx.AddTxIn(wire.NewTxIn(&coinbase, []byte{1, byte(height)}, nil))
			} else {
				tx.AddTxIn(wire.NewTxIn(&previousOutpoint, nil, nil))
			}
			scriptID++
			pkScript := script(scriptID)
			// Every other block leaves one payment to be spent by the
			// next block. This produces both receive-only and spend-only
			// block matches for the old, frequently reused script.
			if position == spendingTransactions && i%2 == 0 {
				pkScript = script(reusedID)
			}
			if replacement && i == 0 && position == 0 {
				pkScript = script(reusedID - 1)
			}
			tx.AddTxOut(wire.NewTxOut(value, pkScript))
			block.Transactions = append(block.Transactions, tx)
			if position > 0 {
				previousOutpoint = wire.OutPoint{Hash: tx.TxHash()}
			}
		}
		if err := row.extract(height, utxos); err != nil {
			return nil, err
		}
		block.Header.MerkleRoot, _ = merkle(block.Transactions, 0)
		previousHash = block.BlockHash()
		result = append(result, row)
	}
	return result, nil
}

// extract joins each serialized input to the resolved output that it spends.
// The ordered prevout scripts are also the input to btcd's BIP158 builder.
func (row *blockData) extract(height uint32, utxos map[wire.OutPoint][]byte) error {
	for position, tx := range row.block.Transactions {
		locator, err := archive.NewLocator(uint64(height), uint64(position))
		if err != nil {
			return err
		}
		hash := tx.TxHash()
		for index, output := range tx.TxOut {
			outpoint := wire.OutPoint{Hash: hash, Index: uint32(index)}
			utxos[outpoint] = output.PkScript
			row.records = append(row.records, archive.Record{
				Script: output.PkScript,
				Event: archive.Event{
					Locator: locator, Kind: archive.Receive,
					Index: uint32(index), Outpoint: archive.Outpoint{
						TxID: archive.Hash(hash), Index: uint32(index),
					},
					Value: uint64(output.Value),
				},
			})
		}
		if position == 0 {
			continue
		}
		for index, input := range tx.TxIn {
			outpoint := input.PreviousOutPoint
			pkScript, ok := utxos[outpoint]
			if !ok {
				return fmt.Errorf("unresolved prevout at %d/%d/%d", height, position, index)
			}
			delete(utxos, outpoint)
			row.prevScripts = append(row.prevScripts, pkScript)
			row.records = append(row.records, archive.Record{
				Script: pkScript,
				Event: archive.Event{
					Locator: locator, Kind: archive.Spend,
					Index: uint32(index), Outpoint: archive.Outpoint{
						TxID: archive.Hash(outpoint.Hash), Index: outpoint.Index,
					},
				},
			})
		}
	}
	return nil
}

func merkle(transactions []*wire.MsgTx, position int) (chainhash.Hash, []chainhash.Hash) {
	level := make([]chainhash.Hash, len(transactions))
	for i, tx := range transactions {
		level[i] = tx.TxHash()
	}
	var branch []chainhash.Hash
	for len(level) > 1 {
		if len(level)%2 != 0 {
			level = append(level, level[len(level)-1])
		}
		branch = append(branch, level[position^1])
		for i := 0; i < len(level); i += 2 {
			level[i/2] = hashPair(level[i], level[i+1])
		}
		level = level[:len(level)/2]
		position /= 2
	}
	return level[0], branch
}

func hashPair(left, right chainhash.Hash) chainhash.Hash {
	var pair [2 * chainhash.HashSize]byte
	copy(pair[:], left[:])
	copy(pair[chainhash.HashSize:], right[:])
	return chainhash.DoubleHashH(pair[:])
}

func writeJSON(out, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, name), append(data, '\n'), 0o600)
}

func writeRows(path string, snapshot *archive.Snapshot) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
	}()
	w := bufio.NewWriter(f)
	for i := range snapshot.Manifest().RowCount {
		row, err := snapshot.Row(i)
		if err != nil {
			return err
		}
		proof, err := snapshot.Proof(i)
		if err != nil {
			return err
		}
		if _, err := w.Write(row); err != nil {
			return err
		}
		for _, sibling := range proof.Siblings {
			if _, err := w.Write(sibling[:]); err != nil {
				return err
			}
		}
	}
	return w.Flush()
}

func run(size int, out string, replacement bool) error {
	var spendingTransactions int
	switch size {
	case 2048:
		spendingTransactions = 14
	case 4096:
		spendingTransactions = 30
	default:
		return fmt.Errorf("unsupported native row target %d", size)
	}
	fixture, err := blocks(spendingTransactions, replacement)
	if err != nil {
		return err
	}
	scope := archive.Scope{
		GenesisHash:    sha256.Sum256([]byte("comparison synthetic network")),
		StartHeight:    startHeight,
		StopHeight:     startHeight + blockCount - 1,
		StopHash:       archive.Hash(fixture[len(fixture)-1].block.BlockHash()),
		PriorStateRoot: sha256.Sum256([]byte("comparison synthetic predecessor commitment")),
	}
	headerCommitment := sha256.New()
	var records []archive.Record
	const absentCount = 5
	empty := workload{
		Name: "empty-discovery", Events: make([][]archive.Event, absentCount),
	}
	for i := range absentCount {
		id := reusedID + 1 + uint32(i)
		empty.Scripts = append(empty.Scripts, hex.EncodeToString(script(id)))
	}
	reused := workload{
		Name:    "old-reused-script",
		Scripts: []string{hex.EncodeToString(script(reusedID))},
		Events:  make([][]archive.Event, 1),
	}
	for _, block := range fixture {
		hash := block.block.BlockHash()
		headerCommitment.Write(hash[:])
		records = append(records, block.records...)
		for _, record := range block.records {
			if hex.EncodeToString(record.Script) == reused.Scripts[0] {
				reused.Events[0] = append(reused.Events[0], record.Event)
			}
		}
	}
	copy(scope.HeadersRoot[:], headerCommitment.Sum(nil))
	snapshot, err := archive.Build(scope, records)
	if err != nil {
		return err
	}
	manifest := snapshot.Manifest()
	if manifest.RowCount <= uint32(size/2) ||
		manifest.RowCount > uint32(size) {

		return fmt.Errorf("row count %d outside target %d", manifest.RowCount, size)
	}
	pages := (len(reused.Events[0]) + archive.EventsPerPage - 1) / archive.EventsPerPage
	samples := workloads{PageRounds: uint32(pages), Cases: []workload{empty, reused}}
	report, err := compare(fixture, samples.Cases)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	if err := writeRows(filepath.Join(out, "rows.bin"), snapshot); err != nil {
		return err
	}
	if err := writeJSON(out, "manifest.json", manifest); err != nil {
		return err
	}
	if err := writeJSON(out, "workloads.json", samples); err != nil {
		return err
	}
	if err := writeJSON(out, "bip157.json", report); err != nil {
		return err
	}
	pin := snapshot.Root()
	return os.WriteFile(filepath.Join(out, "pin.txt"),
		[]byte(hex.EncodeToString(pin[:])+"\n"), 0o600)
}

func main() {
	size := flag.Int("size", 2048, "target row class (2048 or 4096)")
	out := flag.String("out", "", "fixture output directory")
	replacement := flag.Bool("replacement", false, "replace the first coinbase output script")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "comparison: -out is required")
		os.Exit(2)
	}
	if err := run(*size, *out, *replacement); err != nil {
		fmt.Fprintln(os.Stderr, "comparison:", err)
		os.Exit(1)
	}
}
