# Research log

## [2026-11-25] ingest | Wallet recovery and filter research

Cataloged primary filter, PIR, UTXO, proof and Lightning material. Imported the six-wallet replay and its fixture. The notebook's range statistic counts touched height-aligned tiles, including partial boundary tiles with equal weight. Updated the interpretation in the repository copy.

## [2026-11-25] synthesis | Protocol boundaries

Created drafts for authenticated private history, optional P2P representations and open announced-channel proofs. Separated the deployed Neutrino handoff from proposed index construction. Recorded open commitments, privacy budgets and interoperability vectors in the drafts. [Index](index.md)

## [2026-11-25] query | Combined filters and SIMD

Added the published same-block Fuse/GCS comparison alongside the range union experiment, and recorded a reproducible four-lane SipHash benchmark. Corrected the replay implementation: it had weighted each edge range by its observed blocks despite the equal-range definition in the text. Progressive transfer accounting still charges the actual covered blocks. [Filter analysis](filters.md#two-ways-to-combine-filters) · [Replay and microbenchmark](../simulations/README.md)

## [2026-11-25] synthesis | P2P and private recovery by access pattern

Integrated the range occupancy counts, published per-block cascade results and local SIMD measurements into the system design. The comparison identifies which evidence supports a wallet skipping a height, where private body reads matter and which costs still need an implementation measurement. [System design](../docs/system-design.md#choosing-a-filter-for-historical-recovery)

## [2026-11-25] experiment | Staged peer recovery

Specified four stages, grouped queries of up to 16 blocks, and a separate raw-script range union. Added a simnet peer harness and scoped formal models. The 1,024-block experiment counts catalog acquisition and Bitcoin v1 framing. Its large-watch-set case favors BIP157. [Protocol](../bips/progressive-basic-filters.md) · [Simulation](../simulations/progressive/README.md)

## [2026-11-25] experiment | Authenticated private locator lookup

The reference client reads directory boundaries, event pages and their authentication paths through two replicas under an independently pinned snapshot. The bounded fixture exercises a history, an absence proof and a corrupt proof. A separate pinned single-server YPIR+SP run recovered one complete directory row and verified its proof in Go. [Experiment and receipt](../experiments/ypir/)

The execution guide now keeps runnable evidence in the handoff and open acceptance criteria on the issue tracker. [Private retrieval](private-retrieval.md) · [Handoff](../docs/next.md) · [Milestones](../docs/issue-plan.md)

## [2026-11-25] experiment | Matched wallet recovery and a verified header retarget

The mainnet block-170 lookup recovers both sides of a historical wallet transaction. A separate matched 64-block workload compares complete YPIR and XOR locator discovery with BIP157 using actual filter messages. The first Go zkVM receipt proves 16 anchored headers across a difficulty change and includes a reproducible independent verifier. The handoff records the open wallet, proof, Lightning and peer gates. [Archive fixture](../extract/README.md) · [Workload receipt](../experiments/ypir/wallet-receipt.json) · [Header receipt](../experiments/headerproof/measurement.json) · [Current handoff](../docs/next.md)

## [2026-11-25] experiment | Wallet scale and shard disclosure

The cold restore sweep spans four ages and up to 2,024 watched scripts. It reproduces the eight measured locator cases, reuses six 50,000-block match traces and tests reuse at fixed heights and transaction counts. The main uncertainty moves from the single-row benchmark to physical routing, heavy-script overflow and private body delivery. [Results and reproducible inputs](../simulations/walletscale/) · [Private retrieval](private-retrieval.md)

## [2026-11-26] experiment | Two backends for a private wallet restore

Matched the 41-script restore across both schemes with a fixed body schedule. A native DuetORAM process recovered and independently verified all real and dummy responses. SkrrtPIR projections use four published batch configurations. The sparse tier beats the modeled progressive filter byte cost, while server time and support for dense histories remain open. [Comparison and receipts](../experiments/privatecompare/)
