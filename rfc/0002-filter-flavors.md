# Draft BIP · Optional compact filter representations

| Field | Value |
| --- | --- |
| Local document | RFC 0002, no assigned BIP number |
| Layer | Peer Services |
| Status | Research draft |
| Dependencies | BIP157 and BIP158 |

### Abstract and motivation

Peers may serve a progressive representation of a basic filter or a filter covering a range of blocks. A wallet can stop after an authenticated negative and can still use BIP157 for every block. Negotiation is opt-in. This draft reserves no P2P command, service bit or filter-type value.

The experimental formats and test vectors are specified in [progressive basic filters](../bips/progressive-basic-filters.md) and [range union filters](../bips/range-union-filters.md).

### Progressive basic filter

Use the original BIP158 block key, item count, range mapping and sorted value sequence, including duplicate mapped values. In the experimental profile, send the high bits of each mapped value with twelve low bits deferred. Three streams then contribute the next four bits in order. All streams use the same item order. For an example mapped value `0x12345`, the high part is `0x12` and the subsequent digits are `3, 4, 5`. Concatenation recovers the mapped value. Re-encode the full list with the ordinary BIP158 encoder for a byte-equivalence test.

A stage can eliminate a queried script only when its prefix cannot occur at that stage. Before suppressing a block fetch, the wallet MUST check that the partial object corresponds to the accepted basic filter for that block. The existing filter header authenticates a fully reconstructed filter. A separately authenticated layer root with a proof of correct decomposition is one candidate for verifying partial objects. If that relation cannot be verified, fetch the remaining layers or use the basic filter. Reconstructing every layer is interoperable with the original filter checks but forfeits early-exit savings.

### Range filter

Construct the union of original included output and spent-prevout scripts over a contiguous branch interval, using one specified range key. BIP158 filters use different per-block keys, so OR-ing or merging encoded basic filters does not construct this union. Commit the inclusive bounds, boundary hashes, key derivation, element count, codec version and range object. A verified negative covers every child for the tested scripts. A possible match leads to narrower ranges or ordinary per-block filters.

### Transport and compatibility

A capability advertisement describes the family, version, stage or range layout, maximum object size and coverage. Requests identify the network, stop block hash, interval and stage. Responses bind those fields to payload and evidence. A client MUST cap work and reject wrong-branch objects, unexpected ranges, inconsistent counts, truncated streams and missing evidence. Use existing peers when extensions are unavailable. Clients cache branch-specific objects separately from decisions tied to a particular watch set. Adding a script invalidates a cached wallet-specific negative for that script's covered interval.

Selective fetching can reveal interesting heights to a peer. A wallet can request aligned groups, prefetch layers, or download the same public range objects as other wallets. A scanner that skips filter downloads still advances its header cursor and emits the callbacks its wallet expects.

### Evaluation and open parameters

The 16-, 64- and 256-block ranges and the twelve deferred bits are experiments. Measure the tradeoff across whole watch sets, including empty keys and genuine matches. Compare GCS with Binary Fuse for local CPU and with Ribbon/BuRR for storage. Deterministic build, proof semantics, byte encodings, resource limits, discovery, request/response vectors and deployment allocations remain open. [Sources and replay](../wiki/filters.md)

A separate comparison uses a low-precision per-block Fuse prefilter and requests the ordinary BIP158 filter only for candidate blocks. Compare this with flat Fuse, progressively refined GCS and a range union on the same wallet traces. Include the cost of authenticating an outer negative and the privacy cost of selective inner requests. [Measured comparisons and SIMD experiments](../wiki/filters.md#two-ways-to-combine-filters)
