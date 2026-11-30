//go:build tinygo.zkvm

// The guest runs one header step and commits its journal. A first step reads
// a starting state. A later step reads the journal of the step before it,
// verifies a receipt for that journal, and continues from the state it ends
// at. Both forms commit the same kind of journal.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"

	"github.com/roasbeef/fermion/chainproof"
	"github.com/roasbeef/go-zkvm/zkvm"
)

const (
	modeFirst = 0
	modeNext  = 1
)

var (
	prior   [chainproof.JournalFixedSize + chainproof.StateFixedSize + 32*32]byte
	headers [chainproof.EpochBlocks * chainproof.HeaderSize]byte
)

func main() {
	// The input is the mode, the size of the starting state or earlier
	// journal, the header count, the image ID, the state or journal, and
	// the headers.
	var fixed [12]byte
	var image [32]byte
	zkvm.Read(fixed[:])
	zkvm.Read(image[:])
	mode := binary.LittleEndian.Uint32(fixed[:4])
	size := binary.LittleEndian.Uint32(fixed[4:8])
	count := binary.LittleEndian.Uint32(fixed[8:])
	if size > uint32(len(prior)) || count > chainproof.EpochBlocks {
		zkvm.Halt(1)
		return
	}
	run := headers[:count*chainproof.HeaderSize]
	zkvm.Read(prior[:size])
	zkvm.Read(run)
	read := zkvm.CycleCount()

	var journal []byte
	var ok bool
	switch mode {
	case modeFirst:
		journal, ok = chainproof.CheckFirst(image, prior[:size], run)
	case modeNext:
		journal, ok = chainproof.CheckNext(image, prior[:size], run)
	}
	if !ok {
		zkvm.Halt(1)
		return
	}
	step := zkvm.CycleCount()
	if mode == modeNext {
		// The proof is incomplete until the host supplies a receipt
		// for exactly this image and journal.
		zkvm.Verify(image, prior[:size])
	}
	done := zkvm.CycleCount()
	zkvm.Print("read=" + strconv.FormatUint(read, 10) +
		" step=" + strconv.FormatUint(step-read, 10) +
		" verify=" + strconv.FormatUint(done-step, 10) +
		" total=" + strconv.FormatUint(done, 10) +
		" journal=" + hex.EncodeToString(journal) + "\n")
	zkvm.Commit(journal)
	zkvm.Halt(0)
}
