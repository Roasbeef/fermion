//go:build tinygo.zkvm

package headerproof

import "github.com/roasbeef/go-zkvm/accel/sha256"

func sumSHA256(data []byte) [32]byte {
	return sha256.Sum256(data)
}
