# Transaction body retrieval profiles

This prototype accompanies [Fermion #8](https://github.com/Roasbeef/fermion/issues/8)
and the [private history draft](0001-private-history.md). The same
transaction evidence is used for a direct locator fetch, a private script
extent and a second private table lookup. The current comparison starts
after an authenticated history lookup and measures one unique body.

## Acceptance and witness policy

The wallet supplies the accepted block header and a locator with the block
hash, zero-based block transaction position, txid and exact transaction
count. Until a chain-verified count is available, a compact-path deployment
needs an independently trusted count from the archive metadata. A response
cannot choose its own count. Bitcoin's duplicate-last tree makes the
header Merkle root ambiguous about tree width. A wallet refreshes its
accepted branch before use, and discards an old locator when its block
leaves that branch.

The compact payload starts with a four-byte big-endian stripped transaction
length, followed by the canonical transaction bytes and exactly one 32-byte
sibling per tree level in leaf-to-root order. Hashes use Bitcoin's internal
byte order. The verifier uses the position and exact level width to choose
which side the sibling occupies. A rightmost unpaired node must carry its
own hash as the sibling. Equal real siblings, malformed serialization,
trailing bytes, incorrect txid and an incorrect root fail verification.
The original locator event position within the transaction remains separate.
Fetch the same block transaction once and retain every matching event.

The compact payload proves stripped bytes. For operations that need
witness, the implemented second verifier consumes a full witness-serialized
block. It checks the accepted block hash, ordered txid Merkle root, coinbase
placement and the BIP141 commitment through btcd before returning the
transaction at the requested position. An otherwise valid stripped txid
supplies no witness assurance. Block inclusion verification presumes the
wallet's header selection and supplies neither script execution nor chain
validation. A private compact witness profile would need a position-bound
wtxid path and coinbase transaction, its txid inclusion path and witness
reserved value. In the witness tree the coinbase leaf is zero. [BIP141](https://github.com/bitcoin/bips/blob/master/bip-0141.mediawiki)

## Layout and disclosure

| Profile | Selection and evidence | Disclosure |
| --- | --- | --- |
| Private script pages | Read fixed body pages from the script's extent using two-replica XOR PIR. The proof travels in the same private extent. | Each noncolluding replica sees the snapshot, table, shape and fixed read budget. Duplicating large bodies across script extents can increase storage. |
| Second private lookup | Keep the locator history separate. Use its authenticated transaction slot to read a fixed body extent from a second XOR table. Multiple scripts can reference a shared body. | Each noncolluding replica sees the selected table or shard, read budget, request timing and client connection. A variable number of requested transaction slots leaks a bound or count unless padded across a whole restore. |
| Direct locator fetch | Send the 32-byte block hash and big-endian uint32 position. Verify the returned compact payload locally. | The peer sees the exact selected transaction and can correlate repeated requests. |
| Direct full-block fetch | Obtain the full serialized block and verify the selected body locally. | The peer learns the selected block. Tx position stays local. |

Each private page has a big-endian uint32 ordinal and payload length, a
chunk, then zero padding. The configured rounds and row width are public.
The same reader supports both layouts from a caller-supplied authenticated
start row. It attempts the full read budget after a replica error, rejects
missing, swapped, misframed or corrupt pages, and releases a body only after
complete reassembly and Bitcoin inclusion verification. Replica timeouts
belong to the transport. Returning no body does not certify absence, and
the client does not initiate a clear lookup automatically.

One replica's fresh selector share is independent of the chosen row.
Colluding replicas recover it. Either replica may withhold service. This
table fixture does not hide connection metadata, timing correlations or
cross-query overlap. Allocation and authenticated distribution of the
script and transaction table layouts are outside this package. In
particular, the tested script extent carries one body, with wallet-wide
round padding, shard choice, shared-body caching and private witness
retrieval left for end-to-end integration.

## Reproduce the measured payloads

Run `go test -mod=readonly -v ./body` with Go 1.26.10. The test builds a
three-transaction synthetic block with a witness commitment and compares
Merkle verification against btcd. It retrieves the same 210-byte stripped
transaction and 64-byte Merkle path in every compact profile. The
serialized block for the witness test is 657 bytes. The XOR fixture uses
128-byte rows with 120-byte chunk capacity and the locator demo's
89-byte application frame overhead per message. These byte counts come
from in-process query and answer payloads with the specified framing
overhead. Transport headers, locator discovery and setup are excluded.

| Fixture profile | Table | Logical reads | Upload bytes | Download bytes |
| --- | ---: | ---: | ---: | ---: |
| Private script pages | 16 × 128 bytes per replica | 4 | 728 | 1,736 |
| Second private lookup | 32 × 128 bytes per replica | 3 | 558 | 1,302 |
| Direct locator fetch | One locator | 1 | 36 | 278 |
| Full block evidence | One block | 1 | Depends on transport | 657 block bytes |

The private costs reflect different fixture table shapes and budgets.
They do not rank the layouts on a production history corpus. Each
logical private read sends one request to each replica. A single
withheld reply removes 217 bytes from the received total and the test
still attempts all scheduled reads. The fixtures also reject conflicting
duplicate locators, an altered accepted header, a wrong position,
swapped pages, a corrupted body and altered or removed witness bytes.
The slice demonstrates the evidence and retrieval mechanics. Issue #8
remains open for real-history page layout and transport measurements.
