//go:build tinygo.zkvm

package main

import (
	"github.com/roasbeef/fermion/headerproof"
	"github.com/roasbeef/go-zkvm/zkvm"
)

func main() {
	var witness [headerproof.WitnessSize]byte
	zkvm.Read(witness[:])
	journal, ok := headerproof.ProveInterval(witness[:])
	if !ok {
		zkvm.Halt(1)
		return
	}
	zkvm.Commit(journal[:])
	zkvm.Halt(0)
}
