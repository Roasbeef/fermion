# Authenticated predecessor UTXO projection

Research profile v1 for [issue #11](https://github.com/Roasbeef/fermion/issues/11).
The [Go reference](../utxoproof/) proves membership, nonmembership and
updates to a projection of outpoints, values and exact output scripts.

## Root provenance

A checkpoint supplies the network genesis hash, the last applied block hash,
the next block height and the sparse Merkle root. Authenticate the tuple
before using any opening. Before genesis, the checkpoint has the known
network genesis hash, zero tip, next height zero and the canonical empty
root. A verifier can replay from that point using blocks whose chain and
validity it has accepted independently. An interval starting later needs an
independently pinned checkpoint from an explicitly trusted publisher or
a verified proof tracing the state back to an authenticated checkpoint.
A commitment published only by the proof provider leaves the initial
projection unverified. The digest is a Fermion application commitment.
Bitcoin block headers commit to the transaction Merkle root.

## Encoding and bounds

Use SHA-256 with the fixed prefix `fermion/utxo/smt/v1` followed by a zero
byte and the following one-byte tag. Write Bitcoin hashes in wire byte
order. Use unsigned big endian for the fixed-width integers below.

| Tag | Fields following the tag |
| ---: | --- |
| 0 | 32-byte transaction ID and 4-byte output index, giving the path |
| 1 | No fields, giving the empty leaf |
| 2 | 32-byte path, 8-byte value in satoshis, 2-byte script length, exact script bytes |
| 3 | 32-byte left child digest and 32-byte right child digest |
| 4 | 32-byte network genesis, 32-byte last block hash, 8-byte next height, 32-byte state root |

The tree uses the 256 path bits from most to least significant. The empty
subtree at each level recursively hashes two empty children from tag 1. The
coin value must fit Bitcoin's money range, and the script must be at most
10,000 bytes and pass the projection's spendability filter
(`txscript.IsUnspendable` from the pinned btcd). Script bytes are hashed
verbatim. Creation height and coinbase maturity are outside this state
projection.

A single proof encodes version byte 1, then presence byte 0 or 1, a 32-byte
bitmap, the coin fields when present, and 32-byte nonempty sibling hashes in
root-to-leaf order. Bit 0 is the high bit of the first byte and identifies
the root's child level. Unset bits imply the canonical empty sibling for
their respective levels. Explicit empty siblings, a wrong count, trailing
bytes and unsupported version/presence values are rejected. The outpoint
and accepted root are supplied by the caller. An opening has a 34-byte
minimum and an 18,236-byte maximum.

## Updates, rollback and composition

The verifier derives operations from the body of each independently accepted
block. It checks the expected block and predecessor hashes, transaction
Merkle root, uniqueness of transaction IDs within the block, and basic
shape and resource bounds before verifying the update. Treat full consensus
validation, including proof of work, active-chain selection, script
execution and witness commitment validation, as an upstream input. The
reference allows at most 32,768 total inputs and outputs and 64 MiB of
opening bytes per block. For an outpoint already present, an insertion is
rejected. Supporting historical exceptions to the overwrite rule and
arbitrary mainnet-scale blocks requires separate validation.

Process transactions in block order. For each non-coinbase input, verify its
membership against the current root, retain its value and exact script for
the authenticated spend event, and replace the leaf with empty. For each
spendable output, verify nonmembership against the current root and install
its coin. Genesis contributes zero UTXO writes. Each opening is consumed
against the root established by the preceding operation, so a later
transaction can spend an earlier output in the same block. A valid absence
for a spend fails with a missing-prevout error. A proof for the wrong root,
omitted opening or unaccepted body invalidates the whole transition.

A successful transition carries the parent and child checkpoints. Rollback
from the exact child restores the parent, allowing replay on the newly
accepted branch. The in-memory prover keeps the prior tree by structural
sharing. A deployment must durably retain or reverify the parent,
transition and canonical chain state before rollback.

For history extraction, bind the predecessor checkpoint to the manifest's
network, predecessor block and interval start. Check every covered block in
transaction order, and consume each verified spend in its original input
position. Construction evidence still has to bind receives, exact script
events, ordering and every directory and page under the published archive
root. The current extractor's flat predecessor digest uses a different
encoding. A future archive profile must name the sparse scheme explicitly or
prove a binding from the flat projection before substituting its checkpoint
commitment. [Authenticated private history](0001-private-history.md)

For channel spentness, independently authenticate the checkpoint at the
announced stop hash and verify the funding outpoint against its root.
Membership returns the script and amount to bind to the announced channel
funding. Nonmembership establishes absence of that exact key at that height.
Calling the output spent also requires prior evidence that the output
existed on the accepted chain. The announcement corpus and validation policy
are separate inputs to any completeness claim about an open-channel
registry. [Open announced channels](0003-open-channels.md)

## Verification receipt

The reference replays the shared [mainnet fixture](../extract/testdata/) from
genesis through block 169 and proves block 170. An output funded at height 9
opens before the interval, is consumed at transaction position 1 in block
170, and opens as absent afterward. The branch-bound predecessor commitment
is `ba13d87d1722cc2b2bc2ba2f8c788dbebca4d4c206e41f326a83af2471e1d369`.
The block 170 sparse state root is
`dbdb7d93918e580e18079ac864cd67b155ec606876ee530f26aecfb0462eca16`.
A smaller synthetic fork tests a same-block spend, rollback, alternate
branch replay and rejection of a genuine absence for an input. Tests also
reject altered values, noncanonical paths, truncated updates and a mutated
body paired with the accepted header.

```sh
go test -mod=readonly -v ./utxoproof
go test -mod=readonly ./utxoproof -bench BenchmarkHistorical -benchtime=300ms -count=3
```

The table gives medians of three local Go 1.26.10 Linux/amd64 runs on an
Intel Xeon Platinum 8573C. Verifier time includes proof decoding. Block
verification includes transaction hashing and root checks for four ordered
openings. Byte counts cover opening payloads only. The block, checkpoint,
outpoint and transport framing are supplied separately.

| Operation | Opening bytes | Median time |
| --- | ---: | ---: |
| Funding membership | 303 | 39.8 µs |
| Funding nonmembership after spend | 226 | 40.7 µs |
| Verify block 170 update | 1,141 | 330.7 µs |
| Generate block 170 update | 1,141 | 191.5 µs |

The early block and small tree characterize this reference workload. Mobile
verification remains unmeasured because a physical phone was unavailable.
Run the same vectors on a real device and record model, CPU, OS, Go version,
latency distribution and peak memory before closing the mobile performance
gate in #11.
