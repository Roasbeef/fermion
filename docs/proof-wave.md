# Proof wave brief

This brief hands over the proof work. It records what a
recursive receipt would replace in a light client, what has been measured,
and the ordered steps that turn the 16-header receipt into a proof of the
whole header chain and then of filter derivation. Nothing in it is adopted
by an RFC. [Handoff](next.md) · [Proof notes](../wiki/proofs.md) ·
[Proofs #10](https://github.com/Roasbeef/fermion/issues/10)

Steps 1 to 5 are done. Start at [step 6](#steps), which needs a design
decision first. The base revision is
the commit on `main` that added this file.

## The question

Can a succinct proof remove the header chain from a light client? There are
two chains, and the answer differs.

| | Block headers | BIP157 filter headers |
| --- | --- | --- |
| Download at height 977,759 | 78,220,800 B | 31,288,320 B |
| What the chain gives the client | Proof of work, so it can pick the most-work tip | A way to notice that two peers disagree about a filter |
| What a receipt gives instead | The same claim, checked once by the prover | A stronger claim: the filter was derived from the block |
| Guest work per block | About 3,000 cycles, measured on the full header step | About 40 million cycles, modeled |

The two downloads are arithmetic on the tip height. Together they are
109.5 MB. A year of taproot created-only filters is 67 MB and the projected
two-replica restore is 0.75 MB, so after the earlier waves the header chains
are the largest fixed cost a cold wallet pays.
[Filter floor](../experiments/filterfloor/README.md) ·
[Retrieval study](../wiki/retrieval-families.md)

## What a receipt replaces and what it leaves

A header-chain receipt carries a journal with the tip hash, height,
chainwork and a root over every block hash. A client that verifies it has
what 78 MB of headers gave it, with these differences.

- **Tip selection stays with peers.** The receipt shows a chain is valid by
  proof of work. It does not show that no heavier chain exists. The client
  still asks several peers for their best tip and receipt and keeps the one
  with the most work. Eclipse resistance is unchanged.
- **The tail stays raw.** A receipt lags the tip by its proving time. The
  client fetches the few 80-byte headers past the proven tip and checks them
  itself.
- **Single headers come with a path.** To check a transaction against a
  block, the client fetches that header and a Merkle path to the root. An
  opening under an epoch root is at most 352 bytes, and under one root
  over the whole chain at most 640 by the same arithmetic.
  [Opening test](../experiments/chainproof/chainproof_test.go)
- **The wall clock stays with the client.** The guest can check median time
  past. The rule that a block is not too far in the future needs the
  verifier's clock, so the journal reports the largest timestamp it saw.
- **The guest becomes consensus code.** The image ID pins the header rules.
  A guest bug is a consensus bug, and a rule change needs a new image ID
  shipped like a release.
- **Soundness is a new assumption.** The client trusts the proof system at
  its stated security level in place of rechecking 978 thousand hashes.

A filter receipt changes more. BIP157 filter headers are not committed by
consensus. They let a client detect disagreement and then download the block
to settle it, which needs one honest peer. A derivation proof removes that
assumption and the 31 MB chain. It also supplies the commitment that tuned
and type-restricted filters lacked: one 32-byte root per filter kind in a
shared journal. A client scanning a contiguous range hashes the filters it
downloaded and compares one root, so the commitment adds no bytes per block.

## Evidence so far

| Grade | Result | Where |
| --- | --- | --- |
| Measured, proved | 16 headers across a retarget: 223,455 B succinct receipt, 270.1 s on four CPU cores, 22.0 ms to verify, 162,751 user cycles in 3 segments. go-zkvm `8f399329df5f`, older hash path | [Receipt](../experiments/headerproof/measurement.json) |
| Measured, executed | One epoch of 2,016 modern headers: 1,566 cycles per header to hash, link and target-check, 994 per Merkle node, 5,346,254 in total. go-zkvm `b301a319944e`, `accel/sha256` | [Receipt](../experiments/chainproof/cycles.json) |
| Measured, proved | The same epoch guest as one succinct receipt: 430.5 s on the CPU of an Apple M4 Max, 12,455 user cycles per second, 6 segments, 10.7 GB peak, 223,383 B, 12.5 ms to verify. No GPU prover ran | [Receipt](../experiments/chainproof/proof.json) |
| Measured, proved | The same guest on a hybrid Metal lane in the RISC Zero fork at `fad24fe19797`: 247.7 s, 21,651 user cycles per second, 8.5 GB peak. 1.74 times the CPU proof. The unmodified verifier accepts the receipt | [Receipt](../experiments/chainproof/proof-metal-hybrid.json) |
| Measured, proved | The 16-header guest on `accel/sha256` at go-zkvm `b301a319944e`: the same journal in 92,614 user cycles and one segment, a 223,455 B receipt in 10.9 s on the CPU of an Apple M4 Max and 7.4 s on the full Metal lane | [Receipt](../experiments/headerproof/measurement-accel.json) |
| Measured, six alternated runs | The epoch guest with the check polynomial on Metal as well, fork at `8960149a0a03`: 205.7, 243.8 and 254.1 s against 255.1, 261.4 and 253.5 s for the hybrid lane in the same session. Only the full Metal lane slowed, and the cause was not measured | [Runs](../experiments/chainproof/README.md#both-lanes-back-to-back) |
| Session, not reproduced by a checked-in command | The 16-header guest rebuilt at go-zkvm `b301a319944e` with the count taken inside the guest: 154,425 cycles on the old `zkvm.SumSHA256` path, 83,953 with `accel/sha256`, 77,822 with `accel/sha256` and `-opt=2` | [Below](#session-measurements) |
| Session, not reproduced by a checked-in command | Per block of epoch 484: 4,199 transactions, 743,119 B stripped, 18,012 compressions for txids, 4,203 Merkle nodes, 6,821 distinct previous transactions of which 2,562 are in the same block | [Below](#session-measurements) |
| Measured, native | The full header step accepts every mainnet header from genesis to height 977,759: 484 retargets reproduce the chain's own targets, and the tip hash and chainwork equal the values Bitcoin Core 28.0, 29.0 and 30.0 publish at heights 856,760, 886,157 and 912,683 | [Receipt](../experiments/chainproof/chain.json) |
| Measured, proved | Epochs 483 and 484 with the full header step, joined: a 223,959 B succinct receipt from a pinned anchor to height 977,759, on the hybrid Metal lane. 343.0 s for epoch 483, 363.8 s for an unjoined control of epoch 484 and 421.2 s for the joined proof, one run each with times rising. Joining adds 34,875 user cycles. The unmodified CPU library verifies the joined receipt | [Measurement](../experiments/chainproof/compose.json) |
| Measured, executed | The full header step on epoch 484 from the block before it: 5,938,304 cycles, 2,946 per header, 6,076,084 with the read. 15% more than the reduced run's hashing and commitment. Seven invalid inputs halt without a journal | [Receipt](../experiments/chainproof/step-cycles.json) |
| Projected | 2.9 billion cycles for the full header step over 977,760 headers, and 2.6 billion for the reduced statement | [Chain proof probe](../experiments/chainproof/README.md#projection) |
| Modeled | About 40 million cycles of hashing per block to derive a basic filter with authenticated spent scripts, about 16 million for a created-only filter | [Below](#filter-derivation-model) |

The 16-header receipt's proving rate is 1,456 segment cycles per second on
four cores of a Xeon Platinum 8573C, or 603 user cycles per second. At that rate the reduced header
statement takes about an hour per epoch and three weeks for the chain,
before recursion. A basic-filter derivation takes about eight hours per
block. Following the tip with filter proofs therefore needs roughly 70,000
cycles per second sustained, fifty times that CPU. Both figures are
projections from one small proof.

The epoch proof on the M4 Max replaces those rates for this laptop. At
12,455 user cycles per second the reduced header statement takes 7.2
minutes per epoch and about 58 hours for 485 epochs, before recursion. A
basic-filter derivation at the modeled 40.9 million cycles takes about 55
minutes per block and a created-only one about 21 minutes. Following the
tip needs 68,000 cycles per second for the basic filter and 27,000 for the
created-only filter, which are 5.5 and 2.1 times this CPU. These are
projections from one six-segment proof and a hashing model.

The hybrid Metal lane measured afterwards runs at 21,651 user cycles per
second in its fastest of four runs, and at 20,515 to 21,158 in the other
three. By the same arithmetic the chain takes about 33 hours before
recursion, a basic-filter derivation about 31 minutes per block and a
created-only one about 12 minutes. Following the tip then needs 3.1 and 1.2
times the hybrid rate.

## Statements

These are proposals for the guests to build. Each one is written as native
Go first, with a build-tagged hash, as the probe does.
[Probe statement](../experiments/chainproof/chainproof.go)

**Header step.** The input is the previous journal and a run of headers.
The guest calls `zkvm.Verify` on its own image ID and the previous journal,
checks the run and commits the next journal. The journal holds what the
next step needs and nothing else. Step 4 built the state and the rules, and
step 5 added the `zkvm.Verify` call. The table marks where they differ from
this proposal.
[State and rules](../experiments/chainproof/README.md#the-full-header-step)

| Journal field | Why | As built |
| --- | --- | --- |
| Network tag and anchor hash | Domain separation and the starting point | The tag `BTCMAIN3` and the SHA-256 of the first encoded starting state, carried through every step. The digest binds the anchor hash with the chainwork and epoch time the anchor hash alone does not fix |
| Tip hash and height | The claim | As proposed |
| Chainwork, 32 bytes | Tip selection. The pinned experiment's 64-bit work encoding does not reach modern heights | As proposed, big-endian |
| Compact target and epoch start time | The next retarget | As proposed |
| Last eleven timestamps | Median time past for the next header | As proposed, one slot per height mod 11 |
| Largest timestamp seen | The client's clock check | As proposed |
| Header commitment | Single-header openings. A root of per-epoch roots, appended as a Merkle mountain range | One append-only commitment over every block hash. Its root equals the probe's root over the same leaves, and a step can end inside an epoch |
| Step image ID | The verifier pins one ID for every step | An input. Each later step requires its predecessor to name the same ID, and the final verifier compares it with the receipt's |

**Filter step.** The input adds the stripped block and, for a basic filter,
each previous transaction a block input spends from another block. The
guest hashes every transaction to its txid, rebuilds the block's Merkle root
and compares it with the header. It hashes each supplied previous
transaction and matches the txid in the outpoint, which authenticates the
spent script without a UTXO commitment. It then builds each filter kind,
hashes it and appends the hash to that kind's commitment. A created-only
filter needs no previous transactions.

**Order.** Prove the header step alone first. It is cheap and is the base
case for composition. The filter step composes on top by verifying the
header journal for the same block.

## Steps

Each step ends with a receipt beside its experiment and a row in the
[register](../wiki/experiments.md). Report proving figures with the machine,
the GPU, the backend and the segment size.

1. **Reproduce the probe.** Run `experiments/chainproof/cycles.sh` on the
   laptop and compare the cycle fields with the checked-in receipt. They
   are deterministic for a given guest binary. A difference means a
   different TinyGo or go-zkvm revision.
   *Failure case:* flip a byte in the fixture and confirm the guest halts
   with status 1 and no journal.
   *Done 2026-11-27 on macOS arm64.* Every cycle field matches. The guest
   binary is 8 bytes longer than the Linux build, so the image ID depends
   on the build host. A changed nonce byte halts the guest with status 1
   and an empty journal.
2. **Find the GPU backend.** In the fork's `risc0/zkvm/Cargo.toml` the
   `cuda` feature enables the GPU circuits and `metal` enables nothing
   beyond `prove`. `host-core/Cargo.toml` in go-zkvm asks for `prove` only.
   Confirm what the laptop's GPU can use before planning around it, then
   prove the probe guest as a succinct receipt and record seconds, peak
   memory, segment count and cycles per second.
   *Acceptance:* the receipt verifies in a fresh process against the image
   ID, and a changed journal field is rejected.
   *Done 2026-11-27, on the CPU.* The laptop has no GPU backend at this
   revision. [What that leaves](#the-gpu-on-an-apple-laptop) The CPU
   receipt meets the acceptance check and is the before row for any GPU
   work. [Receipt](../experiments/chainproof/proof.json)
3. **Move the 16-header guest to the accelerator.** Change
   `hash_zkvm.go` to `accel/sha256`, pin go-zkvm `b301a319944e`, and
   prove again. The image ID and the receipt change. Keep the old receipt
   and measurement as the before row.
   *Acceptance:* the same 140-byte journal, the same six rejected witnesses
   and seven rejected claims, and a cycle count near 84,000.
   *Done 2026-11-29.* The journal is unchanged, the six witnesses halt and
   the seven altered claims and the alternate image are rejected. The host
   counts 92,614 user cycles, which is consistent with the 83,953 the guest
   counted before its commit and halt in the session measurement. One segment,
   10.9 s on the M4 Max CPU. `run.sh` now writes the measurement itself.
   [Receipt](../experiments/headerproof/measurement-accel.json)
4. **Write the full header step.** Extend the probe statement with the
   retarget, median time past, 256-bit chainwork and the journal above.
   Test it natively on epoch 484 with its eleven context headers and the
   first timestamp of epoch 483, which the fixture does not hold yet.
   *Failure cases:* the six witnesses the pinned experiment rejects, plus a
   wrong retarget at a real modern boundary.
   *Done 2026-11-29, natively and in the executor.* The step passes on
   epoch 484 from its context headers and, as a stronger check, on every
   mainnet header from genesis, where its chainwork equals the values
   Bitcoin Core publishes at three heights. Five of the six witnesses are
   rejected. The sixth, a timestamp past a supplied ceiling, has no guest
   check: the state reports the largest timestamp for the verifier's
   clock. Four wrong retargets at height 975,744 are rejected with every
   header intact. The step guest took 5,901,846 cycles for the epoch
   before step 5 changed it and proved it. [Step](../experiments/chainproof/README.md#the-full-header-step)
5. **Compose two epochs.** Prove epochs 483 and 484 separately, then a
   step that verifies the first and extends it. Record the added recursion
   time and confirm the receipt size does not grow. The step journal
   already names the digest of its starting state, so the composing step
   checks that digest against the state the verified journal ends at and
   adds the image ID field. Its own journal carries the first journal's
   starting digest forward, which is what binds the anchor.
   *Acceptance:* a 223 kB-class receipt whose journal names height 977,759
   and binds the anchor at the start of epoch 483.
   *Done 2026-11-30 UTC on the hybrid Metal lane.* The joined receipt is
   223,959 B, the size of the epoch 483 receipt. The unmodified CPU library
   verifies it in a fresh process against the pinned image ID and anchor. A
   later step takes its starting state from the journal it verifies, so the
   digest check proposed above became unnecessary. Six bad inputs are
   refused. The version floors of BIP 34, 66 and 65 were added before
   proving. Joining added 34,875 cycles. The joined proof took 57.4 s longer
   than the control, in a run whose times rose, so that figure includes
   drift. Seven receipts with a forged journal field fail against the hash
   the proof outputs. At the next image change, give a rejected input an exit
   status that a panic does not use. [Two joined epochs](../experiments/chainproof/README.md#two-joined-epochs)
6. **Prove the chain.** Fetch all headers, which the `chain` command of
   step 4 already does and checks natively, prove 485 epochs and join them.
   *Decide first* how to prove epochs in parallel. The joined step needs its
   predecessor's finished receipt, so a chain of them runs in order and more
   GPUs do not shorten it. The candidates are a guest that joins adjacent
   receipts and a host that resolves predecessors after the segments are
   proved. Neither has been tried. Record total GPU time and the peak. Publish the tip journal
   and receipt as a fixture.
7. **Client accounting in Go.** Verify a tip receipt, a raw tail and
   openings for a wallet's blocks, and count bytes against the 78 MB
   baseline with the 6 and 435 true blocks of the filter floor replays.
8. **Created-only filter step.** Write the block parser, SipHash and the
   Golomb-coded set without btcd, test them natively against the filters
   the filter floor experiment rebuilt, and count cycles on real blocks.
   Prove one block.
   *Judge:* block-dn serves no created-only filter, so compare with btcd's
   builder over the same elements, as the filter floor digest does.
9. **Basic filter step.** Add previous-transaction authentication. Fetch
   the previous transactions for a handful of blocks, since the raw data
   holds spent outputs and not the transactions that created them.
   *Judge:* byte equality with block-dn's basic filter.
10. **Decide.** With cycles per block and cycles per second in hand, state
    whether filter proofs can follow the tip on the hardware available,
    and at what lag.

## The GPU on an Apple laptop

RISC Zero 3.1.0 proves on the CPU on Apple Silicon. Step 2 established
this by reading the pinned source and by a run.

- **What the source says.** The segment prover and the recursion prover
  select CUDA when built with that feature and the CPU otherwise. Their
  Metal branches have been commented out since upstream replaced the rv32im
  circuit in March 2025 and moved recursion witness generation to CUDA
  kernels in April 2025. The `metal` cargo feature enables nothing beyond
  `prove`. The rv32im circuit ships C++ and CUDA kernels only.
  [Segment prover](https://github.com/Roasbeef/risc0/blob/2da8bf6dff33cbb6e148d5f3b9b639929a582d7c/risc0/circuit/rv32im/src/prove/mod.rs#L45-L58) ·
  [Recursion prover](https://github.com/Roasbeef/risc0/blob/2da8bf6dff33cbb6e148d5f3b9b639929a582d7c/risc0/circuit/recursion/src/prove/mod.rs#L82-L95)
- **What the run says.** GPU utilization for the whole machine stayed
  between 0 and 19% during the 430-second proof, sampled every two seconds,
  which is the desktop alone. The build links the generic Metal kernels,
  and the linked host library then holds no symbol from that layer against
  about 1,200 from the CPU layer. A later CPU run of the hybrid library,
  forced by `RISC0_FORCE_CPU_PROVER`, opened no GPU client in 203 samples
  matched by process ID. An earlier edition of this brief claimed that
  result for the first run and for the prebuilt `r0vm`. That check matched
  the wrong registry field and could not have found a client.
- **What go-zkvm says.** Its run guide states that Apple Silicon takes a
  Metal path by default. That describes the fork's earlier base on the
  retired line and is not true at the 3.1.0 pin.
- **The branch that had Metal is retired.** Upstream re-enabled Metal in
  January 2026 on its 5.0 development line, renamed that line `main-legacy`
  and marked it unmaintained on 2026-11-10, the day 3.1.0 shipped. The
  3.1.0 notes list soundness fixes and say earlier receipts do not verify,
  so the retired line is not a place to prove from. The `r0vm` 4.0.0 that
  was already installed on the laptop came from that line.
  [R0REL and R0METAL](../raw/sources.md)

The hybrid lane came first, by a decision on 2026-11-27, because Metal
constraint evaluation extends it and it yielded a measured figure soonest.
It is built and measured. Metal constraint evaluation is built on top of
it. It halves its step, and over three whole proofs it ran between 24%
faster than the hybrid lane and no faster.

| Route | Work | Expected gain | Evidence |
| --- | --- | --- | --- |
| Hybrid Metal lane in the fork | Done on branch `metal-hybrid-v3.1.0` at `fad24fe19797`. It instantiates the generic Metal layer that still compiles in `risc0-zkp` for transforms, hashing and FRI, and calls the C++ circuit kernels on the same shared-memory buffers. About 130 lines in a new file and a refactor of the CPU circuit layer. go-zkvm needs no change, since the lane is selected by target | 1.74 times the CPU rate | Measured here on one epoch proof. A third party published 1.7 times for release 3.0 on an M4 Max |
| Metal constraint evaluation | Done for `eval_check` on the same branch at `8960149a0a03`. The fork's build script translates the generated CUDA sources, which are straight-line field arithmetic in a chain of twenty tail calls, into one Metal kernel that the prover compiles at run time. The first compile takes about 20 minutes and the system caches it. Witness generation and accumulation stay on the CPU at under a second per segment | The step runs in 13.2 s against 25.9 s on the CPU at a 2^20 segment. Whole proofs took 205.7, 243.8 and 254.1 s, 2.09 to 1.69 times the CPU proof, against 253.5 to 261.4 s for the hybrid lane in the same session. The projection from the step was 171 s | Measured, six alternated runs on a laptop that slowed through the session. [Details](../experiments/chainproof/README.md#both-lanes-back-to-back) |
| A CUDA machine | Build the host library with `cuda` on an NVIDIA host. A patch for go-zkvm's host crates, a prove script and [RunPod steps](../experiments/chainproof/RUNPOD.md) are written. No CUDA build has been tried | Unmeasured here | The supported upstream path |

At 1.74 times the hybrid lane alone does not reach the 2.1 times that a
created-only filter proof needs to follow the tip, by the projection above.
The best full Metal run comes within 3% of it and the other two do not.
The fork branch is published at `Roasbeef/risc0`, so both Metal lanes can
be rebuilt on another Apple Silicon machine that has the Xcode Metal
toolchain. The builds here took the generic Metal kernels from RISC Zero's
local kernel cache, compiled in August 2025.

The full Metal lane does not hold its best rate on this laptop as
configured, and the cause was not measured. On 2026-11-28 an instrumented
run showed the Metal step slowing from 13.6 to 29.4 seconds per segment
within one four-minute proof. On 2026-11-29 the full Metal proof went from
205.7 to 254.1 seconds over an hour of alternated runs, with ten idle
minutes before the last, on a 61 W adapter in the automatic power mode.
The hybrid runs in that hour stayed within about 3% of each other. The
operating system reported thermal state "nominal" before every run. Plan a
chain proof of tens of hours on this machine at the hybrid rate, or sample
power and GPU frequency under the full-size charger and the high power
mode first.

## Proving infrastructure questions

The answers shape the later work and none is known yet.

- **Throughput.** Cycles per second per GPU at the largest segment size
  that fits its memory, for the composite and the succinct receipt. On the
  M4 Max at the default segment size for a succinct receipt, the CPU figure
  is 12,455 and the hybrid Metal figure is 21,651.
- **Parallelism.** The joined step runs epochs in order. Parallel epochs need
  one of the designs in step 6. After that, how many provers fit one GPU, and
  how the join depth affects total time.
- **Following the tip.** One header step is a few thousand cycles, so its
  cost is the fixed overhead of a segment plus one recursion step. Measure
  that floor.
- **Receipt kind.** The succinct receipt is transparent and hash-based. A
  Groth16 wrap is a few hundred bytes, a size not checked in this wave, and
  adds a trusted setup and pairings. Decide whether a wallet would accept it
  before measuring it.
- **Verifier on a phone.** 22 ms on a Xeon and 12.5 ms on an M4 Max are the
  only figures. The verifier
  is a Rust library behind FFI today.
- **Other proof systems.** Every system prices SHA-256 compressions, so the
  counts in this brief carry over. A comparison with Magnetar and
  BinarySpartan was planned and not started. A literature check of current
  provers and of Bitcoin chain proofs was begun and stopped. Redo it before
  choosing a system.

## Toolchain

These commands produced the checked-in probe receipt in a Linux x86-64
container on 2026-11-27. On a machine where `rzup` works, the two direct
downloads are `rzup install rust 1.97.0` and `rzup install r0vm 3.1.0`.

```sh
# Sibling checkouts.
git clone https://github.com/Roasbeef/go-zkvm && git -C go-zkvm checkout b301a319944e48a6498f8f84ddf680a6f4b23a1f
GIT_LFS_SKIP_SMUDGE=1 git clone --branch release/v3.1.0-go --single-branch https://github.com/Roasbeef/risc0
git -C risc0 checkout 2da8bf6dff33cbb6e148d5f3b9b639929a582d7c
git clone https://github.com/Roasbeef/tinygo-zkvm && git -C tinygo-zkvm checkout 3a9a23f2679af76883390e73f6f362d6785e829e

# Executor and guest Rust toolchain, from the upstream releases.
curl -fsSLO https://github.com/risc0/risc0/releases/download/v3.1.0/cargo-risczero-x86_64-unknown-linux-gnu.tgz
curl -fsSLO https://github.com/risc0/rust/releases/download/r0.1.97.0/rust-toolchain-x86_64-unknown-linux-gnu.tar.gz
mkdir -p r0vm rust-risc0
tar xzf cargo-risczero-x86_64-unknown-linux-gnu.tgz -C r0vm
tar xzf rust-toolchain-x86_64-unknown-linux-gnu.tar.gz -C rust-risc0
rustup toolchain link risc0 "$PWD/rust-risc0"

# Platform archive, from the fork's own script.
make -C risc0/examples/c-guest platform-standalone

# TinyGo 0.40.1 release with the fork's zkVM target and runtime copied in.
curl -fsSLO https://github.com/tinygo-org/tinygo/releases/download/v0.40.1/tinygo0.40.1.linux-amd64.tar.gz
tar xzf tinygo0.40.1.linux-amd64.tar.gz
cp -r tinygo-zkvm/src/. tinygo/src/
cp tinygo-zkvm/targets/zkvm.json tinygo-zkvm/targets/zkvm-platform.json \
   tinygo-zkvm/targets/riscv32im-risc0-zkvm-elf.ld tinygo/targets/

# Go 1.24.4 on PATH, then count cycles.
fermion/experiments/chainproof/cycles.sh go-zkvm tinygo/bin/tinygo \
  risc0/examples/c-guest/guest/out/platform/riscv32im-risc0-zkvm-elf/release/libzkvm_platform.a \
  risc0/risc0/zkos/v1compat/elfs/v1compat.elf r0vm/r0vm out
```

The archive hashes were
`415ca205d4408f5d768b9e4d623f2aac6b869329a6cf965f0c57a88a6dbb5871` for the
executor, `100b597d605b706bec94e1d32bfaaf5851df8d75173f986d4b56a3e90916be53`
for the Rust toolchain and
`064fc0c07f4d71f7369b168c337caa88ef32a6b00b16449cea44790ccadfc2b4` for
TinyGo. Executing a guest needs no proving circuits. Proving through
go-zkvm's host library needs the fork's circuits from Git LFS, as its run
guide says. The prebuilt `r0vm` carries its own and proves with
`RISC0_DEV_MODE=0 r0vm --elf GUEST --initial-input INPUT --receipt OUT
--receipt-kind succinct`. On the M4 Max that took 554 seconds for the epoch
guest while a build shared the machine. It writes a bincode receipt that
go-zkvm's verifier does not read, so the checked-in receipt comes from the
host library.

On macOS arm64 the same three release archives exist under the names
`cargo-risczero-aarch64-apple-darwin.tgz`,
`rust-toolchain-aarch64-apple-darwin.tar.gz` and
`tinygo0.40.1.darwin-arm64.tar.gz`. Their hashes on 2026-11-27 were
`3b50b0393b8e4158e7129add4cfe0cbc536e994b5abc6a3a435e1e6b841c0990`,
`85070d82aebbe8e1027e75f2cd0c781f5c82c0ae7e06697218be9d8b71dec15d` and
`a20841a616de3b3403e52e3789cb60c147ab52b3fe6c33b31fdffba0164ae031`. Three
things differ from the container.

- Unset `GOROOT` if the shell exports one for another Go release.
- The platform script calls `cargo +risc0`. Link the 1.97.0 toolchain under
  that name, or under another name with a `cargo` wrapper first on `PATH`
  if the machine already has a `risc0` toolchain.
- Build the host library with `CARGO_PROFILE_RELEASE_STRIP=none make
  host-ffi` and Rust 1.97.1. With Xcode 27.2 the default strip step writes
  a library that macOS 27.2 refuses to load.

## Session measurements

These ran in the same container and have no checked-in command yet. Step 3
replaced the first with a proved run that counts cycles at the host, and
step 8 replaces the last.

**The 16-header guest at go-zkvm `b301a319944e`.** A copy of the pinned
experiment was built with a guest that prints `zkvm.CycleCount()` before it
commits, and run in `r0vm` with the witness the host builds from the hex
fixture.

| Hash path | Build | Cycles |
| --- | --- | ---: |
| `zkvm.SumSHA256`, as pinned | `-opt=z` | 154,425 |
| `accel/sha256` | `-opt=z` | 83,953 |
| `accel/sha256` | `-opt=2` | 77,822 |

The pinned measurement recorded 162,751 user cycles for the first row at the
earlier revision, counted by the host after the commit and halt.

**The accelerator self-test.** `make accel-selftest` in go-zkvm, run in
`r0vm`: 1,123 cycles for an empty input, 1,367 at 55 bytes, 1,586 at 56,
1,638 at 64, 1,694 at 119, 1,913 at 120 and 5,512 at 1,000. BIP-340
verification took 226,493 to 234,357 cycles on valid signatures and an
x-only tweak 90,958 to 94,868. These include the cost of reading the cycle
counter around each call, which is why a 64-byte hash reads 1,638 here and
994 inside the probe's tree.

**Hashing per block of epoch 484.** A throwaway program over the 2,016 raw
blocks the filter floor experiment fetched.

| Per block, mean | Count |
| --- | ---: |
| Transactions | 4,199 |
| Stripped bytes | 743,119 |
| Compressions to hash every txid | 18,012 |
| Merkle nodes | 4,203 |
| Inputs | 7,719 |
| Distinct previous transactions | 6,821 |
| of which in the same block | 2,562 |
| of which earlier in the two-week window | 2,899 |
| Mean stripped size of those, with a 99,005 B maximum | 970 B |

In the second week, 3,135 of 4,318 previous transactions outside the block
were inside the window, at a mean of 1,056 B and 18.1 compressions each.
Older ones are not in the raw data.

## Filter derivation model

The probe gives 994 cycles for a call of two compressions, and the self-test
gives 273 cycles for each further compression in a long input. Take a call
of k compressions as 450 + 273k cycles.

| Work per block | Calls | Compressions | Cycles |
| --- | ---: | ---: | ---: |
| Txids, two calls each | 8,398 | 18,012 | 8.7 million |
| Merkle nodes, two calls each | 8,406 | 12,609 | 7.2 million |
| Previous transactions, two calls each, assuming older ones match the window | 8,600 | 77,000 | 24.9 million |
| Filter hash and filter header | 4 | 295 | 0.1 million |
| Basic filter, total | 25,400 | 108,000 | 40.9 million |
| Created-only filter, total | 16,800 | 30,900 | 16.0 million |

Parsing, 6,986 SipHash calls, the sort and the Golomb coding are not in the
model. Step 8 measures them. The assumption that would change the total
first is the size of previous transactions older than two weeks.
