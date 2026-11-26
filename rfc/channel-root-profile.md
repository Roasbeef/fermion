# Open announced-channel registry profile v1

The Go reference rebuilds one registry for a named Bitcoin tip, an authenticated btcd UTXO projection and a pinned corpus of legacy Lightning announcements. A verifier can replay the construction and check membership under the resulting manifest root. The corpus assumption is explicit. The collector supplies a curated set of eligible announcement messages, and a verifier accepts its digest under an independent coverage policy. A missing announcement conveys no fact about the existence or spentness of its channel. [RFC 0003](0003-open-channels.md)

## Inputs and validation

The caller supplies a trusted UTXO checkpoint consisting of network genesis, tip hash, next height and root. A block metadata source returns the independently accepted header and transaction count on that branch at the requested funding height. For each corpus message the evidence provides the full stripped funding transaction with its Bitcoin Merkle branch and the authenticated UTXO opening at the checkpoint. The transaction count comes from the block metadata source because Bitcoin's Merkle root does not uniquely encode tree width. [Funding transaction verification](../body/proof.go) · [UTXO checkpoint and transitions](../utxoproof/block.go)

| Input | v1 validation |
| --- | --- |
| Gossip envelope | Exactly 432 bytes including the big-endian message type 256. This profile accepts an empty feature vector and no appendages. It caps input at 65,536 messages. |
| Announcement payload | The 32-byte chain hash matches the checkpoint's genesis in wire order. The short channel ID splits into 24-bit height, 24-bit transaction position and 16-bit output index. Funding must have at least six confirmations. |
| Four signatures | Verify compact low-S secp256k1 ECDSA signatures over double-SHA256 of the payload after the signatures, including the feature-vector length. The two node keys sort lexicographically and the two funding keys must be distinct. All public keys use canonical compressed encoding. |
| Original funding | The transaction branch and count resolve the exact transaction position in the accepted header. The selected output's script must be a v0 P2WSH commitment to the BOLT 3 two-of-two script with compressed funding keys in lexicographic order. |
| Status | Inclusion of the exact value and script proves open under the accepted state. A valid empty-slot proof after confirming the original funding output proves that the outpoint no longer exists in the projection. A missing opening or malformed proof aborts the whole build. |

An invalid or unsupported announcement aborts this profile's entire build. The caller must expressly choose the curated input policy. Raw gossip filtering, other feature profiles, taproot announcements, splice lineage and route viability are outside v1. Byte-identical announcements appear once in the corpus commitment. Distinct signatures for the same validated payload contribute their distinct corpus records and produce one registry entry. Different validated payload hashes for the same outpoint abort with a conflict, including when that outpoint is spent. [BOLT 7](https://github.com/lightning/bolts/blob/master/07-routing-gossip.md#the-channel_announcement-message) · [BOLT 3](https://github.com/lightning/bolts/blob/master/03-transactions.md#funding-transaction-output)

The registry proof authenticates an entry relative to an independently trusted manifest root. Clients can fully replay the named corpus against the accepted Bitcoin data to check its construction. A local registry miss supplies no proof. UTXO membership or nonmembership checks are independent of registry membership. The checkpoint trust assumption covers UTXO completeness and branch validity. The fixture exercises the separately verified #11 transition and openings. The profile does not implement a succinct or zero-knowledge construction proof, authenticate collector completeness, or select a Bitcoin chain. [UTXO projection](../utxoproof/tree.go)

## Encoding

Let `H(tag, fields)` be SHA-256 over the ASCII domain `fermion/channel-root/v1`, one NUL byte, a one-byte tag and the concatenated fields. Integers are big-endian. Transaction IDs and Bitcoin block hashes use wire byte order.

| Tag | Fields |
| --- | --- |
| 1 | Distinct message count as u32, then full fixed-size messages in lexicographic byte order |
| 2 | Leaf index as u32, then the fixed 150-byte entry |
| 3 | Left child digest, right child digest |
| 4 | Padding index as u32 |
| 5 | Empty tree, no fields |
| 6 | Branch-bound UTXO checkpoint commitment, corpus commitment, real leaf count as u32, tree root |

Sort entries by wire-order txid bytes, then by numeric output index. An entry encodes the 32-byte txid, vout as u32, short channel ID as u64, value as u64 satoshis, the two 33-byte announced node keys and the 32-byte signed payload digest. A nonempty tree pads to the next power of two. A membership proof carries version 1 as u8, index as u32, the entry, and exactly the sibling hashes implied by the manifest count, from the leaf up. This is 155 bytes plus 32 bytes per sibling. The manifest hash commits the profile through its domain, the checkpoint through the #11 commitment, and the registry to the named corpus.

## Executable fixture

Run `go test -mod=readonly -v ./channelroot`. Fixed private fixture keys produce authentic BOLT 7 wire signatures for three P2WSH outputs in a constructed chain segment using the regtest genesis ID. The initial checkpoint is a seeded projection at height 105. The height 106 close has a real valid P2WSH witness and corresponding block witness commitment, both checked with btcd in the fixture. Two height 106 blocks descend from the common checkpoint. The close branch removes one outpoint through the #11 transition. The competing branch leaves it open. The fixture injects the accepted branch and a trusted starting state, using neither a live gossip feed nor a mined chain.

| Corpus and branch | Included channels | Manifest root |
| --- | --- | --- |
| Two announced, height 105 | 0 and 1 | `3e7356e0bc37dff4c0dc21965fe6983d6454b3ab80f682379e83458dd0b6c3e9` |
| Two announced, close branch at 106 | 0 | `902166f3884873f940a1580d387bd15429cecb4294e2ae632e74b6a8c266796d` |
| Two announced, competing branch at 106 | 0 and 1 | `b500b51ba0384094015579f95af0f9c9db1da1cd77cef5af881cd40cc3a57af5` |
| Third announcement added to corpus on close branch at 106 | 0 and 2 | `e1ea2d3a7b8951aa8f9f07f07e4dcdee8ccb15d285c683afa53ea23acdcaf0ef` |

The close branch's block hash is `8a10bc1369cc1e11d07a011ab1761fa052aed57b8794ba2fa6fdc905b947f840`. The competing branch's block hash is `6d8618f56739f549308932546bae0c6267cb71e7c779c544ed4e1a287f137391`. The shared two-announcement corpus digest is `c044c3a3a5e9f9473ef9bdec6a781a4e14162e0423c93e2366a4407d6aab0a5f`.

## Build and verification costs

Go 1.26.10 on Linux amd64, Intel Xeon Platinum 8573C, one Go execution thread. Times are the medians from five 250 ms runs of `go test -mod=readonly -bench=. -benchmem -count=5 -benchtime=250ms -cpu=1 ./channelroot`.

| Operation | Time | Evidence measured |
| --- | ---: | --- |
| Rebuild root after the close | 1.412 ms | Two signed 432-byte announcements. Includes fixture proof construction and checks. Starts with the accepted post-close checkpoint and excludes its derivation. |
| Decode and verify registry membership | 1.135 µs | 219 bytes for a three-entry tree with two siblings, excluding the manifest |
| Verify original funding and current absence from typed evidence | 45.097 µs | 180-byte stripped funding transaction, 32-byte Bitcoin Merkle sibling, 98-byte UTXO nonmembership opening, excluding the locator and accepted scope |

The fixture's pre-close funding membership opening uses 110 bytes. The #11 state transition uses 176 bytes of openings, with the close block and anchors supplied separately. The root update revalidates the entire corpus. These are small-fixture measurements and provide no network-scale or succinct prover estimate.
