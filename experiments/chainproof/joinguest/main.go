//go:build tinygo.zkvm

// The guest joins two adjacent header proofs. It reads their journals,
// checks that the second starts where the first ends, verifies a receipt
// for each and commits one journal that covers both.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"

	"github.com/roasbeef/fermion/chainproof/join"
	"github.com/roasbeef/go-zkvm/zkvm"
)

var left, right [join.MaxSize]byte

func main() {
	// The input is the two journal sizes, the step and join image IDs and
	// the two journals.
	var sizes [8]byte
	var images join.Images
	zkvm.Read(sizes[:])
	zkvm.Read(images.Step[:])
	zkvm.Read(images.Join[:])
	leftSize := binary.LittleEndian.Uint32(sizes[:4])
	rightSize := binary.LittleEndian.Uint32(sizes[4:])
	if leftSize > uint32(len(left)) || rightSize > uint32(len(right)) {
		zkvm.Halt(1)
		return
	}
	zkvm.Read(left[:leftSize])
	zkvm.Read(right[:rightSize])
	journal, verify, ok := join.Check(images, left[:leftSize], right[:rightSize])
	if !ok {
		zkvm.Halt(1)
		return
	}
	// The proof is incomplete until the host supplies a receipt for each
	// child under exactly these images and journals.
	zkvm.Verify(verify[0], left[:leftSize])
	zkvm.Verify(verify[1], right[:rightSize])
	zkvm.Print("total=" + strconv.FormatUint(zkvm.CycleCount(), 10) +
		" journal=" + hex.EncodeToString(journal) + "\n")
	zkvm.Commit(journal)
	zkvm.Halt(0)
}
