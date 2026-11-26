// Package pir binds PIR suites to Fermion archive record profiles.
package pir

import (
	"crypto/sha256"

	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/pir/xor"
)

// XORProofRows derives the domain for one fixed archive row followed by
// its Merkle siblings. Callers validate the manifest under their root policy.
func XORProofRows(manifest archive.Manifest) (xor.Domain, error) {
	domain := xor.Domain{
		SnapshotID: manifest.Root(),
		TableID:    sha256.Sum256([]byte("fermion-pir/rows-and-proofs/v1")),
		Shape: xor.Shape{
			RowCount: manifest.RowCount,
			RowSize:  uint32(archive.RowSize + sha256.Size*manifest.ProofDepth()),
		},
	}
	return domain, domain.Validate()
}
