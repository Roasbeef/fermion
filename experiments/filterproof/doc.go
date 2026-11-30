// Package filterproof builds block filters in forms that are cheaper to
// prove. It is a measurement artifact, not a wallet library, and no RFC
// adopts any of its filters.
//
// It parses a block without its witnesses, checks it against the header's
// Merkle root and lists the elements of each candidate filter. It then
// builds a BIP158-style Golomb-coded set, either by sorting or by checking
// a hint from the prover. It also checks a binary fuse filter.
//
// The header is trusted here. A proof would take its hash from the header
// chain. The hashes assumed are SHA-256, for txids and the Merkle root, and
// SipHash-2-4, which BIP158 uses. A block's miner and its users choose the
// hashed data, so SipHash collisions have to be handled and not assumed away.
//
// The package has no dependencies, so a zkVM guest can use the same code.
package filterproof
