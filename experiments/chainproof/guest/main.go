//go:build tinygo.zkvm

// The guest checks one epoch of headers and reports the cycles each phase
// took. Counts are read before the journal is committed.
package main

import (
	"encoding/hex"
	"strconv"

	"github.com/roasbeef/fermion/chainproof"
	"github.com/roasbeef/go-zkvm/zkvm"
)

var (
	headers [chainproof.EpochBlocks * chainproof.HeaderSize]byte
	hashes  [chainproof.EpochBlocks][32]byte
)

func main() {
	zkvm.Read(headers[:])
	read := zkvm.CycleCount()
	bits, ok := chainproof.LinkedHashes(headers[:], hashes[:])
	if !ok {
		zkvm.Halt(1)
		return
	}
	linked := zkvm.CycleCount()
	parent := [32]byte(headers[4:36])
	last := hashes[len(hashes)-1]
	root := chainproof.Root(hashes[:])
	done := zkvm.CycleCount()
	journal := chainproof.Journal(parent, last, root, bits, len(hashes))
	zkvm.Print("read=" + strconv.FormatUint(read, 10) +
		" headers=" + strconv.FormatUint(linked-read, 10) +
		" root=" + strconv.FormatUint(done-linked, 10) +
		" total=" + strconv.FormatUint(done, 10) +
		" journal=" + hex.EncodeToString(journal[:]) + "\n")
	zkvm.Commit(journal[:])
	zkvm.Halt(0)
}
