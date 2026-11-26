# RFC 0001 · Authenticated private wallet history

| Field | Value |
| --- | --- |
| Status | Research draft, logical protocol v0 |
| Scope | Full historical snapshot for a specified Bitcoin network |
| Participants | Builder, proof producer, archive, wallet |
| Dependencies | Bitcoin headers and transaction commitments, deterministic prevout resolution, an authenticated dictionary and a PIR suite |

### Motivation

Restoring a frequently reused address can require downloading thousands of distinct matching blocks. A history page can carry several transactions and proofs selected by one script. The same interface must cheaply answer an unused HD address and detect a server that withholds a page.

### Objects and ordering

The consensus identifiers use Bitcoin wire hash byte order. A script key identifies the exact serialized scriptPubKey bytes. Distinct scripts remain distinct even when they touch the same transaction. A manifest names the genesis hash, inclusive start and stop heights, stop block hash, predecessor state commitment, ordered header commitment, dictionary root, page layout, PIR suite and construction-proof identifier. Clients MUST bind responses and proofs to the same manifest. A short snapshot interval needs the prior UTXO state to resolve spends of outputs created before its start.

| Record | Committed fields |
| --- | --- |
| Directory entry | Exact script key, event count, page count, ordered page root |
| Receive | Height, transaction position, output index, outpoint, value |
| Spend | Height, transaction position, input index, previous outpoint and its resolved script key |
| Page | Script key, zero-based page ordinal, logical length, events, bodies or body references, authentication data |
| Body | Serialized transaction and its block position. Include witness and witness evidence when the wallet's operation depends on witness bytes |

Order events by height, transaction position, kind (receive then spend) and position within that kind. Record each matching input and output. Deduplicate body bytes by transaction position without discarding events. A candidate locator packs two unsigned 32-bit fields as `(uint64(height) << 32) | txPosition`, serialized in eight big-endian bytes. Height 1 and position 2 encode as `0000000100000002`. The manifest identifies the branch. Overflow MUST be rejected. The event index remains separate.

### Requests and verification

1. **Accept a snapshot.** Check the network, coverage, branch, layout and verification policy. Verify the reusable construction proof or select an explicitly trusted commitment. The proved transition must enumerate all transactions in order, join spends to prior outputs and derive the exact event lists. Checking membership of returned transactions alone permits omission.
2. **Find the script.** Derive a script locally and privately read every candidate bucket selected by the declared placement rule. Check full keys. A lookup returns a verified directory entry, authenticated absence or an error. An empty row from one candidate bucket cannot establish absence elsewhere. The wallet MUST reject unresolved collisions and missing proofs.
3. **Read the committed pages.** Request fixed-size rows by private index. Verify the script, ordinal, length and path to the entry's root. Verify each body against the committed history or its Bitcoin inclusion evidence. Authenticate witness-bearing data separately where required by BIP141. All declared pages and events must be accounted for before accepting the history. Bound lengths and proof work before allocating buffers.
4. **Advance discovery.** Process receive and change branches according to the wallet's gap policy. A missing page, unavailable archive or invalid negative leaves that coverage incomplete. Retry another archive or scan that interval with authenticated filters.
5. **Commit the handoff.** Atomically persist the applied history and covered block hash. Recheck that the snapshot tip is on the accepted branch and begin scanning the next block. On a reorg, roll back to a common ancestor using the wallet's undo state, invalidate branch-specific coverage and replay.

### Privacy profiles and failure cases

A locator-only lookup hides the directory selection. A subsequent clear request for that locator reveals the exact transaction to the body server. To protect both selections, use a second PIR store for bodies or serve them in the script's private pages. Fetch authentication paths privately when a clear request would identify a leaf. Padding only row length still exposes the number and timing of reads. Querying a named shard reveals the shard.

Conformance fixtures should include an absent HD script, a receive and spend in the same block, two inputs spending outputs on the same script, a partially filled final page, an oversized body continued on another page, a swapped ordinal, a truncated event list and two forks at the same height. A test succeeds only when the returned history, including omissions, is verifiable through the named stop hash.

### Open wire decisions

The [fixed-row archive profile](../archive/README.md) specifies the first executable locator-only realization. A sorted directory and indexed Merkle paths authenticate rows under a separately pinned manifest. The [reference client](../docs/private-locator-recovery.md) includes each path in the same private record and authenticates either a complete extent or adjacent directory keys. The encoding is experimental. Deployment suite selection, body framing, chain-based snapshot construction and wallet integration are tracked in the [milestone plan](../docs/issue-plan.md).

The draft fixes the logical result and locator vector. Tagged hashing and serialization for the manifest, authenticated dictionary and non-membership format, deterministic bucket overflow, page padding and fragmentation limits, proof envelope and transport framing need byte-level test vectors before independent implementations can interoperate. Clients MUST reject unknown mandatory versions. [Design and measured assumptions](../docs/system-design.md)
