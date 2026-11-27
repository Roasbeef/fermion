# Progressive transport for BIP158 basic filters

| Field | Value |
| --- | --- |
| BIP | Unassigned local draft |
| Layer | Peer Services |
| Type | Specification |
| Status | Experimental draft |
| Requires | BIP157, BIP158 |

## Abstract

This draft defines a four-stage transport for one BIP158 basic filter. The first stage carries the high bits of every mapped value. Three refinement stages recover the exact original filter bytes and their existing BIP157 commitment. A separately trusted checkpoint catalog can authenticate a first-stage miss without downloading the refinement stages. Peers can request the same stage of up to 16 blocks in one message.

## Motivation

Restoring a wallet can require testing many historical blocks with the same watch list. A coarse filter can identify blocks that need further examination, saving bytes when the client has independent evidence that the coarse filter corresponds to the accepted basic filter. Retaining the BIP158 representation lets a wallet finish any staged download or switch to ordinary BIP157 on the same chain.

## Conventions

`||` concatenates bytes. `SHA256d(x)` is `SHA256(SHA256(x))`. A domain string ending in `\x00` contains a single trailing NUL byte. Block hashes and digest fields are raw 32-byte values in Bitcoin wire order. Reversed block-explorer hex is a display format. CompactSize fields MUST use their shortest encoding. Requirements apply to this experimental profile.

## Encoding

Start from canonical BIP158 basic filter bytes. Decode `CompactSize(N)` and the `N` sorted mapped values from its Golomb-Rice `P = 19` stream. The block key is the first 16 raw bytes of its block hash. The range is `F = N × 784931`, and each value is the high 64 bits of the unsigned 128-bit product `SipHash-2-4(key, script) × F`. The transport retains the complete filter's `N`, its key, and the multiplicity and order of the mapped values. Distinct scripts can map to the same value.

| Stage | Bits of each value `v` | Encoding |
| --- | --- | --- |
| 0 | `v >> 12` | Delta-encode sorted high prefixes, starting at zero, with Golomb-Rice `P = 7` |
| 1 | `(v >> 8) & 15` | One nibble per value |
| 2 | `(v >> 4) & 15` | One nibble per value |
| 3 | `v & 15` | One nibble per value |

The Rice stream writes each delta's quotient as that many one bits followed by a zero, then its seven remainder bits. Bits in a byte and remainder bits are most significant first. The last byte is zero-padded to a byte boundary. A refinement puts the nibble for the even index in the high half of a byte and the next nibble in the low half. An odd count leaves a zero low nibble in the last byte. The count is carried in the message envelope. `N = 0` has four empty stage payloads and reconstructs the single byte `00`.

The decoder MUST accept stages 0 through 3 in order for a given block, require the same `N` in all stages, and enforce `N ≤ 100,000` and each stage payload ≤ 262,144 bytes. It MUST reject a truncated Rice stream or refinement, a complete trailing byte, nonzero padding, and a refinement whose length differs from `ceil(N/2)`. Bound the quotient before shifting and the delta before adding. At stage `s`, each accumulated value MUST be at most `(F − 1) >> (12 − 4s)` for `N > 0`. Refinement computes `(prior << 4) | nibble` and MUST preserve nondecreasing order, including equal values. The empty filter has no value bounds to evaluate. Check the declared count against the available bits before allocating storage.

After stage 3, encode the full sorted deltas using BIP158 `P = 19` and prepend canonical `CompactSize(N)`. Reject a reconstruction larger than 262,144 bytes including the count. That bound is this profile's, matching btcd's `wire.MaxCFilterDataSize`. BIP157 itself sets no filter size limit. Filters outside the staged profile remain eligible for ordinary BIP157 where the serving implementation accepts them.

## Peer messages

Fields below list the entire command payload. Commands use ordinary Bitcoin v1 framing or BIP324's long command form. There is no new service bit, message short ID, filter type or protocol version allocation. Use depends on explicit local agreement between peers. The prototype enables the feature only on regtest and simnet. The legacy `getcfilters`, `getcfheaders`, and `getcfcheckpt` commands retain their BIP157 definitions.

| Command | Field order | Bounds |
| --- | --- | --- |
| `getcfstage` | `block_hash[32] || stage:u8` | 33 bytes, stage 0–3 |
| `getcfstages` | `stage:u8 || CompactSize(k) || k × block_hash[32]` | 1–16 distinct hashes, stage 0–3, at most 514 bytes |
| `cfstage` | `block_hash[32] || stage:u8 || CompactSize(N) || CompactSize(L) || data[L]` | `N ≤ 100,000`, `L ≤ 262,144`, at most 262,187 bytes |

A group is transport batching. Its hashes are an ordered list, and each response contains one independent block's filter stage. A successful server sends exactly one `cfstage` for each requested hash in request order, using that block's own `N` and key. The group codec requires distinct hashes. A producer SHOULD prepare all members from one index snapshot and decline the group if any member is unavailable, outside the profile, or over budget. There is no completion marker or empty-result signal. Missing members are unresolved until retried or fetched via fallback.

Clients MUST correlate responses with the outstanding peer, hash and stage. Discard unsolicited messages, wrong stages and duplicate replies. Scope outstanding work and deadlines, and avoid overlapping requests with indistinguishable replies on a connection. Resource exhaustion, an unsupported peer, malformed data, reorganization, or incomplete responses require retry or ordinary BIP157. Silence is an unavailable result. In the btcd prototype `--experimentalprogressivecfilters` requires the committed-filter index. The server caps in-flight stage requests at four and bounds the writes for each group to ten seconds. These operational time limits are implementation policy.

## Wallet verification and matching

Let `Hprev` and `H` be the accepted BIP157 basic filter headers for the previous and current blocks on the selected branch. Use all-zero `Hprev` at genesis. Let `B` be the block hash and `Fhash` the basic filter hash. To verify a complete staged download, calculate `Fhash = SHA256d(reconstructed_bytes)` and require `SHA256d(Fhash || Hprev) = H`. BIP157 header selection remains the client's ordinary trust policy. Before recording a result, confirm that the block hash, height and filter headers still identify the accepted chain.

At stage `s`, map each wallet script with the block key and full `N`, then shift the mapped value right by `12 − 4s`. If none of these reduced targets appears among the accumulated prefixes, the bytes received so far report a miss. Once authentic, a prefix miss implies a full-filter miss, since a full match necessarily has the same prefix. A possible match requires refinement or ordinary BIP157, followed by normal transaction checks if the complete filter matches. Stage data alone can be used for scheduling. Without trusted early authentication, a prefix miss MUST be resolved with the complete hash-verified filter or an ordinary BIP157 fallback before omitting a block.

Cache authenticated prefixes by block hash and branch. Cache a complete reconstruction only after its header check. Recheck prior misses for the current watch set and after any change to the accepted branch or catalog trust. Reuse authenticated bytes to match additional scripts. A scanner that skips a block on an authenticated negative still advances its height and supplies the wallet's usual progress and reorg notifications.

## Trusted stage-zero checkpoint catalog

The checkpoint authority takes canonical complete filters from its authenticated chain source, applies the stage encoder above, and derives these two digests per block.

```text
Fhash = SHA256d(canonical_basic_filter)
S0 = SHA256d("cfilter-stage0/v1\x00" || B || Fhash || CompactSize(N) || stage0_data)
```

The canonical catalog has the following binary fields, with no trailing bytes.

| Offset | Size | Field |
| --- | ---: | --- |
| 0 | 4 | ASCII `FC01` (`46433031`) |
| 4 | 4 | `network_magic`, unsigned little-endian |
| 8 | 4 | Record count `C`, unsigned little-endian, `1 ≤ C ≤ 4,096` |
| `12 + 96i` | 32 | Block hash `B` |
| `44 + 96i` | 32 | Basic filter hash `Fhash` |
| `76 + 96i` | 32 | Stage-zero digest `S0` |

Records are strictly increasing by lexicographic order of the raw block hash bytes. Duplicate hashes, unsupported magic, wrong count or extent, and misplaced records are invalid. The byte length is exactly `12 + 96C`, at most 393,228. `checkpoint/catalog.go` accepts regtest and simnet magic, and supports sparse coverage. The expected catalog root is `SHA256d("cfilter-catalog/v1\x00" || exact_catalog_bytes)`. Its text grammar is exactly 64 ASCII hexadecimal digits, accepting either case, without `0x`, whitespace or byte reversal. The canonical printed root uses lowercase.

The wallet obtains the expected root independently of the serving peer and the catalog bytes. It MUST validate the canonical catalog and match its computed root before using any record. For early exit, look up the requested block `B`, check `SHA256d(Fhash || Hprev) = H`, recompute `S0` over the received canonical stage-zero bytes and their count, and match it against the trusted record. Confirm the branch and current watch set at use time. If the record, authority, branch, or digest check fails, require complete verification or ordinary BIP157. A trusted catalog root authenticates an authority's assertion about decomposition. The BIP157 header check ties that assertion to the correct complete filter but does not prove that the authority accurately derived the prefix. Standalone cryptographic proofs of correct decomposition are outside this profile.

The `fermion build` CLI reads block display hash and full BIP158 filter hex separated by whitespace, writes canonical catalog bytes, and prints the root separately. The optional immutable HTTP service serves the whole catalog at `GET /catalog/<lowercase-root>` with `application/octet-stream`. The transport can be replaced with a local file or another byte delivery mechanism. The source of trust is the independently distributed digest and its authority.

## Privacy and deployment

Requests contain public hashes. A serving peer can observe the subset, timing and sequence of refinement requests after stage zero. Grouped requests reduce message overhead and can still reveal the narrowed candidate set. BIP324 protects against a passive observer to the extent provided by that transport, while the peer sees its requests. Wallet policy can fetch predetermined groups with cover requests or complete all layers without a watch-dependent pattern. Those choices can trade bandwidth for privacy. A common catalog object avoids per-block catalog queries and still reveals its identity to the HTTP server. Existing BIP157 block-fetch privacy guidance applies.

This profile is experimental and uses explicit configuration. Mainnet discovery, service-bit allocation, multi-authority catalog governance, and cryptographic proofs for early negatives are future design work. Catalog roots supplied by the same peer give that peer the ability to forge an early miss.

## Conformance vectors and implementation coverage

The [fixed JSON vector](../testdata/progressive-v0.json) carries a synthetic regtest block hash in both orders, exact payload bytes, the full filter, both digests and the complete catalog. Here `B` is the 32-byte sequence from `00` through `1f`, `N = 3`, and the mapped values are `[0, 74565, 74565]`. The repetition must survive every stage.

| Item | Hex payload |
| --- | --- |
| Basic filter | `030000012345000000` |
| Stage 0 | `001200` |
| Stage 1 | `0330` |
| Stage 2 | `0440` |
| Stage 3 | `0550` |
| `getcfstage`, stage 0 | `B || 00` |
| `getcfstages`, stage 0, one hash | `00 || 01 || B` |
| `cfstage`, stage 0 | `B || 00 || 03 || 03 || 001200` |
| `Fhash`, raw | `462022e96c3fd8f5d6a45378a6b099c3bd980eb30ceb4974011ef844790c9aec` |
| `S0`, raw | `b5fa176166ffa3612c8b3df71401671a61a7e73a7d45126aaec24e05a3cf9aad` |
| Catalog root, raw | `a57c2e23ce5fa4b78d932e218bdb2008641b6baa4ea484dce5728c859b614d96` |

Conformance failures include flipping the padding nibble in stage 1, appending a zero byte to any stage, supplying a refinement twice, changing `N`, and mismatching the expected filter header. The reference codec round-trips published BIP158 filters and checks synthetic and randomized encodings, malformed stages, and fuzz seeds. The integration suite describes grouped requests for all stages, single-block requests, exact filter reconstruction, and legacy fallback against a simnet btcd process. It uses synthetic and coinbase fixtures and does not establish Internet interoperability or public-network privacy.

The Neutrino experiment can use Go's opt-in `simd/archsimd` SipHash implementation for batches of equal-length scripts on amd64 with AVX-512. The optimization preserves hash-to-range values and has scalar fallback. It does not change the encoding, evidence requirements, or P2P behavior. Kernel benchmarks do not measure whole-wallet restore speed.

## References

- [BIP157 — Client Side Block Filtering](https://bips.dev/157/)
- [BIP158 — Compact Block Filters for Light Clients](https://bips.dev/158/)
- [BIP324 — Version 2 P2P Encrypted Transport Protocol](https://bips.dev/324/)
- [Reference codec](../progressive/codec.go), [checkpoint catalog](../checkpoint/catalog.go), and [integration coverage](../integration/README.md)
- [Range union filters](range-union-filters.md)

## Copyright

Local working draft. Author attribution and publication license are pending before submission to the BIPs repository.
