//go:build tinygo.zkvm

package headerproof

import "github.com/roasbeef/go-zkvm/zkvm"

func sumSHA256(data []byte) [32]byte {
	return zkvm.SumSHA256(data)
}
