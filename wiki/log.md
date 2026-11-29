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

Matched the 41-script restore across both schemes with a fixed body schedule. A native DuetORAM process recovered and independently verified all real and dummy responses. SkrrtPIR projections use four published batch configurations. SkrrtPIR's sparse tier beats the modeled progressive filter byte cost, while server time and support for dense histories remain open. [Comparison and receipts](../experiments/privatecompare/)

## [2026-11-27] lint | Documents, receipts and catalog

Entries through 2026-11-26 carry the Pacific calendar day of the work. Entries from this one on use UTC, as the receipts do.

Backfilled work that landed without a log line. Replica admission and snapshot rollover have a typed reference and a draft. Transaction bodies verify stripped inclusion or a whole witness block across four retrieval profiles. The wallet journal commits verified archive history and hands a block-hash cursor to the Neutrino rescan actor across a reorg. Native verifiers cover a UTXO transition and a corpus-scoped open-channel registry. An early-mainnet replay runs classic, staged, grouped and range filters on real blocks. [Admission](../rfc/archive-discovery.md) · [Bodies](../rfc/private-body-retrieval.md) · [Wallet handoff](../docs/wallet-archive-handoff.md) · [UTXO](../rfc/utxo-proof.md) · [Channels](../rfc/channel-root-profile.md) · [Filter replay](../experiments/filterreplay/README.md)

Corrections. The replacement manifest pin in the comparison README had lost three hex digits and now matches the receipt. The filter replay states that its range request is 28 bytes smaller than the draft `getcfrange`. The 262,144-byte filter bound is attributed to this profile and btcd. BIP157 sets none. The 16-block range bound is marked as belonging to profile version 0. The vector SipHash path is attributed to the Neutrino fork. Eight line anchors in the locator walkthrough point at their symbols again. The wallet architecture and README no longer describe the archive handoff, extractor, body and channel work as proposals. The YPIR large-record figures are in Table 5 of the paper. The earlier entry on the two-backend comparison now says that only SkrrtPIR's sparse tier undercuts the progressive filter model. The notebook's second cell still quotes a 223,343-byte header receipt and 2,792 headers. The measured values are 223,455 and 2,794. [Handoff](../docs/next.md)

The diagram workflow now renders all four documents that contain Mermaid. It had covered two.

Left open. The comparison pins, the full filter-replay table, the notebook and the SipHash microbenchmark have no CI gate. Several sources are cited by URL without a catalog ID, among them the btcd and Neutrino forks and the btcd bootstrap file.

## [2026-11-27] ingest | Retrieval families beyond the first PIR shortlist

Checked the existing private-retrieval entries against their sources and corrected the catalog. BTCPIR is a 2019 conference paper. Ethereum's prototype runs InsPIRe on a GPU and its download includes a per-block broadcast. Respire's offline figure is a per-client key upload. DuetORAM's model is one trusted client with a position map. Added sources for distributed point functions, batch codes, hint-based and authenticated retrieval, client-preprocessing schemes, Path ORAM, multi-client ORAM bounds, distributed ORAM, enclave-hosted ORAM and its attacks, leakage-abuse attacks on searchable encryption, password-check buckets, labeled PSI and deployed Bitcoin lookups. Each new entry records whether a primary table, an abstract or a secondary source was read. [Source catalog](../raw/sources.md) · [Scheme table](private-retrieval.md#schemes-and-evidence)

## [2026-11-27] experiment | Six retrieval families on one table, in Go

Implemented a distributed point function, a selector-folding Merkle read, a three-choice keyword table with a batch code, a SimplePIR-style single-server read, Path ORAM and a token-leak model, and ran one 41-script lookup through each against the clear answer. On 2^20 slots of 256 bytes the batched two-replica restore transfers 0.34 MB and takes 0.28 s of server time. The reference selectors transfer 32 MB, the hint-based single server 146 MB and a wallet-run ORAM 2.5 GB. A deterministic token index gave up every queried script that had history. The byte model matches the run exactly and projects 0.75 MB and about 140 core-seconds at 128 GiB. The earlier restore totals priced a layout. Ported the SkrrtPIR and DuetORAM accounting to Go with a test that reproduces all 533 fields of the checked-in comparison. [Study](retrieval-families.md) · [Experiment and receipt](../experiments/retrieval/README.md) · [Go port](../experiments/privatecompare/doc.go)

## [2026-11-27] query | Which retrieval system is best, and for which wallet

Filed the scaling of each system against rescan length, watch-set size and usage, with the rescan length at which each retrieval profile equals a filter download. The batched two-replica read passes filters after six hours at 41 scripts and 5.5 days at 1,001. A stateless single server passes them after 16 days to 7.4 years depending on read size and watch set. Recorded why the batched read sits near a floor for its assumptions and which changed assumptions would pass it. [Scaling and break-even](retrieval-families.md#how-each-cost-scales) · [Past this design point](retrieval-families.md#past-this-design-point)

## [2026-11-27] experiment | Membership first

Read a two-byte tag table before the keyword table, with a fixed eight second-tier reads, through unbatched DPF, batched DPF and the hint-based single server on 2^20 slots. Every variant matches the clear lookup and sends the same traffic with and without history. Server time falls from 11.4 s to 0.87 s for unbatched DPF and from 85.8 s to 7.8 s for the single server. The batched restore goes from 0.25 s to 0.30 s and from 342 kB to 207 kB. This corrects the study, which had expected the split to shrink the batched scan. [Membership first](../experiments/retrieval/README.md#membership-first) · [Receipt](../experiments/retrieval/membership-receipt.json)

## [2026-11-27] experiment | Filter floor on a real modern epoch

Fetched 2,016 consecutive mainnet blocks with their spent outputs and rebuilt 10,080 filters equal to the source's bytes. Counted elements by script class and role, the shrinkage of unions from one block to the whole epoch, and real filter sizes at eight precisions. Priced strict, staged, flavored and range designs with precisions tuned on the first week and scored on the second, and replayed each against real filters with no missed block. BIP158 is within 23% of the floor for one public filter per block. A taproot-only filter is 11% of it. The modeled 80% union share for 16 blocks held at 80.7%. The assumed 4,000 distinct scripts per block per epoch measured 2,962. [Experiment](../experiments/filterfloor/README.md) · [Filters](filters.md#measured-floor-on-modern-blocks)

## [2026-11-27] experiment | Header epoch probe and the proof wave brief

Read go-zkvm at `b301a319944e`, which adds SHA-256, 256-bit field and secp256k1 packages on the RISC Zero accelerators, and brought its toolchain up in a container from release archives. Wrote a Go statement for one run of headers at a single compact target with a Merkle root over the block hashes, tested natively on mainnet epoch 484, and ran it as a guest in the executor: 1,566 cycles per header, 994 per tree node and 5,346,254 in total. Nothing was proved, and the statement leaves out the retarget, median time past and chainwork. Filed what a recursive receipt replaces for a light client, the journal a header step and a filter step would carry, a hashing model for filter derivation built from per-block counts on the same epoch, and ten ordered steps for a machine with a GPU. [Probe](../experiments/chainproof/README.md) · [Brief](../docs/proof-wave.md)

Left open. The 16-header guest's cycle counts on the old and new hash paths, the accelerator self-test figures and the per-block hashing counts came from session runs with no checked-in command. The brief marks them and names the step that replaces each. Two literature checks, on Bitcoin chain proofs and on current proof systems, were started and stopped before they reported. The RISC Zero fork's `metal` feature enables nothing beyond `prove`, so the GPU backend on an Apple machine is unconfirmed.

## [2026-11-27] experiment | Epoch proof on a CPU and the missing Metal prover

Rebuilt the pinned toolchain on an Apple M4 Max from the macOS arm64 release archives and reproduced the epoch probe: every cycle field matches, and the guest binary is 8 bytes longer than the Linux build, so the image ID depends on the build host. Proved the guest as one succinct receipt through go-zkvm's host library in 430.5 seconds, 12,455 user cycles per second, and verified it in a fresh process with each journal field and the image ID altered in turn. Read the prover selection at the pinned RISC Zero fork and sampled the I/O registry during the run: 3.1.0 proves on the CPU on Apple Silicon, its Metal branches are commented out, and upstream retired the 5.0 line that had re-enabled them. Cataloged the release notes, the open upstream report and a third-party hybrid Metal patch whose 1.7 times figure was read and not reproduced. Corrected the probe README, which said only the TinyGo line differs across platforms. [Probe and receipts](../experiments/chainproof/README.md) · [GPU routes](../docs/proof-wave.md#the-gpu-on-an-apple-laptop)

## [2026-11-27] experiment | Hybrid Metal lane and a corrected GPU check

Added a segment prover to the RISC Zero fork on branch `metal-hybrid-v3.1.0` that runs transforms, Merkle hashing and FRI on the GPU through the generic Metal layer and keeps witness generation, accumulation and the check polynomial on the CPU prover's C++ kernels over the same buffers. The epoch guest proves in 247.7 seconds against 430.5 on the CPU, 1.74 times the rate, and the CPU-only library built from the pin verifies the receipt in a fresh process. The same library forced onto the CPU takes 427.7 seconds. The generic layer's 18 comparison tests and the circuit crate's 53 prover tests pass. Correction: the earlier entry's registry sampling matched the wrong field and could not have detected a GPU client, so the statement that the CPU proof opened none rested on whole-machine utilization and the absence of Metal symbols alone. The forced-CPU run repeats the check by process ID and finds none in 203 samples. [Probe and receipts](../experiments/chainproof/README.md#proved-on-a-hybrid-metal-lane) · [GPU routes](../docs/proof-wave.md#the-gpu-on-an-apple-laptop)

## [2026-11-28] experiment | Check polynomial on Metal, and a throttled laptop

Timed the phases of the hybrid proof: the check polynomial takes 25.1 to 27.6 seconds per 2^20 segment on the CPU, 155 of 246 seconds, and witness generation and accumulation under a second. Translated the generated CUDA sources for that step into one Metal kernel in the fork's build script and compiled it at run time, since the machine has no Xcode Metal toolchain. The kernel equals the CPU kernel on random inputs and runs the step in 13.2 seconds against 25.9. As one kernel it took about 20 minutes to compile the first time and is cached by the system afterwards. A Montgomery product from 32-bit high multiplies was slower and was dropped. The whole proof on this lane took 267.3 seconds, slower than the hybrid lane's 247.7, but the laptop was throttled: the Metal step slowed from 13.6 to 29.4 seconds within one proof, both kernels then ran 1.4 to 2 times slower, the thermal state read "fair" and the charger was 60 W. The comparison is left open until both lanes run back to back on a cool machine. The stock verifier accepts the receipt. [Probe README](../experiments/chainproof/README.md#check-polynomial-on-metal) · [GPU routes](../docs/proof-wave.md#the-gpu-on-an-apple-laptop)

## [2026-11-29] experiment | Metal lanes back to back, and the 16-header guest on the accelerator

Ran `prove.sh` six times on the M4 Max, alternating the full Metal and hybrid libraries and waiting for thermal state "nominal" before each. Full Metal took 205.7, 243.8 and 254.1 seconds and hybrid 255.1, 261.4 and 253.5, so moving the check polynomial to the GPU bought between 24% and nothing, and the first run of the session was the only one near the step-level projection of 171 seconds. The machine was on a 61 W adapter in the automatic power mode. Every receipt verifies with the CPU-only library built from the pin, and the six measurements are checked in under `experiments/chainproof/backtoback`. Power and GPU frequency were not sampled, so the cause of the slowdown is inferred from the earlier per-phase run and is not measured. Installed the Xcode Metal toolchain, 27B47, which the runtime-compiled kernel does not need. An independent read of both fork commits and these documents found no fault on the measured paths. It did find that the library behind the 247.7-second hybrid receipt was built from the working tree 13 seconds before that tree was committed, that the builds took the generic Metal kernels from RISC Zero's August 2025 kernel cache, and that the first write-up blamed throttling for a slowdown only the full Metal lane showed. The README now states all three, and the forced-CPU measurement is checked in.

Moved the 16-header guest to `accel/sha256` at go-zkvm `b301a319944e`, step 3 of the brief. The journal is unchanged, the six invalid witnesses halt and the seven altered claims and the alternate image are rejected. The host counts 92,614 user cycles in one segment against 162,751 in three for the earlier receipt. It proves in 10.9 seconds on the CPU with the library built from the pin and in 7.4 seconds on the full Metal lane. The earlier receipt stays checked in and still verifies under its own image ID. `run.sh` now takes the RISC Zero checkout and the device, and the host writes the measurement file.
