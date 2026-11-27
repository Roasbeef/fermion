# System design

The [current handoff](next.md) links the running experiments and their verification. The [issue plan](issue-plan.md) maps the remaining work to GitHub milestones. For the implemented PIR path, follow a private read from [pinned manifest to verified locators](private-locator-recovery.md).

The [measured workload comparison](../experiments/ypir/README.md) and [mainnet filter replay](../experiments/filterreplay/README.md) give concrete instances of the choices below. The handoff records which archive, wallet and proof paths can be run today. [Current handoff](next.md)

A wallet derives receive and change scripts locally, chooses its historical coverage, and hands a block-hash cursor back to Neutrino. The archive answers questions about scripts. A P2P provider serves the same filter object to every wallet asking for a block or range. Those access patterns have different costs and privacy properties.

| Wallet operation | First choice | What changes the choice |
| --- | --- | --- |
| Follow the tip, brief offline interval | Basic P2P filters | Cached filters can be tested against an expanded watch list |
| Recover an ordinary HD wallet from seed | Compare a scan from the birthday with batched private directory and page reads, then follow the live tail | Count receive and change lookahead, including empty probes. On P2P, try a per-block cascade or short ranges |
| Recover a frequently reused script | Look up the directory entry and read the ordered private history and body pages | True hits may touch almost every range. Page fill, witness size, padding and distinct matching block count decide the cost |
| Look up a sparse historical watch | Try an authenticated coarse range and refine positives, or price one private script lookup | A long interval with few occupied ranges favors skipping. Cached data, archive setup and selective request leakage can change the choice |
| Check a known funding outpoint | Proven UTXO membership at H or authenticated spend history through H | A UTXO snapshot alone cannot rebuild historical wallet activity |

## Choosing a filter for historical recovery

The P2P design has three independent choices. The wallet can choose the height interval to test, the representation of its scripts and how much of that representation to fetch. Deployed BIP158 remains the baseline and fallback. [Delving range RFC](https://delvingbitcoin.org/t/rfc-block-range-filters-a-k-a-hierarchical-filters/2735) · [Delving Binary Fuse discussion](https://delvingbitcoin.org/t/binary-fuse-filters-as-an-alternative-to-bip-158-gcs/2428)

| Candidate | What a wallet reads | What it buys |
| --- | --- | --- |
| Range union | One filter for an aligned interval, then child ranges or per-block filters on a hit | A negative skips every child lookup. The builder needs the original output and spent-prevout scripts under one branch-specific range key. Per-block basic filters have different keys and cannot be merged into this object |
| Flat Binary Fuse or a per-block cascade | Flat Fuse serves one table per block. Fuse8→GCS serves an 8-bit fingerprint table first and a basic filter on a possible hit | Flat Fuse targets lookup CPU. The cascade also avoids downloading the inner filter for most negative blocks when the watch set is small enough |
| Progressive basic filter | Fetch high bits of the sorted BIP158 mapped values and refine surviving prefixes with further bits | The full sequence reconstructs the basic filter. Each partial negative needs evidence tying the prefix to that filter. The published Fuse timings do not measure this design |

For a block with no wallet hits, a stage with per-script false-positive probability `p` opens with probability approximately `1 − (1 − p)^w` for `w` independent queries. With an 8-bit fingerprint this is about 9% for 24 distinct scripts and 31% for 96. A wider fingerprint costs more bytes up front but can save enough inner requests to pay for itself. Price that trade using the observed conditional inner-hit rate, the size of each object and any grouping used for privacy.

Skipping a height requires confidence that the producer included every eligible script. A hash authenticates the bytes the producer chose. Use a locally constructed object or verify its construction against the accepted branch and authenticated prevouts before relying on a negative. On failure or unavailable data, scan the interval with basic filters. An interoperable Fuse profile also needs deterministic handling for tiny sets and failed builds. A request for an inner filter reveals a candidate height to its peer. Compare aligned group fetches, cover traffic or private retrieval at the same disclosure budget. [Filter extensions draft](../rfc/0002-filter-flavors.md)

### What the wallet traces support

The fixture covers mainnet heights 889,327–939,326 inclusive. The first two columns below reproduce the published Raspberry Pi 5 deserialization and matching times and the reduction in total filter-plus-block bytes. The last three count ranges that contain at least one genuine hit in the fixture. These are lower bounds on ranges opened, before false positives or authentication costs. Both partial boundary ranges count once. [Published benchmark](https://purszki.github.io/bitcoin_research_01/) · [Replay and inputs](../simulations/README.md)

| Wallet fixture | Pi 5, GCS → Fuse8→GCS | Filter + block bytes saved | 16-block ranges occupied | 64-block ranges occupied | 256-block ranges occupied |
| --- | ---: | ---: | ---: | ---: | ---: |
| Single script with four hits | — | — | 4 / 3,126 | 4 / 782 | 2 / 197 |
| Ordinary, 24 scripts | 14.55 → 1.18 s | 15.2% | 760 / 3,126 | 470 / 782 | 184 / 197 |
| Active Taproot, 96 scripts | 14.83 → 4.92 s | 0.75% | 2,267 / 3,126 | 749 / 782 | 197 / 197 |

The published prototype skipped 55 tiny blocks. Flat Fuse16 took 0.32 s and 1.01 s on the two multi-script profiles, respectively. Its higher false-positive rate can turn a cheap lookup into an expensive block fetch. The first P2P comparison for an ordinary wallet should include Fuse8→GCS and a 16-block range. The four-hit trace justifies testing a 256-block range. The active trace opens every 256-block range even with a perfect filter. Watch-set size influences false positives, while the distribution of actual hits determines how much history can be skipped. A fresh restore can start with a workload estimate and revise it as ranges are scanned.

For the ordinary and active fixtures, basic filters plus candidate blocks cost 2,544.3 and 11,561.6 MiB. The separate progressive model estimates 2,025.4 and 11,155.6 MiB. The private script-page model estimates 189.9 and 1,095.8 MiB under its 32 GiB database, page utilization, directory fan-out and per-event assumptions, with single-server query sizes. Full private restores still need measured costs for setup, misses, authentication, padding and bodies at archive scale. A clear follow-up fetch of a packed locator reveals the transaction to its body provider. Preserve private selection by returning bodies and evidence in the script pages or by reading them through a second PIR index. [Replay assumptions](../simulations/README.md) · [Private history RFC](../rfc/0001-private-history.md)

### Where SIMD fits

| Owner | Candidate implementation | Measurement needed |
| --- | --- | --- |
| Wallet | Batch independent scripts under one block key for SipHash. Keep a scalar path for small batches. Fuse table lookups and GCS decoding still contribute to scan time | Complete Go matcher on x86 and ARM64/NEON, warm and cold cache, phone energy and elapsed restore time |
| P2P index builder | Batch hashes of output and spent-prevout scripts under their shared block or range key. Serve the resulting immutable objects from cache | Time prevout reads, deduplication, sorting or Fuse construction and reorg rebuilds separately |
| PIR operator | Use the selected implementation’s vectorized database scan. The YPIR reference already targets AVX-512 | Measure small directory records and 64 KiB body pages separately, including response packing, memory bandwidth and p95 latency under concurrency |

A four-lane AVX2 experiment on a Xeon measured 0.93× scalar throughput at one script, 1.57× at four, 1.60× at 24 and 1.62× at 96. It hashes contiguous 34-byte scripts and includes lane packing. This is a hash-kernel measurement. SIMD changes local execution cost and leaves the wire bytes identical. The rescan must preserve per-height wallet callbacks, changes to the watch set and reorg handling across speculative batches or skipped downloads. [Benchmark code and reproduction](../simulations/README.md#batched-siphash) · [YPIR implementation](https://github.com/menonsamir/ypir)

The proposed Neutrino refactor binds a per-block decision to the verifier for its evidence. A flat filter or a per-block cascade can use that interface. A range spanning multiple calls still needs a planner to bind coverage to the active branch and current watch set, invalidate it on a reorg or watch update, and fall back per height. Capability negotiation and storage for those range objects are separate work. [Neutrino PR #456](https://github.com/lightninglabs/neutrino/pull/456) · [Current rescan architecture](wallet-recovery-architecture.md)

## Trust and state ownership

| Owner | State and decision |
| --- | --- |
| Wallet | Descriptor, derivation and gap policy, observed tips, accepted chainwork, verified roots, wallet transactions and rollback cursor |
| Full-node index builder | Canonical receive and spend extraction, archival page bytes, authenticated prevout lookup and deterministic construction |
| Prover | Attests the declared computation from a known starting state to public roots and block hash |
| PIR operator | Serves fixed records under the advertised snapshot and PIR suite. It sees timing, volume, network origin and any public partition selection |
| P2P peer | Serves public objects. Conditional refinement and block requests expose candidate heights |
| Gossip collector | Chooses and commits an announcement corpus. Its coverage determines what a Lightning registry can claim |

Each accepted snapshot names its network, block hash, coverage and version. A header-only recursive proof can compress verification of linkage, work, difficulty and time rules. Separate proofs establish the index against blocks and authenticated prevouts, or the wallet adopts an explicit root trust policy. A proof about one branch cannot establish global freshness or availability. The wallet compares independently observed tips and handles reorganizations.

## Deployment and costs

Start with the two-replica profile that the admission draft specifies, and move its reads to DPF keys with a batch code. A single-server profile suits a few lookups against a small table and is too expensive for an HD restore with padded lookahead. [Retrieval study](../wiki/retrieval-families.md) · [Admission draft](../rfc/archive-discovery.md)

Wallets can learn endpoints from configurable bootstrap catalogs, their own node or an out-of-band URL. Each endpoint advertises its snapshot ID, supported suites, record size and service limits. A directory signature authenticates the advertisement. The wallet independently checks the snapshot root. The two-server profile needs separate operators with a credible non-collusion assumption and identical database versions.

Price a P2P recovery as uncached filter bytes plus bytes in the union of candidate blocks. Price PIR as cold setup plus every physical directory and body read, both directions, with authentication, update traffic and padding. Add server CPU, memory bandwidth, snapshot rebuild time and mobile latency as separate measures. A slow uplink can decide the result even when total bytes fall.

## Experiments in order

1. Replay GCS, flat Fuse, Fuse8→GCS, progressive filters and range unions against the same watch sets. Record total authenticated bytes, candidate blocks, CPU and request leakage. Build a private history index over the same interval, including multiple events in one block, absent scripts, large witnesses and duplicate cross-script bodies. [Fixture replay](../simulations/README.md)
2. Compare small-record directory PIR and large-page body PIR at the same privacy budget. Report cold and returning clients and public partition leakage. The Go retrieval experiment covers the directory side on a synthetic table. [PIR candidates](../wiki/private-retrieval.md) · [Retrieval experiment](../experiments/retrieval/README.md)
3. Prove a header transition in the Go guest and measure receipt size, prover cycles, preprocessing and verification. The first receipt covers 16 headers across a retarget. Add fully checked prevout lookup and history construction as a separately measured statement. [Proofs](../wiki/proofs.md)
4. Replay a fork during discovery and during the wallet handoff. The wallet handoff reference covers a fork through the snapshot on fixture blocks, and a native channel registry runs against a pinned corpus. Test fully spent histories, absent keys and a payment just beyond a growing HD window on a live wallet. Then prove the open-channel statement in [RFC 0003](../rfc/0003-open-channels.md). [Wallet handoff](wallet-archive-handoff.md)
