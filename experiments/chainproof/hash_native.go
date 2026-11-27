//go:build !tinygo.zkvm

package chainproof

import "crypto/sha256"

func sumSHA256(data []byte) [32]byte {
	return sha256.Sum256(data)
}
