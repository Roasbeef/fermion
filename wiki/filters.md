# Filters and wallet access patterns

BIP158 pays the filter download once for all scripts in the wallet. The full-block cost is the union of candidate blocks. A fresh scan grows with the covered interval. A repeated scan of cached filters is mainly a local CPU and disk operation. Newly derived receive and change scripts may need earlier coverage under the wallet's discovery policy. [B157, B158 and NEU](../raw/sources.md)

**Measured.** Binary Fuse reduced lookup CPU on the published ARM fixture, while total bytes including blocks stayed near the regular filter. An encoding change cannot eliminate blocks with genuine wallet hits. **Modeled.** The progressive scheme saves about 519 MiB on the ordinary 24-script fixture and about 406 MiB on the 96-script fixture, where actual candidate blocks dominate. Grouping refinements hides some individual heights but downloads more data. [FIX, FUSE and GCS](../raw/sources.md) · [Replay](../simulations/README.md)

**Proposed.** Tune ranges to temporal sparsity and per-stage precision to watch-set size. A large watch set is more likely to open each coarse stage even when every script is absent. Range unions and per-block refinements can be benchmarked independently. Sparse single-script results from RANGE do not extrapolate to a wallet whose real activity touches most ranges. [Local draft BIP](../rfc/0002-filter-flavors.md) · [RANGE](../raw/sources.md)

## Two ways to combine filters

A range union changes *which blocks* a query covers. A same-block cascade changes *how much evidence* a client downloads for one block. In the latter, a cheap outer filter covers all eligible scripts. On a possible match, the wallet fetches a second filter for that block, then fetches the body on a surviving match. Purszki tested both Fuse→Fuse and Fuse→BIP158. The progressive proposal in RFC 0002 instead reveals successive bits of the same mapped values. Each has a different model for the probability and cost of the second request. [FUSE-BENCH, RANGE and B158](../raw/sources.md) · [RFC 0002](../rfc/0002-filter-flavors.md)

| Wallet fixture | Pi 5 GCS scan | Pi 5 Fuse8→GCS scan | Total bytes saved by Fuse8→GCS | Occupied 16-block ranges | Occupied 256-block ranges |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ordinary, 24 scripts | 14.55 s | 1.18 s | 15.2% | 760 / 3,126 | 184 / 197 |
| Taproot power user, 96 scripts | 14.83 s | 4.92 s | 0.75% | 2,267 / 3,126 | 197 / 197 |
| One script with four hits | — | — | — | 4 / 3,126 | 2 / 197 |

The first three data columns come from the published 50,000-block benchmark. CPU covers deserialization and matching. The byte totals include requested filters and matching blocks. Its prototype skipped 55 tiny blocks. The last two columns count height-aligned ranges intersecting the same interval, including both partial edge ranges. A true hit forces a range to open even with a perfect filter. Range false positives and authentication would add cost. [FUSE-BENCH and FIX](../raw/sources.md) · [Replay](../simulations/README.md)

For a sparse historical scan, try an authenticated 256-block union and refine on demand. Try shorter ranges for the 24-script fixture. For a frequently reused address, estimate the fraction of ranges its history touches before paying for another full level. A local cached per-block Fuse index also deserves a CPU comparison for repeated watches. Include construction, disk space and the source of the original scripts in that comparison. An existing BIP158 filter cannot be decoded into the original scripts.

A malicious outer filter can omit a wallet hit. Fetching a valid inner GCS only on positive outer results leaves that omission invisible. Use a locally built index, a verified construction tied to the accepted branch and complete script set, or fall back to the basic scan. Price grouping or padding of the on-demand reads since their heights reveal wallet interest to the serving peer. Specify deterministic small-set and construction-failure behavior before treating any new encoding as safe to skip on. [RFC 0002](../rfc/0002-filter-flavors.md)

## SIMD opportunities

| Path | Work to batch | Benchmark limit |
| --- | --- | --- |
| Client, BIP158 or Fuse | SipHash independent scripts under one block key. Try the same watched script across independent historical block keys for very small wallets. | Current GCS matching also spends time decoding variable-length deltas. Preserve early exits, watch-set changes and callback order. |
| Client, Fuse | Compute fingerprint indices for several scripts together, then compare the XOR of the table entries. | Scattered reads may dominate on a large range filter. Test warm and cold cache and an ARM phone. |
| P2P index builder | Hash independent output and spent-prevout scripts sharing a block or range key. Build immutable branch-specific objects once and serve cached bytes. | Measure prevout I/O, deduplication, sorting or Fuse construction, retries and rebuild time. Each range has its own key. |
| PIR server | Use the PIR implementation's vectorized database scan and measure multiple queries per database pass where supported. | YPIR's artifact already uses AVX-512. Test the proposed directory and body page sizes, memory traffic, packing and p95 at expected concurrency. |

The local x86 experiment measures AVX2 SipHash alone. All lanes produce scalar-identical results. It covers neither GCS decoding nor Fuse table access. Keep acceleration local to the implementation and compare scalar and vector outputs against the same vectors. [Microbenchmark](../simulations/README.md#batched-siphash) · [SIP, B158, YPIR and YPIR-IMPL](../raw/sources.md)
