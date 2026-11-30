# Filters and wallet access patterns

BIP158 pays the filter download once for all scripts in the wallet. The full-block cost is the union of candidate blocks. A fresh scan grows with the covered interval. A repeated scan of cached filters is mainly a local CPU and disk operation. Newly derived receive and change scripts may need earlier coverage under the wallet's discovery policy. [B157, B158 and NEU](../raw/sources.md)

**Measured.** Binary Fuse reduced lookup CPU on the published ARM fixture, while total bytes including blocks stayed near the regular filter. An encoding change cannot eliminate blocks with genuine wallet hits. **Modeled.** The progressive scheme saves about 519 MiB on the ordinary 24-script fixture and about 406 MiB on the 96-script fixture, where actual candidate blocks dominate. Grouping refinements hides some individual heights but downloads more data. [FIX, FUSE and GCS](../raw/sources.md) · [Replay](../simulations/README.md)

**Measured on early mainnet.** A replay of real blocks through height 14,131 runs the staged codec and 16-block unions on windows of up to 8,192 blocks. Staged transport never beats classic filters there, because those filters are tens of bytes each and per-message framing dominates. A range union plus refinement costs 124,439 B against 509,872 B classic for 128 absent watches over 8,192 blocks. These blocks are nearly empty, so the result bounds framing overhead and says little about modern filters. [Replay and break-even table](../experiments/filterreplay/README.md)

**Proposed.** Tune ranges to temporal sparsity and per-stage precision to watch-set size. A large watch set is more likely to open each coarse stage even when every script is absent. Range unions and per-block refinements can be benchmarked independently. Sparse single-script results from RANGE do not extrapolate to a wallet whose real activity touches most ranges. [Local draft BIP](../rfc/0002-filter-flavors.md) · [RANGE](../raw/sources.md)

## Measured floor on modern blocks

A replay of difficulty epoch 484, heights 975,744 through 977,759, prices every public-filter design from real scripts. The harness rebuilds each block's basic filter and four type-restricted filters and requires them to equal the bytes block-dn serves. All 10,080 matched. Precisions are tuned on the first week and reported on the second. [Experiment and receipt](../experiments/filterfloor/README.md) · [BULK](../raw/sources.md)

**Measured.** A block holds 6,986 distinct filter elements, 3,989 created and 2,997 only spent. P2WPKH is 67% of them and taproot 10%. The basic filter averages 18,387 B and costs 21.06 bits per element. A 16-block union keeps 80.7% of its blocks' elements and a 2,016-block union 42.4%.

**Modeled from those sizes, for 41 scripts and hits in 0.1% of blocks.** BIP158 costs 989 MB per year of blocks scanned. An ideal single filter per block costs 805 MB, so BIP158 is within 23% of its floor and tuning the precision to the watch set saves 11%. A coarse first filter with the full filter fetched on a match costs 581 MB and sends about 5,700 height requests a year, of which under 1% name a true block. A taproot-only filter costs 110 MB with no request at all, and 67 MB without spent scripts. Staging that flavor reaches 38 MB. Range unions do not beat per-block staging: 502 MB at 16 blocks and 525 MB at 144.

| Lever | Effect on bytes | What it costs |
| --- | --- | --- |
| Precision tuned to the watch set | −11% at 41 scripts, −37% at one, none at 1,001 | A filter per precision class, each needing its own commitment |
| A second stage on a match | −41% at 41 scripts, −67% at one, −17% at 1,001 | Height requests that are mostly cover. Loses when the wallet touches many blocks |
| One script class | −89% for taproot, −33% for P2WPKH | Shrinks as the class grows |
| Created outputs only | −43% | Spends that pay nothing back to the wallet are invisible |
| Unions across blocks | Sets shrink to 81% at 16 blocks and 42% at 2,016 | A union names a range and each hit opens all of it |

Every public-filter design stays linear in blocks scanned. A batched query between two peers over one table per epoch is priced at 15 MB per year for 41 scripts and 329 MB for 1,001, and over a single table at under 1 MB for 41 at any age. That family is linear in scripts instead. Matching a wallet against a year of full filters takes 12 to 15 seconds on one core, so bytes bound the rescan. [Two-peer pricing](../experiments/filterfloor/README.md#a-query-between-two-peers) · [Retrieval study](retrieval-families.md)

### Proposed: filters that are cheaper to prove

**Open question, modeled only.** In the derivation model, 61% of a basic filter's hashing authenticates previous transactions, and 0.2% hashes the filter and its header. Another filter hash therefore saves almost nothing. A filter of created scripts and spent outpoints needs no previous transactions. The model puts its hashing at 16.0 million cycles per block against 40.9 million. With every outpoint it is 68% larger than the basic filter. Listing each previous txid once makes it 55% larger, and leaving out same-block txids makes it 18% larger. The two txid forms also match whenever anyone spends another output of a large payment. A wallet has to find its outputs before it can look for their spends.

Two designs avoid sorting in the guest. A sort supplied as a hint gives the exact BIP158 filter. An XOR-based filter also avoids the Golomb coding, and no table can match everything if the fingerprint is independent of the slots. Its prover can still make chosen scripts match, which can show who holds them. It also has no single right encoding, so comparing peers no longer works. None of this is built, and no RFC adopts it. [Design and prototype stages](../docs/proof-wave.md#future-extension-filters-that-are-cheaper-to-prove)

## Two ways to combine filters

A range union changes *which blocks* a query covers. A same-block cascade changes *how much evidence* a client downloads for one block. In the latter, a cheap outer filter covers all eligible scripts. On a possible match, the wallet fetches a second filter for that block, then fetches the body on a surviving match. Purszki tested both Fuse→Fuse and Fuse→BIP158. The progressive proposal in RFC 0002 instead reveals successive bits of the same mapped values. Each has a different model for the probability and cost of the second request. [FUSE-BENCH, RANGE and B158](../raw/sources.md) · [RFC 0002](../rfc/0002-filter-flavors.md)

| Wallet fixture | Pi 5 GCS scan | Pi 5 Fuse8→GCS scan | Total bytes saved by Fuse8→GCS | Occupied 16-block ranges | Occupied 256-block ranges |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ordinary, 24 scripts | 14.55 s | 1.18 s | 15.2% | 760 / 3,126 | 184 / 197 |
| Taproot power user, 96 scripts | 14.83 s | 4.92 s | 0.75% | 2,267 / 3,126 | 197 / 197 |
| One script with four hits | — | — | — | 4 / 3,126 | 2 / 197 |

The first three data columns come from the published 50,000-block benchmark. CPU covers deserialization and matching. The byte totals include requested filters and matching blocks. Its prototype skipped 55 tiny blocks. The last two columns count height-aligned ranges intersecting the same interval, including both partial edge ranges. A true hit forces a range to open even with a perfect filter. Range false positives and authentication would add cost. [FUSE-BENCH and FIX](../raw/sources.md) · [Replay](../simulations/README.md)

For a sparse historical scan, try an authenticated 256-block union and refine on demand. The executable range profile is limited to 16 blocks, so a wider range needs a new profile version or a composition of 16-block objects. Try shorter ranges for the 24-script fixture. For a frequently reused address, estimate the fraction of ranges its history touches before paying for another full level. A local cached per-block Fuse index also deserves a CPU comparison for repeated watches. Include construction, disk space and the source of the original scripts in that comparison. An existing BIP158 filter cannot be decoded into the original scripts.

A malicious outer filter can omit a wallet hit. Fetching a valid inner GCS only on positive outer results leaves that omission invisible. Use a locally built index, a verified construction tied to the accepted branch and complete script set, or fall back to the basic scan. Price grouping or padding of the on-demand reads since their heights reveal wallet interest to the serving peer. Specify deterministic small-set and construction-failure behavior before treating any new encoding as safe to skip on. [RFC 0002](../rfc/0002-filter-flavors.md)

## SIMD opportunities

| Path | Work to batch | Benchmark limit |
| --- | --- | --- |
| Client, BIP158 or Fuse | SipHash independent scripts under one block key. Try the same watched script across independent historical block keys for very small wallets. | Current GCS matching also spends time decoding variable-length deltas. Preserve early exits, watch-set changes and callback order. |
| Client, Fuse | Compute fingerprint indices for several scripts together, then compare the XOR of the table entries. | Scattered reads may dominate on a large range filter. Test warm and cold cache and an ARM phone. |
| P2P index builder | Hash independent output and spent-prevout scripts sharing a block or range key. Build immutable branch-specific objects once and serve cached bytes. | Measure prevout I/O, deduplication, sorting or Fuse construction, retries and rebuild time. Each range has its own key. |
| PIR server | Use the PIR implementation's vectorized database scan and measure multiple queries per database pass where supported. | YPIR's artifact already uses AVX-512. Test the proposed directory and body page sizes, memory traffic, packing and p95 at expected concurrency. |

The local x86 experiment measures AVX2 SipHash alone. All lanes produce scalar-identical results. It covers neither GCS decoding nor Fuse table access. Keep acceleration local to the implementation and compare scalar and vector outputs against the same vectors. [Microbenchmark](../simulations/README.md#batched-siphash) · [SIP, B158, YPIR and YPIR-IMPL](../raw/sources.md)

## Go staged-matcher prototype

The Go 1.26 amd64 experiment uses `simd/archsimd` for contiguous runs of equally sized scripts. The dispatcher checks CPU features and lengths. On a Xeon Platinum 8573C, the 22-byte-script mapping benchmark took 3.179 versus 1.479 µs for 128 scripts and 12.618 versus 5.477 µs for 512, with zero allocations in the measured loop. These are matcher microbenchmarks from the Neutrino fork. This repository holds no receipt for them. The separate 1,024-block simulation counts transfer bytes including a cold catalog and assumes authenticated early misses. [Go benchmark](https://github.com/Roasbeef/neutrino/blob/a15213a7b2c5471316912e317aa55c76ed8e883a/internal/filterhash/map_test.go) · [Transfer model](../simulations/progressive/README.md)
