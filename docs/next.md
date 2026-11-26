# Current handoff

The pinned block extractor and matched PIR workload benchmark are complete.
A new contributor can reproduce the historical wallet lookup, compare its
bandwidth with filters, or verify a real Bitcoin header-work receipt.
[Extraction PR](https://github.com/Roasbeef/fermion/pull/17) ·
[Workload PR](https://github.com/Roasbeef/fermion/pull/18) ·
[Header proof PR](https://github.com/Roasbeef/fermion/pull/19) ·
[Milestones and gates](issue-plan.md)

## What works

| Path | Runnable result | Remaining trust or cost |
| --- | --- | --- |
| Historical extraction | Replay btcd mainnet blocks 0–168, build 169–171, then recover the height-9 script's spend and 40 BTC change at height 170 through PIR. [Fixture and pins](../extract/README.md) · [Wallet test](../cmd/fermion-pir/mainnet_test.go) | The caller authenticates chain selection and predecessor state. The bounded extractor documents its script and historical BIP30 limits. |
| Private lookups | Compare single-server YPIR, two-server XOR and BIP157 for five absent scripts and a reused script with 64 matching transactions. Replay two table sizes and a snapshot replacement. [Workloads and measurements](../experiments/ypir/README.md) · [Per-read evidence](../experiments/ypir/wallet-rounds.csv) | Archive clients need an independent manifest pin. XOR requires separate share visibility at the two operators. A clear follow-up discloses the requested transaction. |
| Rollover and wallet recovery | Admission binds replicas, control and expiration to the pinned archive. The wallet reference verifies both derivation branches, commits a block-hash cursor and runs Neutrino from its successor. [Admission RFC](../rfc/archive-discovery.md) · [Wallet handoff](wallet-archive-handoff.md) | A live wallet supplies descriptors, durable storage and an active-chain source. The test drives the real rescan actor on a fixture chain. |
| Transaction bodies | Compare a direct lookup with two fixed-shape XOR layouts. Verify stripped inclusion or check the entire block and witness commitment. [Body retrieval profiles](../rfc/private-body-retrieval.md) | Compact inclusion uses an independently trusted tree width. The measured clear body add-on in the YPIR comparison is a payload lower bound. |
| Header work | An accelerated Go zkVM guest verifies mainnet headers 32,256–32,271 across a retarget. The checked-in 223,455-byte succinct receipt includes a 140-byte public journal. [Measured proof](../experiments/headerproof/measurement.json) · [Independent verification](../experiments/headerproof/README.md) | The verifier pins anchor, work and time context. A fresh verifier took 22 ms on the measured Xeon. Recursion across intervals, phone performance and index construction remain open. |
| UTXO and Lightning | Verify a height-9 output before and after its spend, then exercise signed open, closed and omitted channel announcements against a pinned corpus and funding state. [UTXO profile](../rfc/utxo-proof.md) · [Channel profile](../rfc/channel-root-profile.md) | These native verifiers need an authenticated checkpoint and corpus. A succinct proof of construction and broader gossip coverage remain open. |
| Historical P2P filters | Replay classic filters, staged requests, grouped requests and range refinement on up to 14,132 early mainnet blocks. [Replay and break-even table](../experiments/filterreplay/README.md) · [Peer architecture](progressive-runtime-architecture.md) | Occupancy changes the result. The selective and range figures state their partial-negative and projection trust assumptions. Modern traces and physical arm64 measurements are outstanding. |

## Bandwidth decision

Keep BIP157 as the wallet fallback and XOR as the Go archive reference.
Keep YPIR behind the experimental row-read boundary. On the 4,096-row
synthetic fixture the following totals include upload and download.

| Wallet workload | BIP157 including matched blocks | Two-server XOR locators | YPIR locators |
| --- | ---: | ---: | ---: |
| Five absent scripts | 11,552 B | 344,080 B | 56,545,280 B |
| One reused script | 184,992 B | 68,816 B | 11,309,056 B |

Adding the 64 clear body requests and their payloads costs at least 16,000 B
on the larger fixture and exposes the selected locators to the body service.
YPIR's upload dominates both queries here. This replay covers a short interval
of small blocks. A longer historical workload needs an explicit archive size,
script distribution, body policy and setup schedule. [Matched baseline](../experiments/comparison/README.md) ·
[YPIR receipt](../experiments/ypir/wallet-receipt.json)

The larger wallet study reproduces the small-fixture traffic and evaluates 2,900 cold restores, six height traces and 72 controlled reuse cases. At one year and 0.1% dispersed hits, one publicly selected shard per script gives break-evens of 643 watched scripts for XOR and three for YPIR against BIP157. At 41 scripts, querying every shard increases XOR from 78 MB to 389 GB. Replacing that assumption requires an authenticated routing layout, measurements with private body retrieval and a policy for overflowing hot scripts. [Wallet-scale results and assumptions](../simulations/walletscale/)

The matched DuetORAM and SkrrtPIR study now includes fixed private body retrieval. DuetORAM recovered 64 authenticated bodies in a compact native tree. SkrrtPIR projects to 492 MB for the two-page tier and 1,009 MB for eleven pages when verifying final directory boundaries. Native server throughput on the larger databases remains the deciding measurement. [Backend comparison](../experiments/privatecompare/)

## Next executable gates

1. Connect the body and wallet references to a live wallet descriptor and
   store, extend receive and change lookahead after an on-chain hit, and
   exercise a private body layout on block-derived history. [Bodies #8](https://github.com/Roasbeef/fermion/issues/8) · [Wallet #9](https://github.com/Roasbeef/fermion/issues/9)
2. Compose adjacent header intervals and bind a separate extraction claim
   to the header commitment and authenticated UTXOs. Measure setup, prover
   and verifier on the same workload for the folding alternative. Take
   the UTXO verifier to a physical phone. [Proofs #10](https://github.com/Roasbeef/fermion/issues/10) · [UTXO #11](https://github.com/Roasbeef/fermion/issues/11)
3. Prove construction of the announced open-channel root against a named
   corpus and tip. Retain the funding spentness check as a separate query.
   [Lightning #12](https://github.com/Roasbeef/fermion/issues/12)
4. Extend the P2P replay to recent, denser mainnet blocks, count bytes for
   authenticating early negatives, and measure scalar and SIMD work on x86
   and physical arm64. [Filter validation #13](https://github.com/Roasbeef/fermion/issues/13)

The [execution guide](execution.md) defines the evidence to record after
each wave. The [research wiki](../wiki/index.md) and [decision register](../wiki/experiments.md)
link the underlying papers and earlier experiments.
