// Package dpf implements a two-server distributed point function for
// experiments that compress the XOR-selector query of package pir/xor.
//
// A key pair encodes the point function that is one at a secret row index
// and zero elsewhere. Each key expands into a pseudorandom selector with one
// bit per table row. The two selectors differ only at the secret index, so
// they are a drop-in replacement for the full-length masks that xor.NewQueries
// draws. A key grows with the logarithm of the row count. The construction
// follows the tree-based scheme of Boyle, Gilboa and Ishai (CCS 2016), with
// the tree stopped seven levels early and each leaf seed converted into 128
// selector bits.
//
// The length-doubling generator is fixed-key AES in the Matyas-Meyer-Oseas
// mode, G(s) = AES_k0(s) XOR s || AES_k1(s) XOR s. Treating that as a
// pseudorandom generator is the usual heuristic for DPF implementations. It
// is not a standard-model assumption about AES. One key reveals nothing about
// the index under that assumption. Both keys together reveal it, so privacy
// requires the same non-colluding operators as the selector it replaces.
//
// The package is a measurement artifact for the retrieval experiment. It has
// not been reviewed for side channels and offers no protection against a
// replica that answers incorrectly. Callers authenticate reconstructed rows
// against an independently accepted commitment.
package dpf
