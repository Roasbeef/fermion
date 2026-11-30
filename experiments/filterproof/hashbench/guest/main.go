//go:build tinygo.zkvm

// The guest hashes a real block's elements with each method and prints the
// cycles and the sum of the results. With the empty method it also folds
// the block's Merkle tree in two ways, and runs directsha's self test. It
// commits nothing.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"

	"github.com/roasbeef/fermion/filterproof"
	"github.com/roasbeef/fermion/filterproof/directsha"
	"github.com/roasbeef/fermion/filterproof/hashbench"
	"github.com/roasbeef/go-zkvm/zkvm"
)

func main() {
	// The input is the method, the block's size and the block without its
	// witnesses.
	var fixed [8]byte
	zkvm.Read(fixed[:])
	method := hashbench.Method(binary.LittleEndian.Uint32(fixed[:4]))
	size := binary.LittleEndian.Uint32(fixed[4:])
	if method < 0 || method >= hashbench.NumMethods || size > 1_000_000 {
		zkvm.Halt(1)
		return
	}
	raw := make([]byte, size)
	zkvm.Read(raw)
	b, ok := filterproof.ParseBlock(raw)
	if !ok {
		zkvm.Halt(1)
		return
	}
	keys := hashbench.NewKeys(&b.Hash)

	// Hash each list once first, so the counted run does not pay for the
	// first use of the buffers. Each method runs in its own execution.
	out := ""
	for i, elements := range [][][]byte{b.Created, b.Spent} {
		warm := keys.Sum(method, elements[:1])
		start := zkvm.CycleCount()
		sum := keys.Sum(method, elements)
		cycles := zkvm.CycleCount() - start
		out += []string{"scripts=", " outpoints="}[i] +
			strconv.FormatUint(cycles, 10) + "," +
			strconv.FormatUint(sum, 16) + "," + strconv.FormatUint(warm, 16)
	}
	if method == hashbench.Nothing {
		nodes := make([]hashbench.Node, len(b.Txids), len(b.Txids)+1)
		for i, txid := range b.Txids {
			for j := range nodes[i] {
				nodes[i][j] = binary.LittleEndian.Uint32(txid[4*j:])
			}
		}
		start := zkvm.CycleCount()
		root, ok := hashbench.MerklePackage(b.Txids)
		middle := zkvm.CycleCount()
		direct, fine := hashbench.MerkleDirect(nodes)
		end := zkvm.CycleCount()
		if !ok || !fine {
			zkvm.Halt(1)
			return
		}
		var raw [32]byte
		for i, w := range direct {
			binary.LittleEndian.PutUint32(raw[4*i:], w)
		}
		out += " merkle=" + strconv.FormatUint(middle-start, 10) + "," +
			strconv.FormatUint(end-middle, 10) + "," +
			hex.EncodeToString(root[:]) + "," + hex.EncodeToString(raw[:])

		test := []directsha.Node{directsha.SelfTest()}
		out += " selftest=" +
			hex.EncodeToString(directsha.Views(test)[0][:])
	}
	zkvm.Print(out + "\n")
	zkvm.Halt(0)
}
