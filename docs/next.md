# Current handoff

The baseline is `b232a5f` on `main`, which holds PRs #14 through #24. Later
commits on `main` add the retrieval study, the documentation audit, the
membership-first read, the filter floor, the header epoch probe and its CPU
proof, all recorded on 2026-11-27. Commits through `a88bdc3` add two Metal
proving lanes, the accelerated 16-header guest and the full header step,
recorded through 2026-11-29. A new
contributor can reproduce the historical wallet lookup, compare its bandwidth
with filters, run one wallet through six private-retrieval families in Go, or
verify a real Bitcoin header-work receipt.
[Extraction PR](https://github.com/Roasbeef/fermion/pull/17) ·
[Workload PR](https://github.com/Roasbeef/fermion/pull/18) ·
[Header proof PR](https://github.com/Roasbeef/fermion/pull/19) ·
[Retrieval study](../wiki/retrieval-families.md) ·
[Milestones and gates](issue-plan.md)

## Pick up here: the proof wave

The next work is proving. It moved to an Apple M4 Max, where the first
finding is that RISC Zero 3.1.0 has no Metal prover. Two Metal lanes added
to the fork prove the epoch guest at 1.65 to 2.09 times the CPU rate across
seven runs. The question
is whether a recursive receipt can replace the two header chains a light
client downloads. They are 78.2 MB of block headers and 31.3 MB of filter
headers at height 977,759, which is more than a year of taproot created-only
filters and about 150 times the projected two-replica restore.

- **Block headers: yes, and cheaply.** One epoch of 2,016 modern headers
  costs a Go guest 5.35 million cycles on the reduced statement and 5.90
  million under the full header rules, with go-zkvm's SHA-256 accelerator,
  measured in the executor. The whole chain projects to 2.9 billion cycles. The client keeps tip selection among peers, a short raw
  tail, a Merkle path per header it needs and its own clock check.
- **Filter headers: yes, at about ten thousand times the work per block.**
  Deriving a basic filter is modeled at 40 million cycles of hashing per
  block. It would also give every filter kind the commitment it lacks.
- **One epoch of the reduced statement is proved, on a CPU.** The probe
  guest proves as a 223,383-byte succinct receipt in 430.5 seconds, 12,455
  user cycles per second. It does not check the retarget, median time past
  or chainwork. At that rate the chain projects to about 58 hours before
  recursion and a basic-filter derivation to about 55 minutes per block.
- **A hybrid Metal lane in the RISC Zero fork proves the same guest in
  247.7 seconds.** That is 21,651 user cycles per second, 1.74 times the
  CPU, and the unmodified verifier accepts its receipt. Three later runs
  took 253.5 to 261.4 seconds. The GPU does the
  generic STARK work and the CPU still runs the circuit kernels, which is
  most of the remaining time. The branch `metal-hybrid-v3.1.0` is published
  at `Roasbeef/risc0`.
  [Hybrid receipt](../experiments/chainproof/proof-metal-hybrid.json) ·
  [GPU routes](proof-wave.md#the-gpu-on-an-apple-laptop)
- **Metal constraint evaluation is built, and its whole-proof gain is not
  stable on this laptop.** The translated `eval_check` kernel matches the
  CPU kernel and runs the step in 13.2 seconds against 25.9. Three whole
  proofs took 205.7, 243.8 and 254.1 seconds, alternated with hybrid runs
  of 255.1, 261.4 and 253.5 seconds. The first is 2.09 times the CPU proof
  and the last equals the hybrid lane. The step-level projection was 171
  seconds. The machine was on a 61 W adapter in the automatic power mode.
  [Runs](../experiments/chainproof/README.md#both-lanes-back-to-back)
- **The 16-header guest now uses the accelerator package.** At go-zkvm
  `b301a319944e` it commits the same journal in 92,614 user cycles and one
  segment, against 162,751 and three. It proves in 10.9 seconds on the
  M4 Max CPU. Both receipts are checked in and verify with the unmodified
  library. [Measurement](../experiments/headerproof/measurement-accel.json)
- **The full header step is written and accepts the whole chain natively.**
  It adds the retarget, median time past and 256-bit chainwork to the
  probe statement and keeps one commitment over every block hash. Run from
  genesis it accepts all 977,759 later headers, and its chainwork equals
  the values Bitcoin Core 28.0, 29.0 and 30.0 publish at three heights. A
  Go guest runs it over epoch 484 in 5.90 million cycles, 14% more than the
  reduced run's hashing and commitment, so the chain projects to 2.9
  billion. It is not proved and does not verify a previous receipt yet.
  [Step](../experiments/chainproof/README.md#the-full-header-step) ·
  [Chain receipt](../experiments/chainproof/chain.json)

The brief has the statements to build, ten ordered steps with acceptance
checks, the toolchain commands that worked on Linux and macOS, and the
session measurements that still need a checked-in command. Steps 1 to 4
are done. [Proof wave brief](proof-wave.md) ·
[Probe and receipt](../experiments/chainproof/README.md)

### Next: step 5, compose two epochs

The goal is a succinct receipt whose journal names height 977,759 and starts
from the state at the end of epoch 482. It needs four pieces that do not
exist yet. The first three points below are my reading of the code and of
go-zkvm's [composition notes](https://github.com/Roasbeef/go-zkvm/blob/b301a319944e48a6498f8f84ddf680a6f4b23a1f/docs/recursion-composition.md),
not something a run has confirmed.

1. **Epoch 484 has to start from epoch 483's end state.** The anchor-built
   state the tests use has an empty commitment and a zero largest timestamp,
   so its digest differs from the digest of a state that epoch 483 ended at.
   A receipt for epoch 484 proved from that anchor cannot be composed. Prove
   epoch 483 from the anchor at height 973,727, then epoch 484 from the end
   state of the first.
2. **The step image ID has to enter as data.** A guest cannot hold its own
   image ID, since the ID is a hash of the binary. The journal should carry
   the ID the step verified against, the first step needs a way to say it
   has no predecessor, and the final verifier should compare that field with
   the ID in the receipt. Settle this before writing the guest.
3. **Composition goes through assumptions.** The guest calls
   `zkvm.Verify(imageID, journal)` and the host passes the predecessor's
   succinct receipt in `host.ProveRequest.Assumptions`. The pinned library
   has the field, so no host change is expected. Resolving the assumption
   runs in the recursion prover, which is CPU-only on this laptop.
4. **Fixtures and a prove script.** `chain -fixtures` writes only the epoch
   484 context, the retarget records and the first twelve headers. It needs
   the eleven context headers ending at 973,727, the chainwork there and the
   first timestamp of epoch 482, with a test that reads them. `prove.sh` is
   written for the reduced epoch guest, so the step guest needs its own
   script, receipts and checked-in measurement.

*Acceptance:* a succinct receipt for epochs 483 and 484 that verifies in a
fresh process against its image ID with development mode off, a journal
that names height 977,759 and the epoch 482 starting digest, and a receipt
the size of the earlier ones (223 kB class). *Failure cases:* a predecessor
receipt for another image, a predecessor whose end digest differs from the
start digest, and a missing predecessor on a step that claims one. Record
the added recursion time. At the measured rates a 6 million cycle step is a
projected 8 minutes on the CPU and 5 on the hybrid lane, per epoch.

Before planning a long proof on the full Metal lane, sample power and GPU
frequency during a run under the full-size charger and the high power mode.
Two questions are open for the user: whether an NVIDIA machine is reachable
for a measured CUDA row, and whether they can run `sudo powermetrics` during
a full Metal proof to explain why that lane slowed from 205.7 to 254.1
seconds.

Left open on purpose: `origin/ccr-4ec326b5-9lkz6z` still holds
cloud-authored commits with the old authorship, and commit `5a8ed0c`'s
message repeats a GPU-client claim that the docs correct. The fork's generic
Metal `dispatch` does not check command buffer status, which is upstream
code. Precompiling the Metal constraint kernel with `metal-tt` would remove
its 20 minute first run and has not been tried. Published CUDA rates and
Boundless prices from the 2026-11-29 lookup are not yet in the source
catalog.

## What works

| Path | Runnable result | Remaining trust or cost |
| --- | --- | --- |
| Historical extraction | Replay btcd mainnet blocks 0–168, build 169–171, then recover the height-9 script's spend and 40 BTC change at height 170 through PIR. [Fixture and pins](../extract/README.md) · [Wallet test](../cmd/fermion-pir/mainnet_test.go) | The caller authenticates chain selection and predecessor state. The bounded extractor documents its script and historical BIP30 limits. |
| Private lookups | Compare single-server YPIR, two-server XOR and BIP157 for five absent scripts and a reused script with 64 matching transactions. Replay two table sizes and a snapshot replacement. [Workloads and measurements](../experiments/ypir/README.md) · [Per-read evidence](../experiments/ypir/wallet-rounds.csv) | Archive clients need an independent manifest pin. XOR requires separate share visibility at the two operators. A clear follow-up discloses the requested transaction. |
| Retrieval families | Run a 41-script lookup through clear, XOR-selector, DPF, batched DPF, hint-based single-server and Path ORAM backends on one committed table, each checked against the clear answer. Reproduce the SkrrtPIR and DuetORAM accounting in Go. [Experiment and receipt](../experiments/retrieval/README.md) · [Go port](../experiments/privatecompare/doc.go) | A 256 MiB synthetic table in one process on one machine. Archive-scale rows are projections from single-core rates. The primitives are unreviewed measurement artifacts. |
| Rollover and wallet recovery | Admission binds replicas, control and expiration to the pinned archive. The wallet reference verifies both derivation branches, commits a block-hash cursor and runs Neutrino from its successor. [Admission RFC](../rfc/archive-discovery.md) · [Wallet handoff](wallet-archive-handoff.md) | A live wallet supplies descriptors, durable storage and an active-chain source. The test drives the real rescan actor on a fixture chain. |
| Transaction bodies | Compare a direct lookup with two fixed-shape XOR layouts. Verify stripped inclusion or check the entire block and witness commitment. [Body retrieval profiles](../rfc/private-body-retrieval.md) | Compact inclusion uses an independently trusted tree width. The clear body add-on in the YPIR comparison is a computed payload lower bound. |
| Header work | An accelerated Go zkVM guest verifies mainnet headers 32,256–32,271 across a retarget. Two 223,455-byte succinct receipts are checked in, one per guest build, and each includes the 140-byte public journal. The newer guest runs in 92,614 user cycles and proves in 10.9 seconds on an M4 Max CPU. [Xeon proof](../experiments/headerproof/measurement.json) · [M4 Max proof](../experiments/headerproof/measurement-accel.json) · [Independent verification](../experiments/headerproof/README.md) | The verifier pins anchor, work and time context. A fresh verifier took 22 ms on the measured Xeon and 10.7 ms on the M4 Max. Recursion across intervals, phone performance and index construction remain open. |
| Header epoch probe | A Go guest hashes, links and target-checks mainnet epoch 484 and commits a Merkle root over its block hashes. The executor run counts cycles, and a succinct receipt for the same guest verifies in a fresh process. [Probe and receipts](../experiments/chainproof/README.md) | The receipts are for a reduced statement with no retarget, median time past or chainwork. Proved on one laptop, on its CPU and on two Metal lanes. No composition. |
| Full header step | Native Go applies mainnet's header rules to a 128-byte state plus commitment peaks. From genesis it accepts every header to height 977,759 in 0.35 seconds and matches Bitcoin Core's published chainwork at three heights. A guest build runs epoch 484 in 5.90 million cycles. [Step and receipts](../experiments/chainproof/README.md#the-full-header-step) | Not proved. No check of the header version floors. The starting state is a witness until a step verifies the receipt before it. One source for the header files. |
| UTXO and Lightning | Verify a height-9 output before and after its spend, then exercise signed open, closed and omitted channel announcements against a pinned corpus and funding state. [UTXO profile](../rfc/utxo-proof.md) · [Channel profile](../rfc/channel-root-profile.md) | These native verifiers need an authenticated checkpoint and corpus. A succinct proof of construction and broader gossip coverage remain open. |
| Modern P2P filter floor | Rebuild every basic and type-restricted filter of mainnet epoch 484 from raw blocks, equal to block-dn's bytes, and price strict, staged, flavored and range designs on a held-out week. [Experiment and receipt](../experiments/filterfloor/README.md) | One epoch and synthetic wallets. Tuned and flavored filters have no commitment chain. No peer protocol ran. |
| Historical P2P filters | Replay classic filters, staged requests, grouped requests and range refinement on windows of up to 8,192 early mainnet blocks, after replaying 14,132 for prevouts. [Replay and break-even table](../experiments/filterreplay/README.md) · [Peer architecture](progressive-runtime-architecture.md) | Occupancy changes the result. The selective and range figures state their partial-negative and projection trust assumptions. Modern traces and physical arm64 measurements are outstanding. |

## Bandwidth decision

Keep BIP157 as the wallet fallback and XOR as the Go archive reference.
Keep YPIR behind the experimental row-read boundary. On the 4,096-row
class of the synthetic fixture the following totals include upload and download.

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

The larger wallet study reproduces the small-fixture traffic and evaluates 2,900 cold restores, six height traces and 72 controlled reuse cases. At one year and 0.1% dispersed hits, one publicly selected shard per script gives modeled break-evens of 643 watched scripts for XOR and three for YPIR against BIP157. At 41 scripts, querying every shard increases XOR from 78 MB to 389 GB. Replacing that assumption requires an authenticated routing layout, measurements with private body retrieval and a policy for overflowing hot scripts. [Wallet-scale results and assumptions](../simulations/walletscale/)

The matched DuetORAM and SkrrtPIR study includes fixed private body retrieval. DuetORAM recovered 64 authenticated bodies in a compact native tree. SkrrtPIR projects to 492 MB for the two-page tier and 1,009 MB for eleven pages when verifying final directory boundaries. DuetORAM's 1,018 MB is a lower bound for a single-client model that a cold wallet cannot use. [Backend comparison](../experiments/privatecompare/)

## Retrieval recommendation

The restore totals above price one layout: epoch shards, a sorted directory searched in eleven probes and a full-length selector per read. They are not the cost of private retrieval. With three hashed candidate slots per script, a distributed point function key per read and a batch code, the same 41-script wallet measured as follows on 2^20 slots of 256 bytes. [Experiment](../experiments/retrieval/README.md)

| Backend | Client transfer, cold | Server time, one core | What a cold wallet must also do |
| --- | ---: | ---: | --- |
| XOR selectors, the current reference | 32.5 MB | 12.5 s | — |
| DPF keys | 0.28 MB | 12.9 s | — |
| DPF keys with a batch code | **0.34 MB** | **0.28 s** | Fetch 5,920 B of public bucket roots |
| Hint-based single server | 146 MB | 83 s | Download a 117.5 MB hint |
| Path ORAM with the wallet as client | 2.5 GB | negligible | Download the table and upload a tree 8.5 times its size |

Projected to a 128 GiB table, the batched two-replica restore is 0.75 MB for 41 scripts and 16.1 MB for 1,001, at about 140 core-seconds either way. A one-year BIP157 scan is 1,155 MB. The study recommends the following. None of it has been adopted in an RFC yet.

- Keep BIP157 for following the tip and as the fallback.
- Move the two-replica reference from full-length selectors to DPF keys with a batch code and hashed slots. Its remaining costs are a second independent operator and about three table copies in memory per replica.
- Treat single-server retrieval as a tool for a few lookups on a small table. Published stateless reads cost 0.4 to 2.5 MiB each, and padding charges every unused lookahead script a full read.
- Drop wallet-held ORAM, searchable-encryption tokens and PSI as candidates. An enclave that holds ORAM state is a separate trust tier.
- Reading a two-byte tag table first is worth adopting for transfer, which fell 39% in the 41-script run and is projected to halve at 1,001. It does not reduce the batched scan. It cuts server time about tenfold for designs that scan per read. [Membership first](../experiments/retrieval/README.md#membership-first)
- None of this supplies completeness of the index. That stays with the construction proof.

[Which families fit, and the sources](../wiki/retrieval-families.md)

## Next executable gates

1. Build the hashed directory from the block-derived archive and serve it
   through DPF keys and a batch code behind the admission and wallet
   references. Record events per script, slot overflow and the page budget.
   Run the batched read across cores at 16 GiB or more.
   [Retrieval experiment](../experiments/retrieval/README.md#limits) · [Bodies #8](https://github.com/Roasbeef/fermion/issues/8)
2. Connect the body and wallet references to a live wallet descriptor and
   store, extend receive and change lookahead after an on-chain hit, and
   exercise a private body layout on block-derived history. [Bodies #8](https://github.com/Roasbeef/fermion/issues/8) · [Wallet #9](https://github.com/Roasbeef/fermion/issues/9)
3. Run the proof wave from its step 5: compose two epochs, prove
   the chain, then count and prove filter derivation on real blocks. Bind
   a separate extraction claim to the header commitment afterwards.
   Measure the folding alternative on the same workload and take the UTXO
   verifier to a physical phone. [Brief](proof-wave.md#steps) · [Proofs #10](https://github.com/Roasbeef/fermion/issues/10) · [UTXO #11](https://github.com/Roasbeef/fermion/issues/11)
4. Prove construction of the announced open-channel root against a named
   corpus and tip. Retain the funding spentness check as a separate query.
   [Lightning #12](https://github.com/Roasbeef/fermion/issues/12)
5. Specify a commitment for type-restricted and tuned filters, since a
   taproot-only filter is 11% of the basic filter on a real epoch and has
   no header chain. A derivation proof with one root per filter kind is
   the candidate the proof wave prices. Repeat the floor measurement on a second epoch with
   wallet traces that carry scripts.
   [Filter floor](../experiments/filterfloor/README.md#limits)
6. Extend the P2P replay to recent, denser mainnet blocks, count bytes for
   authenticating early negatives, and measure scalar and SIMD work on x86
   and physical arm64. [Filter validation #13](https://github.com/Roasbeef/fermion/issues/13)

The [execution guide](execution.md) defines the evidence to record after
each wave. The [research wiki](../wiki/index.md) and [decision register](../wiki/experiments.md)
link the underlying papers and earlier experiments.
