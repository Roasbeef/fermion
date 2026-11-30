# Current handoff

The baseline is `b232a5f` on `main`, which holds PRs #14 through #24. Later
commits on `main` add the retrieval study, the documentation audit, the
membership-first read, the filter floor, the header epoch probe and its CPU
proof, all recorded on 2026-11-27. Commits through `a88bdc3` add two Metal
proving lanes, the accelerated 16-header guest and the full header step,
recorded through 2026-11-29. The joined proof of epochs 483 and 484, the
proof of the whole header chain and the GPU comparison were recorded on
2026-11-30 UTC, followed by the filter prototype. A new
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
  million under the first full header rules, with go-zkvm's SHA-256 accelerator,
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
- **The full header step accepts the whole chain natively.** It adds the
  version floors, the retarget, median time past and 256-bit chainwork to
  the probe statement and keeps one commitment over every block hash. Run
  from genesis it accepts all 977,759 later headers, and its chainwork
  equals the values Bitcoin Core 28.0, 29.0 and 30.0 publish at three
  heights. A Go guest runs it over epoch 484 in 5.94 million cycles, so the
  chain projects to 2.9 billion.
  [Step](../experiments/chainproof/README.md#the-full-header-step) ·
  [Chain receipt](../experiments/chainproof/chain.json)
- **Two epochs are joined in one receipt.** It starts at the pinned anchor
  before epoch 483, ends at height 977,759 and is 223,959 bytes, the size of
  the epoch 483 receipt it verifies. The unmodified CPU library verifies it
  in a fresh process. Joining adds 34,875 cycles. The joined proof took
  421.2 seconds against 363.8 for a control, but times rose through the run,
  so the difference includes drift.
  [Two joined epochs](../experiments/chainproof/README.md#two-joined-epochs)

- **The whole header chain is one receipt.** One rented RTX 4090 proved all
  485 epochs in order, from genesis to height 977,759, in 76.6 minutes and
  about $1.14 of GPU time, without setup. The 224,535-byte receipt is
  checked in, and the unmodified CPU library verifies it.
  [Every header](../experiments/chainproof/README.md#every-header-in-one-receipt)
- **Epochs can be proved in parallel and joined in a tree.** A join took
  about 14% of an epoch's time on the 4090. Trees of eight epochs were proved
  on the 4090, H100 and H200. Their roots verify with the same library. A
  tree of the whole chain and a run on several GPUs were not tried.
  [Architecture](header-proof-architecture.md)
- **The cheapest pod was the 4090.** One joined proof cost 1.8 times as much
  on the 5090 pod, 6.5 on the H100 and 7.6 on the H200. Sharing the larger
  GPUs among provers helped, but their best trees cost about five times
  the 4090's. The pods had different CPUs, so this does not compare the GPUs
  alone.
  [Comparison](../experiments/chainproof/README.md#on-rented-gpus)
- **Filters would cost far more.** The modeled hashing for a basic filter of
  every block projects to about 6,200 GPU-hours and $5,500 on a 4090, and
  about $2,200 for created-only filters. These figures leave out SipHash,
  parsing and sorting, so they are too low as full costs. The filter guest
  has proved only three blocks, which cannot price mainnet.
  [Costs](../experiments/chainproof/README.md#what-it-would-cost)

The brief has the statements to build, ten ordered steps with acceptance
checks, the toolchain commands that worked on Linux and macOS, and the
session measurements that still need a checked-in command. Steps 1 to 6
are done. [Proof wave brief](proof-wave.md) ·
[Probe and receipt](../experiments/chainproof/README.md)

### Next: link filter proofs to the chain, then step 7

Stages 1 to 4 of the filter prototype are done, and stage 5 has proved
single blocks. Every filter matches btcd's on epoch 484, and the basic ones
also match block-dn's. Wallets found every receive and spend with A, B and
C. Batch payments rule B and C out. The sort hint saves 12% to 29% of the
cycles, and the fuse filter is dropped. Direct SHA-256 calls save 18% to 36%
of A's cycles at `-opt=2` and 15% to 27% of its proving time, with the same bytes. One
RTX 4090 proves A for the median block in 78.2 seconds, or about $0.019.
All 18 proofs verify locally.
[Filter prototype](../experiments/filterproof/README.md) ·
[Proofs](../experiments/filterproof/README.md#proofs-of-filter-a)

1. **Join filter proofs.** A proof covers one block's filter and trusts the
   block hash. Design a statement that links adjacent blocks and commits to
   their filter hashes. It can reuse the header step and the
   [join](header-proof-architecture.md). A change to a guest alters its
   image ID, so agree with the user before making its proofs again. The
   full header chain cost about $1.14 of GPU time.
   *Acceptance:* a joined receipt verifies with the unmodified CPU library.
   Swapped, missing and repeated blocks fail, and so does a filter for
   another block.
   *Also measure* direct SHA-256 in the header step, and paging. Proving
   time follows segments more closely than cycles. Paging is the likely
   reason, and the host does not report it. Decide whether `directsha`
   belongs in go-zkvm.
   *Decide* whether a new filter type is worth it. In place of SipHash,
   direct SHA-256 projects to 15.0% of the median block's cycles, and
   Poseidon2 to 17.9%. Poseidon2 is not recommended, because its extra
   saving is small and its margin shrank in 2026.
   [Hashes and their security](../experiments/filterproof/README.md#cheaper-hashes)
2. **Test a prover built for hashing.** Prove the txids and Merkle root of
   a small, a median and a large real block, with the failure cases in
   [the plan](proof-wave.md#provers-built-for-hashing). Find code with a
   usable license first. Keep it behind a subprocess boundary.
3. **Do step 7, the client's accounting.** The receipt it verifies is
   checked in.

A run on several GPUs needs a better way to split a tree, and a prepared
machine image if setup time matters. Agree on a budget with the user before
renting more. The account showed $8.50 of the $20 spent at 07:07 UTC on 2026-11-30, and
$9.10 at 09:47 UTC, after the filter proofs. Both are session readings, and every pod it created was deleted. Two provers on a 5090 were
not tested, because its tree test never started. Retry that only if the
answer would change a choice. [RunPod guide](../experiments/chainproof/RUNPOD.md)

Before planning a long proof on the full Metal lane, sample power and GPU
frequency during a run under the full-size charger and the high power mode.
One question is open for the user: whether they can run `sudo powermetrics`
during a full Metal proof to explain why that lane slowed from 205.7 to
254.1 seconds.

CI passed in full on `3578a08`. It had not run on the filter prototype, the
hash research or the filter proofs when this was written.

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
| Outpoint filters | Build filters of created scripts and spent outpoints, and check BIP158's exact bytes from a sort hint. All 2,016 blocks of epoch 484 match btcd, and their basic filters match block-dn. A replay of 120 wallets finds every event with A. A Go guest checks each filter, and one RTX 4090 proved A for three blocks. [Prototype](../experiments/filterproof/README.md) · [Proofs](../experiments/filterproof/README.md#proofs-of-filter-a) | The proofs are not joined or linked to the header chain, and no RFC adopts a filter. One epoch and three sample blocks. A is 1.68 times the basic filter. Wallets have to know their old outputs. The guest trusts the block header. |
| Header work | An accelerated Go zkVM guest verifies mainnet headers 32,256–32,271 across a retarget. Two 223,455-byte succinct receipts are checked in, one per guest build, and each includes the 140-byte public journal. The newer guest runs in 92,614 user cycles and proves in 10.9 seconds on an M4 Max CPU. [Xeon proof](../experiments/headerproof/measurement.json) · [M4 Max proof](../experiments/headerproof/measurement-accel.json) · [Independent verification](../experiments/headerproof/README.md) | The verifier pins anchor, work and time context. A fresh verifier took 22 ms on the measured Xeon and 10.7 ms on the M4 Max. Recursion across intervals, phone performance and index construction remain open. |
| Header epoch probe | A Go guest hashes, links and target-checks mainnet epoch 484 and commits a Merkle root over its block hashes. The executor run counts cycles, and a succinct receipt for the same guest verifies in a fresh process. [Probe and receipts](../experiments/chainproof/README.md) | The receipts are for a reduced statement with no retarget, median time past or chainwork. Proved on one laptop, on its CPU and on two Metal lanes. The full step below is the one that composes. |
| Full header step | Native Go applies mainnet's header rules, including the version floors, to a 128-byte state plus commitment peaks. From genesis it accepts every header to height 977,759 in 0.32 seconds and matches Bitcoin Core's published chainwork at three heights. An RTX 4090 proved every header from genesis to 977,759 in one 224,535-byte receipt. It also proved eight epochs separately and joined them in a tree. [Step and receipts](../experiments/chainproof/README.md#the-full-header-step) · [GPU results](../experiments/chainproof/README.md#on-rented-gpus) · [Architecture](header-proof-architecture.md) | The verifier has to pin the image IDs and genesis, and has to compare the largest timestamp with its own clock. The commands here do not check a clock. A client still chooses among tips. No tree of the whole chain and no run on several GPUs. One source for the header files. |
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
3. Continue the proof wave at step 7. Account for the client's downloads,
   then count and prove filter derivation on real blocks. Bind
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
   A [prototype](../experiments/filterproof/README.md) returned to
   outpoints. Filter A holds created scripts and every spent outpoint. It is
   68% larger than the basic filter and needs no previous transactions. The
   smaller txid filters fail on batch payments. [Plan](proof-wave.md#future-extension-filters-that-are-cheaper-to-prove)
6. Extend the P2P replay to recent, denser mainnet blocks, count bytes for
   authenticating early negatives, and measure scalar and SIMD work on x86
   and physical arm64. [Filter validation #13](https://github.com/Roasbeef/fermion/issues/13)

The [execution guide](execution.md) defines the evidence to record after
each wave. The [research wiki](../wiki/index.md) and [decision register](../wiki/experiments.md)
link the underlying papers and earlier experiments.
