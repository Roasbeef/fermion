// Package pathoram implements an instrumented Path ORAM so the retrieval
// experiment can report what an ORAM costs wherever it might sit: in a wallet
// that is its own ORAM client, on the wire once the tree exists, and inside an
// enclave where only the server-side bytes touched per access matter.
//
// # What is implemented
//
// The construction is Path ORAM (Stefanov, van Dijk, Shi, Fletcher, Ren, Yu
// and Devadas, CCS 2013) with a non-recursive position map. N logical blocks
// of BlockSize bytes live in a complete binary tree with L = ceil(log2(N))
// levels below the root, so the tree has 2^L >= N leaves and 2^(L+1) - 1
// buckets. A bucket holds Z slots, each a real block or a dummy. The client
// encrypts every bucket as a whole with AES-256-GCM under a fresh random
// nonce on every write, so the server stores fixed-size ciphertexts that are
// re-randomized each time they are written.
//
// One access looks up the leaf assigned to the block, assigns the block a
// fresh uniformly random leaf, downloads the L + 1 buckets on the old path
// into the stash, serves the request from the stash and writes the same path
// back, filling buckets greedily from the leaf to the root and padding with
// dummies. Reads and writes are indistinguishable to the server. Each access
// moves exactly (L + 1) * BucketBytes bytes in each direction.
//
// The position map is a plain []uint32 held by the client, 4 * N bytes. It
// is not stored recursively in smaller ORAMs, so client state is linear in N.
//
// # Threat model
//
// There is a single trusted client. It holds the AES key, the position map
// and the stash. The server is honest but curious. It stores the bucket
// ciphertexts and sees which buckets every access reads and writes, in
// order, and therefore the leaf of every path. It learns the number of
// accesses and their timing. It does not learn which logical block an access
// touched, whether the access was a read or a write, or whether two accesses
// touched the same block.
//
// Each bucket ciphertext is authenticated and bound to its bucket index, so
// a modified or relocated bucket is rejected. Freshness is not protected.
// A server that replays an older ciphertext for the same bucket is detected
// only when the replay breaks a client invariant. A deployment that needs
// integrity against rollback would add a Merkle tree over the buckets.
//
// # Consequences for a public archive
//
// Every read is also a write. An access rewrites L + 1 buckets under fresh
// nonces and moves blocks between them, so the server-side tree is mutable
// state that belongs to one client. Two clients cannot share a tree without
// sharing the key, the position map and the stash, and a client that loses
// its state loses access to the tree. A public archive cannot publish one
// tree for all wallets.
//
// Setup requires the client, or someone the client trusts with the key and
// the position map, to encrypt and upload the entire database. Stats reports
// that cost as SetupUploadBytes, which equals TreeBytes. With the default
// bucket size the tree is a little over eight times the plaintext database
// when N is a power of two, because 2N - 1 buckets of four slots store N
// blocks and every slot carries an 8-byte identifier.
//
// # Scope
//
// This package is a measurement artifact, not production cryptography. It
// has not been reviewed for side channels. The client's memory access
// pattern, its running time and the stash scan all depend on secret state,
// which matters most when the client runs inside an enclave on a machine the
// adversary operates. Random GCM nonces limit one key to roughly 2^32 bucket
// writes, and the stash bound is checked rather than proven for the chosen
// parameters. The byte counters cover bucket ciphertexts only. They omit
// request framing, which for a remote server is one leaf label per access.
package pathoram
