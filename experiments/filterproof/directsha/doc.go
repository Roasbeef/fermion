// Package directsha computes Bitcoin's double SHA-256 in a zkVM guest with
// few cycles around the accelerator. Its results are the same as
// crypto/sha256's. It is a measurement artifact.
//
// go-zkvm's SHA-256 package uses the same accelerator. It takes input in
// pieces of any size, so it copies, pads and clears a block for each call,
// and it calls the accelerator once for each block. Here each input is
// loaded once, into aligned words with its padding, and one call hashes
// many blocks. Two neighboring nodes of a Merkle tree are aligned already,
// so they are hashed where they are.
//
// A guest has one thread. The guest's functions share buffers, so they are
// not safe for concurrent use. The native ones are.
package directsha

// Node is a 32-byte hash. Its words hold the bytes in memory order, and
// they give it the alignment that the accelerator needs.
type Node [8]uint32
