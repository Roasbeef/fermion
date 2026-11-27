// Command retrieval runs one wallet lookup workload through several
// private-retrieval families on the same keyword index and prices the
// result at archive scale.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/roasbeef/fermion/experiments/retrieval/cuckoo"
	"github.com/roasbeef/fermion/experiments/retrieval/twoserver"
)

const (
	// keyBytes is the script key stored at the start of each slot.
	keyBytes = sha256.Size

	// loadFactor is the fraction of slots a script occupies.
	loadFactor = 0.8
)

var errIncomplete = errors.New("lookup did not authenticate every slot")

// index is the synthetic keyword table every backend serves. A slot holds
// a script key followed by a deterministic payload, or zeros when empty.
type index struct {
	seed      cuckoo.Seed
	slots     uint32
	slotBytes int
	present   uint64
	image     []byte
	table     *twoserver.Table
}

// store is a committed table of fixed-size rows that a reader serves.
type store struct {
	rows     uint32
	rowBytes int
	image    []byte
	table    *twoserver.Table
}

// store returns the keyword table as a readable store.
func (idx *index) store() *store {
	return &store{
		rows: idx.slots, rowBytes: idx.slotBytes,
		image: idx.image, table: idx.table,
	}
}

// scriptKey derives the lookup key for a synthetic script. Identifiers
// below the present count have history. All others are absent.
func scriptKey(id uint64) []byte {
	sum := sha256.Sum256(binary.BigEndian.AppendUint64(
		[]byte("fermion/retrieval/script\x00"), id,
	))

	return sum[:]
}

// slotRecord fills a slot for a script: its key and a payload derived
// from the key, standing in for inline events and an overflow pointer.
func slotRecord(key []byte, slotBytes int) []byte {
	out := make([]byte, 0, slotBytes+sha256.Size)
	out = append(out, key...)
	for counter := uint32(0); len(out) < slotBytes; counter++ {
		block := sha256.Sum256(binary.BigEndian.AppendUint32(
			append([]byte("payload\x00"), key...), counter,
		))
		out = append(out, block[:]...)
	}

	return out[:slotBytes]
}

// buildIndex places present scripts at the configured load and commits
// the slots.
func buildIndex(logSlots, slotBytes int) (*index, error) {
	if logSlots < 4 || logSlots > 26 || slotBytes < keyBytes+8 {
		return nil, fmt.Errorf("unsupported index shape")
	}

	slots := uint32(1) << logSlots
	present := uint64(float64(slots) * loadFactor)
	keys := make([][]byte, present)
	for id := range keys {
		keys[id] = scriptKey(uint64(id))
	}

	idx := &index{slots: slots, slotBytes: slotBytes, present: present}
	var owner []int32
	for attempt := byte(0); ; attempt++ {
		idx.seed = cuckoo.Seed{'i', 'd', 'x', attempt}
		var err error
		owner, err = cuckoo.BuildTable(idx.seed, slots, keys)
		if err == nil {
			break
		}
		if attempt == 8 {
			return nil, err
		}
	}

	idx.image = make([]byte, int(slots)*slotBytes)
	for slot, id := range owner {
		if id >= 0 {
			copy(idx.image[slot*slotBytes:],
				slotRecord(keys[id], slotBytes))
		}
	}

	var err error
	idx.table, err = twoserver.NewTable(slotBytes, idx.image)

	return idx, err
}

// reader privately returns authenticated slots. A call covers one wallet
// restore, so a batching backend sees every wanted slot at once.
type reader interface {
	read(slots []uint32) ([][]byte, error)
}

// lookup is the result for one script.
type lookup struct {
	Found  bool
	Record []byte
}

// restore looks up every script through the reader. Each script reads its
// three candidate slots whether or not an earlier one matched, so the
// schedule depends only on the number of scripts.
func restore(idx *index, r reader, scripts [][]byte) ([]lookup, error) {
	wanted := make([]uint32, 0, cuckoo.Choices*len(scripts))
	for _, script := range scripts {
		candidates := cuckoo.Slots(idx.seed, idx.slots, script)
		wanted = append(wanted, candidates[:]...)
	}

	rows, err := r.read(wanted)
	if err != nil {
		return nil, err
	}
	if len(rows) != len(wanted) {
		return nil, errIncomplete
	}

	out := make([]lookup, len(scripts))
	for i, script := range scripts {
		for _, row := range rows[cuckoo.Choices*i:][:cuckoo.Choices] {
			if len(row) != idx.slotBytes {
				return nil, errIncomplete
			}
			if bytes.Equal(row[:keyBytes], script) {
				out[i] = lookup{Found: true, Record: row}
			}
		}
	}

	return out, nil
}

// oracle answers the same lookups from the clear image.
func oracle(idx *index, scripts [][]byte) []lookup {
	out := make([]lookup, len(scripts))
	for i, script := range scripts {
		for _, slot := range cuckoo.Slots(idx.seed, idx.slots, script) {
			row := idx.image[int(slot)*idx.slotBytes:][:idx.slotBytes]
			if bytes.Equal(row[:keyBytes], script) {
				out[i] = lookup{Found: true, Record: row}
			}
		}
	}

	return out
}

// wallet returns a watch set with the given number of scripts that have
// history, followed by unused lookahead scripts.
func wallet(idx *index, scripts, active int) [][]byte {
	out := make([][]byte, 0, scripts)
	for i := range scripts {
		id := uint64(1)<<40 + uint64(i)
		if i < active {
			// Spread the active scripts across the table.
			id = uint64(i) * (idx.present / uint64(active+1))
		}
		out = append(out, scriptKey(id))
	}

	return out
}
