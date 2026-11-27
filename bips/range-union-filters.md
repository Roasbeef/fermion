# Raw-script union filters for block ranges

| Field | Value |
| --- | --- |
| BIP | Unassigned local draft |
| Layer | Peer Services |
| Type | Specification |
| Status | Experimental draft |
| Requires | BIP157, BIP158 |

## Abstract

This draft defines an immutable file format and two experimental peer messages for one Golomb-coded filter covering an inclusive interval on a particular chain branch. The filter elements are the distinct raw scripts from the BIP158 basic filter sources across the interval. A verified negative covers each block in the interval for the scripts tested. Verification in this profile rebuilds the filter from an independently authenticated projection of all source scripts.

## Motivation

Wallet restore can involve testing many historical heights. A range filter lets a wallet reject an interval after authenticating a single object. A possible range hit defers the decision to narrower intervals or ordinary BIP157 filters. Bandwidth savings require a cheaper way to establish coverage than fetching the source scripts for every verification. This bounded profile specifies a representation, reproducibility checks and transport for evaluating that tradeoff.

## Conventions and source

`||` concatenates bytes. A domain string ending in `\x00` contains a single trailing NUL byte. Every fixed-width integer is unsigned little-endian. Hash fields carry raw 32-byte values in Bitcoin wire order. CompactSize fields use their shortest encoding. Heights are inclusive and identify blocks on one branch.

A source projection gives, for every block in order, its height, block hash, previous-block hash, every raw output script, and the resolved raw previous-output script spent by each non-coinbase input. A verifier MUST independently establish that the projection is complete and authentic for the requested interval. For sources built from full blocks, obtain spent scripts from independently validated transaction and prevout data for the branch. A transaction Merkle root alone leaves those prevouts unresolved.

The block sequence MUST contain one to 16 consecutive heights. This bound belongs to profile version 0. The 64- and 256-block ranges discussed in [RFC 0002](../rfc/0002-filter-flavors.md) are experiments that need a new profile version or a composition of 16-block objects. Every block after the first MUST name the preceding block hash as its parent. Check height arithmetic for overflow. A single-block interval has identical height and hash at both ends. The endpoint hashes and heights MUST agree with the verifier's selected chain at use time.

## Construction

Take all nonempty spent previous-output scripts and every nonempty output script whose first byte differs from `OP_RETURN` (`6a`). The `OP_RETURN` exclusion applies to the output group. The source MUST account for prevouts created before the first height when they are spent within the interval. Deduplicate included scripts by exact byte equality across the entire interval before computing `N`. If two distinct scripts map to the same integer, retain both mapped values. Sort the mapped values in unsigned numeric order.

Serialize the interval descriptor as the first 77 bytes of the object. Define the shared range key as the first 16 bytes of `SHA256("fermion/range-filter/key/v1\x00" || descriptor)`. For each included script, apply SipHash-2-4 with this key and take the high 64 bits of the unsigned 128-bit product of the hash and `N × 784931`. Delta-encode the sorted values from zero using Golomb-Rice `P = 19`. Write the quotient as that many one bits followed by a zero, followed by exactly 19 remainder bits. Write bits most significant first and zero-pad to a byte boundary. The GCS bytes are `CompactSize(N) || rice_stream`. The empty set has `N = 0` and GCS bytes `00`.

The range GCS is a single union under a new key. [A progressive group](progressive-basic-filters.md) transports stages for several independent BIP158 filters, each with its own block key and count. Per-block hashes have already been mapped under their own keys and ranges. A raw-script union requires the original items because combining encoded filters or their mapped values loses that information.

## File format

| Offset | Size | Field |
| --- | ---: | --- |
| 0 | 1 | Version `01` |
| 1 | 4 | Bitcoin network magic |
| 5 | 4 | First height |
| 9 | 4 | Last height |
| 13 | 32 | First block hash |
| 45 | 32 | Last block hash |
| 77 | 4 | GCS byte length `L` |
| 81 | `L` | Canonical GCS bytes |
| `81 + L` | 32 | Object commitment |

The commitment is `SHA256("fermion/range-filter/commitment/v1\x00" || object[0 : 81 + L])`. Both range digests use a single SHA-256. The object occupies exactly `113 + L` bytes. `1 ≤ L ≤ 262,144`, `0 ≤ N ≤ 100,000`, and the source projection is bounded to 262,144 raw scripts and 16,777,216 raw script bytes. Count excluded scripts and duplicates toward these raw limits. The full file has a minimum of 114 and a maximum of 262,257 bytes.

Reject unsupported versions, invalid lengths, trailing bytes, bad scopes or counts, malformed GCS and incorrect commitments. Bound counts and lengths before allocating and arithmetic before shifting or adding. An implementation may check canonical GCS serialization by comparing with bytes it rebuilds from the verified projection. Authenticate coverage before using the GCS for a negative.

## Peer messages

| Command | Payload | Bounds |
| --- | --- | --- |
| `getcfrange` | `first_block_hash[32] || last_block_hash[32]` | 64 bytes |
| `cfrange` | `CompactSize(S) || exact_range_object[S]` | `114 ≤ S ≤ 262,257`, at most 262,262 bytes including CompactSize |

Use ordinary Bitcoin v1 framing or BIP324's long command form. The connection supplies network context. The response supplies version, heights, endpoint hashes and all file bytes. The client MUST correlate the object with the requested endpoints and network. A serving node checks that the last hash is at its recorded height on the active chain and the first hash identifies its ancestor at the recorded first height. A successful response contains the exact precomputed object. For an unknown, stale, unavailable or over-budget interval, the server can decline with silence. Use a bounded timeout and correlate only a response from the requested peer that matches the outstanding interval. A timeout leaves the interval unresolved.

The btcd serving profile is opt-in with `--regtest` or `--simnet`, `--experimentalprogressivecfilters`, and up to 16 `--experimentalrangecfilter=<file>` inputs. It checks local files at startup, indexes them by endpoints and relays precomputed bytes. The file format accepts network magic for reproducible offline experiments. The experimental wire profile leaves service-bit allocation, message short IDs, discovery and mainnet deployment open.

## Verification and wallet behavior

1. Obtain the expected network, endpoint heights and hashes from the accepted chain and the local request policy. Correlate the response to that exact interval.
2. Check envelope bounds, version, total length and the object's digest. Decode the descriptor and check the recorded heights and hashes against the independent projection.
3. Reproduce the union, key and GCS from the complete authenticated projection. Require byte equality with the received GCS. A peer can change GCS bytes and calculate a new valid digest. Accepted BIP157 filter headers authenticate their respective per-block filters, and this profile uses independent source verification for the union.
4. Test the current watch list using the descriptor-derived key. A successful no-match permits omitting the interval for exactly those scripts. A match is a candidate for follow-up using a narrower verified range or per-block BIP157 filters. Locate blocks and confirm transactions through the ordinary wallet workflow.
5. On a scope mismatch, verification error, unavailable projection or timeout, use an authenticated alternative such as ordinary BIP157. Recheck membership after a change in the watch set and branch applicability after any reorganization. Preserve wallet progress and rollback semantics.

Keep unchecked and verified objects distinct. The reference `rangefilter.Verify` returns a `VerifiedRange` only on successful rebuild. Its `MatchAny` fails conservatively for an unverified value or a matching error. A client lacking the authenticated source can receive, store and integrity-check the bytes. It needs independent coverage evidence before using a negative. A trusted range catalog or a proof that the range was derived from authenticated raw scripts would require a separate profile defining its evidence and trust assumptions.

## Privacy and limits

A fixed interval request reveals the requested window. Selective descent and subsequent per-block requests can reveal a narrower candidate interval. Fetching a predetermined set of public objects or adding cover requests can reduce dependence on wallet state. Ordinary BIP157 guidance also applies to fetching candidate blocks. Larger aligned ranges, cheap coverage proofs, discovery, and bandwidth and privacy measurements on representative wallet traces remain research questions.

## Conformance vector and implementation coverage

The reference vector in [`rangefilter/range_test.go`](../rangefilter/range_test.go) uses synthetic heights 42 and 43 and network magic `0709110b` in integer hex. The raw first hash starts with byte `11` and the raw last hash starts with byte `22`, each followed by 31 zero bytes. The second block names the first as its parent. This is an offline format vector. Experimental P2P deployments use regtest or simnet.

| Height | Output scripts in order | Spent previous-output scripts |
| ---: | --- | --- |
| 42 | empty, `51`, `6a51`, `52` | empty, `53`, `51` |
| 43 | `52`, `53` | `54`, `52` |

The resulting union is `{51, 52, 53, 54}` with `N = 4`. The GCS is `0452fcad4e0309a5ec1a12c0`. Concatenate the following lines to obtain the 125-byte object.

```text
010b1109072a0000002b000000
1100000000000000000000000000000000000000000000000000000000000000
2200000000000000000000000000000000000000000000000000000000000000
0c0000000452fcad4e0309a5ec1a12c0
88524efb2eb37730ac888925e82fccaecf35de8276b55f2b24d43bb4bae82a56
```

The `getcfrange` payload concatenates the first and last hashes. The `cfrange` payload prepends `7d` to the object. The verified range matches each of `51`–`54`. The empty script, `6a51` and `55` miss in this vector. Invalidating the included scripts, branch scope or source coverage causes verification to fail. Recomputing the digest over an altered GCS still fails projection-based verification.

Reference tests cover the fixed bytes, order independence after deduplication, malformed lengths and commitments, invalid intervals and projections, resource bounds, and an empty filter. These tests establish local reproducibility and rejection behavior. Interoperability on public networks, production privacy, and wallet-recovery savings remain unevaluated.

## References

- [BIP157 — Client Side Block Filtering](https://bips.dev/157/)
- [BIP158 — Compact Block Filters for Light Clients](https://bips.dev/158/)
- [BIP324 — Version 2 P2P Encrypted Transport Protocol](https://bips.dev/324/)
- [Range reference implementation](../rangefilter/range.go)
- [Progressive transport for basic filters](progressive-basic-filters.md)

## Copyright

Local working draft. Author attribution and publication license are pending before submission to the BIPs repository.
