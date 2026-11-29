//go:build tinygo.zkvm

// The guest runs one header step. It reads a starting state and a run of
// headers, applies the run under the full header rules and commits the step
// journal. It does not verify a receipt for the starting state yet, so a
// verifier has to trust the digest the journal names.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"

	"github.com/roasbeef/fermion/chainproof"
	"github.com/roasbeef/go-zkvm/zkvm"
)

var (
	start   [chainproof.StateFixedSize + 32*32]byte
	headers [chainproof.EpochBlocks * chainproof.HeaderSize]byte
)

func main() {
	// The input is the state size, the header count, the state and the
	// headers.
	var sizes [8]byte
	zkvm.Read(sizes[:])
	stateSize := binary.LittleEndian.Uint32(sizes[:4])
	count := binary.LittleEndian.Uint32(sizes[4:])
	if stateSize > uint32(len(start)) || count > chainproof.EpochBlocks {
		zkvm.Halt(1)
		return
	}
	run := headers[:count*chainproof.HeaderSize]
	zkvm.Read(start[:stateSize])
	zkvm.Read(run)
	read := zkvm.CycleCount()
	journal, ok := chainproof.CheckStep(start[:stateSize], run)
	if !ok {
		zkvm.Halt(1)
		return
	}
	done := zkvm.CycleCount()
	zkvm.Print("read=" + strconv.FormatUint(read, 10) +
		" step=" + strconv.FormatUint(done-read, 10) +
		" total=" + strconv.FormatUint(done, 10) +
		" journal=" + hex.EncodeToString(journal) + "\n")
	zkvm.Commit(journal)
	zkvm.Halt(0)
}
