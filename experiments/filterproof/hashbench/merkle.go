package hashbench

import "github.com/roasbeef/fermion/filterproof/directsha"

// Node is a hash that the accelerator can read where it is.
type Node = directsha.Node

// MerklePackage folds txids to a root with the SHA-256 package, as
// filterproof did before it used directsha. It fails if a pair is equal.
func MerklePackage(txids [][32]byte) ([32]byte, bool) {
	level := make([][32]byte, len(txids))
	copy(level, txids)
	var pair [64]byte
	for len(level) > 1 {
		n := 0
		for i := 0; i < len(level); i += 2 {
			right := i
			if i+1 < len(level) {
				right = i + 1
				if level[i] == level[right] {
					return [32]byte{}, false
				}
			}
			copy(pair[:32], level[i][:])
			copy(pair[32:], level[right][:])
			first := sumSHA256(pair[:])
			level[n] = sumSHA256(first[:])
			n++
		}
		level = level[:n]
	}

	return level[0], true
}

// MerkleDirect folds txids to the same root with the accelerator alone.
// It works in place and needs room for one more node, to repeat the last
// one of an odd level. It fails if a pair is equal.
func MerkleDirect(level []Node) (Node, bool) {
	for len(level) > 1 {
		if len(level)%2 == 1 {
			level = append(level, level[len(level)-1])
		} else if level[len(level)-2] == level[len(level)-1] {
			return Node{}, false
		}
		n := 0
		for i := 0; i < len(level); i += 2 {
			// The last pair was checked above. It is equal if it
			// repeats the last node.
			if i+2 < len(level) && level[i] == level[i+1] {
				return Node{}, false
			}
			directsha.Pair(&level[n], (*[2]Node)(level[i:i+2]))
			n++
		}
		level = level[:n]
	}

	return level[0], true
}
