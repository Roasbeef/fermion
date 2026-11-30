//go:build tinygo.zkvm

// The guest checks one claim about a block's filter and reports the cycles
// that each phase took. The counts are read before it commits its journal.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"unsafe"

	"github.com/roasbeef/fermion/filterproof"
	"github.com/roasbeef/go-zkvm/zkvm"
)

const (
	// Bounds on what the prover can supply. A stripped block has at most
	// a million bytes, and an element takes at least ten of them. The
	// table bound is several times the largest table for that many.
	maxBlock    = 1_000_000
	maxElements = maxBlock / 10
	maxTable    = 10 * maxElements
)

func main() {
	// The fixed part is the kind, the method, the sizes of the block, the
	// hint and the table, N, and the counter, as 32-bit little-endian
	// values. The block, the hint and the table follow.
	var fixed [28]byte
	zkvm.Read(fixed[:])
	var v [7]uint32
	for i := range v {
		v[i] = binary.LittleEndian.Uint32(fixed[4*i:])
	}
	if v[2] > maxBlock || v[3] > maxElements || v[4] > maxTable ||
		v[5] > maxElements || v[6] > filterproof.MaxCounter {

		zkvm.Halt(1)
		return
	}
	// The buffers fit the input. Clearing fixed ones of the largest size
	// took 1.8 million cycles in a session run.
	block := make([]byte, v[2])
	positions := make([]uint32, v[3])
	table := make([]byte, v[4])
	zkvm.Read(block)
	if len(positions) > 0 {
		// The guest is little-endian, as the input is.
		zkvm.Read(unsafe.Slice((*byte)(unsafe.Pointer(&positions[0])), 4*v[3]))
	}
	zkvm.Read(table)

	last := zkvm.CycleCount()
	report := "read=" + strconv.FormatUint(last, 10)
	mark := func(name string) {
		now := zkvm.CycleCount()
		report += " " + name + "=" + strconv.FormatUint(now-last, 10)
		// Building the text takes cycles that belong to no phase.
		last = zkvm.CycleCount()
	}
	filterproof.PhaseEnd = func(p filterproof.Phase) { mark(string(p)) }
	claim := filterproof.Claim{
		Kind: filterproof.Kind(v[0]), Method: filterproof.Method(v[1]),
		Block: block,
		Fuse: filterproof.Fuse{
			N: int(v[5]), Counter: uint8(v[6]),
			Positions: positions, Table: table,
		},
	}
	journal, ok := claim.Check()
	if !ok {
		zkvm.Halt(1)
		return
	}
	mark("hash")
	report += " total=" + strconv.FormatUint(zkvm.CycleCount(), 10)
	zkvm.Print(report + " journal=" + hex.EncodeToString(journal[:]) + "\n")
	zkvm.Commit(journal[:])
	zkvm.Halt(0)
}
