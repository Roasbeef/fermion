# What one epoch of headers costs a Go guest

Hashing, linking and target-checking the 2,016 headers of mainnet epoch 484
takes **3.16 million guest cycles**, 1,566 per header, with go-zkvm's SHA-256
accelerator. Committing to their block hashes with a Merkle root takes another
2.00 million. The whole run is 5.35 million cycles, about five times 2^20.
Proving it as one succinct receipt took **430.5 seconds on the CPU of an
Apple M4 Max**, 12,455 user cycles per second. RISC Zero 3.1.0 has no Metal
prover, so that proof did not use the laptop's GPU. A hybrid Metal lane
added to the fork proves the same guest in **247.7 seconds**, 1.74 times
the CPU rate, and in 253.5 to 261.4 seconds in three later runs. Moving the
check polynomial to the GPU as well gave 205.7 to 254.1 seconds over three
runs, so its gain over the hybrid lane is not stable on this laptop.
The full header step, with the version floors, retarget, median time past
and chainwork, costs **5.94 million cycles** for the same epoch and accepts
every mainnet header from genesis natively. Epochs 483 and 484 are proved
with it and **joined in one 223,959-byte receipt** that starts at a pinned
anchor and ends at height 977,759. On one rented RTX 4090 the same guest
proved **every header from genesis to 977,759 in one 224,535-byte receipt**.
It took 76.6 minutes and about $1.14 of GPU time, without setup. Epochs
proved on their own can also be joined in a tree, so they can run in
parallel.
[The full header step](#the-full-header-step) ·
[Two joined epochs](#two-joined-epochs) ·
[On rented GPUs](#on-rented-gpus)
[Cycle receipt](cycles.json) · [CPU proof receipt](proof.json) ·
[Hybrid Metal receipt](proof-metal-hybrid.json) ·
[Back-to-back runs](backtoback) ·
[Proof wave brief](../../docs/proof-wave.md)

## What ran

The guest reads 161,280 bytes of headers for heights 975,744 through 977,759.
It checks that every header carries the same compact target, links to the
header before it and hashes at or below the target. It then folds the block
hashes into a binary Merkle root and commits a 104-byte journal: parent hash,
last block hash, compact target, header count and root.

- **Independent check.** The host computes the same journal natively and
  rejects a guest whose journal differs. The native test pins the last hash
  to the one the filter floor experiment pins, and the root to a second tree
  routine of a different shape.
- **Failure cases.** The native tests reject a changed nonce, a broken link,
  a changed target on one header, an easier target on every header and a
  truncated input.
- **Not checked.** The retarget, median time past, the timestamp ceiling and
  chainwork. The journal is therefore not a header-validity claim. The
  step below adds those rules, and the pinned 16-header experiment checks
  them on an early interval.
  [Header work proof](../headerproof/README.md)

```sh
go -C experiments/chainproof test -mod=readonly .
experiments/chainproof/cycles.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF R0VM OUT_DIR
diff OUT_DIR/cycles.json experiments/chainproof/cycles.json
diff OUT_DIR/step-cycles.json experiments/chainproof/step-cycles.json
```

The step receipt was written on macOS arm64 and has not been reproduced on
another host. For the reduced run the cycle fields matched on Linux x86-64
and macOS arm64. The `TinyGo` line
and the two `GuestBytes` fields differ on another host: a macOS arm64 build of the
guest is 8 and 16 bytes longer than the Linux x86-64 build in the receipt.
The image ID therefore depends on the build host. Unset `GOROOT` first if
the shell exports one for another Go release.

The scripts need Go 1.24.4, go-zkvm at `b301a319944e`, TinyGo 0.40.1 with the
fork's zkVM target and runtime at `3a9a23f2679a`, the platform archive and
`v1compat` kernel from the RISC Zero fork at `2da8bf6dff33`, and `r0vm` 3.1.0.
The brief lists the commands that produced each of those in a Linux x86-64
container. `prove.sh` also needs go-zkvm's host library built from that
fork with its proving circuits. The tests need none of them.
[Guest](guest/main.go) · [Statement](chainproof.go) ·
[Executor host](host/main.go) · [Prover](prove/main.go)

## Measured cycles

Guest-reported counts from `r0vm` 3.1.0 in development mode, read before the
journal is committed. Cycle counts are deterministic for a given guest
binary, so the machine does not matter.

| Phase | TinyGo `-opt=z` | TinyGo `-opt=2` |
| --- | ---: | ---: |
| Read 161,280 bytes of input | 184,728 | 184,728 |
| Hash, link and target-check 2,016 headers | 3,157,928 | 3,073,223 |
| per header | 1,566 | 1,524 |
| Merkle root, 2,015 nodes | 2,003,598 | 1,926,821 |
| per node | 994 | 956 |
| Total | 5,346,254 | 5,184,772 |

- **The accelerator's fixed cost per call dominates.** A header takes three
  compressions in two calls and a tree node two compressions in one call.
  Both cost far more than the compressions alone. A one-shot path for 32-,
  64- and 80-byte inputs in the accelerator package is the first thing to
  try.
- **Optimizing for speed buys 3%.** The Makefile default optimizes for size.
- **The commitment costs two thirds as much as the headers.** A chain proof
  that only reports the tip would skip it. A client that wants single headers
  later needs it.

## Proved on a CPU

Measured on an Apple M4 Max with 16 cores and 128 GB, macOS 27.2, through
go-zkvm's host library at the pinned RISC Zero fork. The prover is the local
CPU prover at its default segment size. Development mode is off.

```sh
experiments/chainproof/prove.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF \
  HOST_LIBRARY RISC0 cpu OUT_DIR
OUT_DIR/prove -verify -lib HOST_LIBRARY \
  -image aa7d8c8135569d4d31e54bf042f0951ac5f20ff8a5498a92a7a15631c90472ed \
  -fixture experiments/chainproof/testdata/epoch-484-headers.bin \
  -receipt experiments/chainproof/testdata/epoch-484.receipt
```

| Measurement | Result |
| --- | ---: |
| User cycles, as the host counts them | 5,362,522 |
| Segments | 6 |
| Prove wall time, succinct receipt | 430.5 s |
| User cycles per second | 12,455 |
| Prover process peak resident memory | 10.7 GB |
| Borsh receipt including the 104-byte journal | 223,383 B |
| Proof seal | 222,668 B |
| Verification | 12.5 ms |

- **The receipt is the size of the 16-header one.** A succinct receipt does
  not grow with the statement. Six segments fold into the same 222,668-byte
  seal that three did. [16-header receipt](../headerproof/measurement.json)
- **Rejections.** The verifier rejects an expected journal that differs in
  any of its five fields, and another image ID. The guest halts with status
  1 and no journal when one nonce byte of the fixture changes. The prover
  command checks both before it writes the receipt, and the verify command
  repeats the first in a fresh process. A receipt with one seal byte flipped
  by hand also failed verification.
- **The prover did not use the GPU.** At the pinned revision the segment and recursion
  provers pick CUDA when built with that feature and the CPU otherwise. The
  Metal branches are commented out, and the `metal` cargo feature is an
  alias for `prove`. GPU utilization for the whole machine stayed between 0
  and 19% in 208 samples during this run, the level of the desktop alone,
  and the linked host library holds no symbol from the Metal layer. An
  earlier edition said the process opened no GPU client in those samples.
  That check matched the wrong field and could not have found one. The
  forced-CPU run below repeats it by process ID.
  [Segment prover selection](https://github.com/Roasbeef/risc0/blob/2da8bf6dff33cbb6e148d5f3b9b639929a582d7c/risc0/circuit/rv32im/src/prove/mod.rs#L45-L58) ·
  [Upstream report, R0METAL](../../raw/sources.md)
- **The rate is not comparable with the Xeon run's.** By the same division
  the 16-header receipt proved at 603 user cycles per second on four Xeon
  cores. That statement is thirty-three times smaller and used 2^17-cycle
  segments, so fixed recursion work weighs more in it.
- **Build note.** On macOS 27.2 with Xcode 27.2, build the host library with
  `CARGO_PROFILE_RELEASE_STRIP=none`. The default strip step writes a
  library that the loader rejects with `mis-aligned LINKEDIT string pool`.

## Proved on a hybrid Metal lane

Branch `metal-hybrid-v3.1.0` of the RISC Zero fork, one commit past the pin
at `fad24fe19797`, adds a segment prover for Apple Silicon. Transforms,
Merkle hashing and FRI run on the GPU through the generic Metal layer that
`risc0-zkp` still builds. Witness generation, accumulation and the check
polynomial run the CPU prover's C++ kernels on the same shared-memory
buffers. The recursion prover is unchanged. The branch is published at
`Roasbeef/risc0`.

```sh
experiments/chainproof/prove.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF \
  HOST_LIBRARY RISC0 metal-hybrid OUT_DIR
RISC0_FORCE_CPU_PROVER=1 experiments/chainproof/prove.sh GO_ZKVM TINYGO \
  PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY RISC0 cpu OUT_DIR
```

Same machine, guest, image ID and segment count as the CPU proof.

| Lane | Host library built from | Prove time | User cycles per second | Peak memory |
| --- | --- | ---: | ---: | ---: |
| CPU | Pin `2da8bf6dff33` | 430.5 s | 12,455 | 10.7 GB |
| CPU, forced by `RISC0_FORCE_CPU_PROVER` | Branch `fad24fe19797` | 427.7 s | 12,538 | 10.7 GB |
| Hybrid Metal | Branch `fad24fe19797` | 247.7 s | 21,651 | 8.5 GB |

- **1.74 times the pinned CPU proof and 1.73 times the same library forced
  onto the CPU.** One run per lane. The two CPU runs differ by 0.7%.
  [Forced-CPU receipt](proof-forced-cpu.json)
- **Three later hybrid runs took 253.5 to 261.4 seconds, 1.65 to 1.70 times
  the CPU proof.** They are in the back-to-back table below. The CPU proof
  was not rerun in that session, so those ratios divide by a run from two
  days earlier. The projections in this document use the 247.7-second run,
  the fastest of the four.
- **The library for the 247.7-second run was built from the working tree
  13 seconds before that tree was committed as `fad24fe19797`.** The script
  did not yet refuse an uncommitted checkout. The later hybrid runs use a
  rebuild from a clean checkout of the commit.
- **The receipt verifies with the unmodified verifier.** A fresh process
  loading the CPU-only library built from the pin accepts the hybrid lane's
  receipt for the same image ID and journal. The hybrid receipt is not
  checked in. Its measurement records its hash.
- **The GPU is busy in about 15% of the samples.** Utilization for the whole
  machine reached 83 to 99% in 17 of 115 samples, in six groups, one per
  segment. The rest of each segment is the C++ circuit kernels on the CPU.
- **The forced-CPU run opened no GPU client.** None of 203 samples of the
  I/O registry, matched by process ID, shows one. The same check on the
  circuit crate's prover tests finds a client in 49 of 50 samples on the
  Metal lane and in none of 66 with the CPU forced.
- **Tests.** The 18 tests that compare the generic Metal layer with the CPU
  layer pass at the pin on this machine. The circuit crate's 53 prover
  tests, which prove a segment and verify its seal, pass on both lanes.

## Check polynomial on Metal

Commit `8960149a0a03` on the same fork branch moves the check polynomial,
`eval_check`, to the GPU. The fork's build script translates the generated
CUDA sources for that step into one Metal source, and the prover compiles
it for each segment, so the build needs no Xcode Metal toolchain for this
kernel. The first compilation took about 20 minutes. The system caches the
result, and creating the prover's Metal objects then takes 6 ms per
segment.

| Measurement | CPU kernel | Metal kernel |
| --- | ---: | ---: |
| `eval_check` at a 2^20 segment, machine cool | 25.9 s | 13.2 s |
| The same, machine at thermal state "fair" | 37.3 to 46.0 s | 26.0 to 27.6 s |

Both rows come from the fork's ignored test `eval_check_time` with
`EVAL_CHECK_PO2=20`. It runs the CPU kernel and then the Metal kernel on
the same random inputs and requires equal outputs. These and the per-phase
figures below are session measurements: the fork holds the test, and no
file in this tree records its output. In a hybrid proof from a build with
phase timing added, which took 246 seconds, the CPU kernel took 25.1 to
27.6 seconds in each of six segments, 155 seconds in all, while witness
generation and accumulation took under a second. If the Metal step held
13.4 seconds per segment that proof would take about 171 seconds. That is
a projection, and no run reached it.

### Both lanes back to back

Six runs of `prove.sh` on 2026-11-29 UTC, in this order, with the lane
libraries built once beforehand. A wrapper waited for the machine to report
thermal state "nominal" before each run and logged
`ProcessInfo.thermalState` and `pmset -g batt` before and after it. Every
run ended at "fair". The machine was on a 61 W adapter in the automatic
power mode with its battery charging from 45% to 57%.
[State log](backtoback/state.txt)

| Run | Lane | Idle since the last proof | Prove time | User cycles per second | Peak memory |
| ---: | --- | ---: | ---: | ---: | ---: |
| 1 | Full Metal | First of the session | 205.7 s | 26,067 | 3.5 GB |
| 2 | Hybrid | 3 min | 255.1 s | 21,019 | 8.5 GB |
| 3 | Hybrid | 3 min | 261.4 s | 20,515 | 8.5 GB |
| 4 | Full Metal | 4.5 min | 243.8 s | 21,992 | 3.5 GB |
| 5 | Hybrid | 11 min | 253.5 s | 21,158 | 8.5 GB |
| 6 | Full Metal | 10 min | 254.1 s | 21,106 | 3.5 GB |

Run 1 began 23 seconds after a one-minute build of the hybrid library and
was the first proof on the machine in about four hours. A 14-second proof
of the 16-header guest ran at the start of the gap before run 5.

- **Full Metal is 0 to 24% faster than hybrid, and only the full Metal
  lane slowed.** Its first run is 2.09 times the CPU proof. Its last is
  1.69 times, within 1% of the hybrid run before it. The three hybrid runs
  stay within about 3% of each other, and the fastest of them was the
  fifth run of the session.
- **The cause was not measured.** The same library and guest produced all
  three full Metal times. Ten idle minutes did not bring the first one
  back, and the thermal state read "nominal" before each run. Power draw
  and GPU frequency were not sampled, since that needs root. An
  instrumented run on 2026-11-28 showed the Metal step slowing from 13.6 to
  29.4 seconds across the six segments of one proof, so the step itself
  varies. The order also confounds the comparison: the only run on a
  machine that had not just proved was a full Metal one.
- **The reported peak falls from 8.5 GB to 3.5 GB.** That is the resident
  size `getrusage` reports. Both lanes allocate the same shared buffers,
  and what the count leaves out on the full Metal lane was not examined.
- **Every receipt verifies with the unmodified verifier.** A fresh process
  loading the CPU-only library built from the pin accepts all six. The
  receipts are not checked in. Each measurement records its receipt's hash.
- **No whole proof ran at the step-level rate.** The 2.5 times projection
  assumed the Metal step holds its isolated time. The fastest proof was 35
  seconds over it. Settling why needs phase timing with power and GPU
  frequency sampled during the run, under the full-size charger and the
  high power mode, or another machine.
- **A different field multiply did not help.** A Montgomery product built
  from 32-bit high multiplies gave identical outputs and ran one stage in
  0.85 seconds where the 64-bit form takes 0.49.

[Run 1](backtoback/1-metal.json) · [2](backtoback/2-metal-hybrid.json) ·
[3](backtoback/3-metal-hybrid.json) · [4](backtoback/4-metal.json) ·
[5](backtoback/5-metal-hybrid.json) · [6](backtoback/6-metal.json)

## The full header step

The step is the statement a recursive proof of the chain would repeat. A
state holds what the rules for the next header depend on, and `Extend`
applies a run of headers to it. Each header has to link to the tip, meet the
version floor for its height, carry the target the retarget rule gives, have
a timestamp above the median of the last eleven, and hash at or below the
target. The step adds each block's
work to a 256-bit chainwork and appends each block hash to a Merkle
commitment. The arithmetic is four 64-bit limbs with no `math/big`, so the
guest does not link it.
[State and rules](state.go) · [256-bit arithmetic](u256.go) ·
[Tests](state_test.go)

| State field | Bytes | Why the next header needs it |
| --- | ---: | --- |
| Tip hash and height | 36 | The link, and where the epoch boundary falls |
| Chainwork, big-endian | 32 | Tip selection |
| Compact target and the epoch's first timestamp | 8 | The next retarget |
| Last eleven timestamps, one slot per height mod 11 | 44 | Median time past |
| Largest timestamp applied | 4 | The verifier's clock check |
| Leaf count and one peak per set bit of it | 4 + 32 each | The header commitment |

A step journal is the eight-byte tag `BTCMAIN3`, the step guest's image ID,
the SHA-256 of the first encoded starting state and the encoded ending state.
For one or two epochs from a fresh anchor that is 392 bytes. At height
977,759 from genesis the state alone is 608 bytes with 15 peaks.

- **A first step takes a starting state.** The guest does not check that
  state against anything. The journal names its digest, and a verifier
  accepts only a digest it pins.
- **A later step takes the journal before it.** It verifies a receipt for
  that journal and continues from the state it ends at. There is no separate
  starting state, so the two cannot differ. The first starting digest
  carries over.
- **The image ID is an input.** A guest cannot hold its own ID. A later step
  requires the earlier journal to name the ID it verifies the receipt
  against. The final verifier requires the journal to name the ID the last
  receipt verifies against. Together these mean one guest ran every step.
- **One commitment over all block hashes.** The peaks fold to the same root
  `Root` gives for the same leaves, so the probe's openings work unchanged
  with the leaf count. A step can end anywhere in an epoch. The brief had
  proposed a root per epoch under a second structure. By the same
  arithmetic both open a header with at most 20 siblings at the chain's
  height, 640 bytes, and this one has a single structure to check.
- **No timestamp ceiling in the guest.** The rule that a block is not too
  far in the future needs a clock. The state reports the largest timestamp
  it applied and the verifier compares that with its own.
- **The median needs no sort.** Bitcoin Core takes the element at index
  count/2 of the sorted timestamps. A timestamp is above it exactly when
  more than count/2 of them are smaller, so the step counts. The test
  compares that with a sort for every count from one to eleven.
- **Version floors.** Headers need version two from height 227,931, three
  from 363,725 and four from 388,381, the heights btcd uses for BIP 34, 66
  and 65. Versions compare as signed integers.
  [BTCDPARAMS](../../raw/sources.md)
- **Stricter than Bitcoin Core in one place.** The step rejects a compact
  target with a size below three bytes, which Core would accept and mainnet
  has never used.

### Every mainnet header, natively

```sh
go -C experiments/chainproof run ./chain -data /path/to/headers \
  -out /tmp/chain.json -fixtures /tmp/fixtures
diff /tmp/chain.json experiments/chainproof/chain.json
```

The command fetches block-dn's ten bulk header files, 78.2 MB, into the data
directory when they are missing, and runs the step from the genesis header to
height 977,759. It took 0.32 seconds on the M4 Max with the version floors, a session measurement
from the command's log that the receipt does not hold. Nothing in the files is
trusted: the first header has to hash to the genesis hash and the last to
the hash the filter floor experiment pins. [Receipt](chain.json) ·
[Command](chain/main.go)

- **Every retarget reproduces the chain's own target.** The step computes
  the target at each of the 484 boundaries and compares it with the next
  header. A wrong rule would stop at the first boundary it gets wrong.
- **The chainwork equals Bitcoin Core's at three heights.** Releases 28.0, 29.0 and 30.0
  each publish an assume-valid block and a minimum chainwork taken from
  the same block. At heights 856,760, 886,157 and 912,683 the step's tip
  hash and chainwork equal both values. The command also keeps a second sum
  with `math/big` and its own target decoding, and compares it at each of
  those heights, at the anchor and at the tip. Past height 912,683 the
  chainwork rests on that second sum and on the retargets.
  [Published values](../../raw/sources.md)
- **The fixtures come from the same run.** `-fixtures` writes the headers of
  epoch 483, the eleven headers that end at heights 973,727 and 975,743, one
  16-byte record per retarget boundary and the first twelve headers of the
  chain. The native tests read
  them and the receipt, so they need no download.

### What the native tests reject

The tests build the state at height 975,743 from its eleven context headers,
the chainwork in the receipt and the first timestamp of epoch 483, then
apply epoch 484. The retarget at 975,744 moves the target from `1701e5ac` to
`17021673`.

| Case | What changes | Headers intact |
| --- | --- | --- |
| Parent substitution | One byte of the first header's parent hash | No |
| Retarget substitution | The first header's compact target | No |
| Timestamp of one | The first header's timestamp | No |
| Invalid proof of work | The first header's nonce | No |
| Chainwork overflow | The starting chainwork is 2^256 - 1 | Yes |
| Wrong retarget | The epoch's first timestamp moves ten minutes, either way | Yes |
| Wrong retarget | The closing epoch's last timestamp moves ten minutes | Yes |
| Wrong retarget | The previous target is replaced by the new one | Yes |
| Median time past | The other ten timestamps equal the header's own | Yes |
| Another tip | One byte of the starting tip hash | Yes |

The first five are the witnesses the 16-header experiment rejects, less its
timestamp ceiling, which moved to the verifier. Four of them change a
header, which also changes its hash, so they cannot show which rule
rejected. The cases with intact headers can: only the named rule sees a
difference. A timestamp one above the median is accepted. One second of
error in the epoch's first timestamp is not rejected at this boundary,
because the compact encoding keeps only the top three bytes of the target
and rounds it away.

- **Each rule was removed once.** 23 hand-written changes to `state.go` and
  `u256.go`, such as dropping the link check, halving a clamp or removing
  the cap at the limit, were each run against the tests. 22 fail. The last
  rewrites an index to an equal value. This was a session check with no
  checked-in command. It predates the version floors and the joined journal,
  and was not repeated for them.
- **The arithmetic has a second implementation.** The tests compare the
  retarget, the work per block and the compact encoding with `math/big`
  versions on 45,000 random inputs, the 484 mainnet boundaries and both
  clamps.

### Cycles for the step

`cycles.sh` builds a second guest that reads a starting state and a run,
calls the same `CheckFirst` and commits the journal. The host compares the
journal with the native one. These are first steps. A step with a
predecessor needs a receipt, so the [joined proof](#two-joined-epochs)
counts that one. [Receipt](step-cycles.json) ·
[Guest](stepguest/main.go)

| Phase | TinyGo `-opt=z` | TinyGo `-opt=2` |
| --- | ---: | ---: |
| Read 44 bytes of fixed input, 128 of state and 161,280 of headers | 137,691 | 137,635 |
| The step over 2,016 headers | 5,938,304 | 6,362,117 |
| per header | 2,946 | 3,156 |
| Total | 6,076,084 | 6,499,840 |

- **The missing rules cost 15%.** The reduced run spent 5,161,526 cycles on
  the same hashing and commitment at `-opt=z`. The step adds 385 per
  header for the version, the median, the chainwork and the state. Before
  the version floors and the new journal it took 5,901,846, 0.6% less.
- **Optimizing for speed costs 7% here.** It saved 3% on the reduced run.
  The cause was not examined.
- **A sorted median cost 7% more.** The first version sorted the eleven
  timestamps for each header and took 6,341,672 cycles. That figure is a
  session measurement.
- **Seven inputs halt without a journal.** The host runs the guest on seven
  of the cases above, with each build. The executor exits cleanly when a
  guest halts with status 1, so the host's evidence is an empty output. An
  accepting guest prints its journal and a panicking one prints the panic,
  and the host fails on either.

## Two joined epochs

[compose.sh](compose.sh) builds the step guest and makes three proofs. It
takes the same inputs as `prove.sh`. [Measurement](compose.json) ·
[Prover](compose/main.go)

```sh
experiments/chainproof/compose.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF \
  HOST_LIBRARY RISC0 metal-hybrid OUT_DIR
RISC0_DEV_MODE=0 OUT_DIR/compose -verify -lib HOST_LIBRARY \
  -image e06820b5c640e70f2c011a3d10fad58e89fcc5bdcc92c112aa47e8c82787cb86 \
  -data experiments/chainproof \
  -receipt experiments/chainproof/testdata/step-484.receipt
```

The three proofs ran once, in this order, on the hybrid Metal lane of an
Apple M4 Max, on 2026-11-30 UTC.

| Proof | User cycles | Segments | Prove time | Receipt |
| --- | ---: | ---: | ---: | ---: |
| Epoch 483, first step from the anchor at 973,727 | 6,112,228 | 7 | 343.0 s | 223,959 B |
| Epoch 484 from the same state with no predecessor, the control | 6,113,081 | 7 | 363.8 s | 223,959 B |
| Epoch 484 joined to the epoch 483 receipt | 6,147,956 | 7 | 421.2 s | 223,959 B |

- **The receipt does not grow.** The joined receipt is the size of the one
  it verifies. Its journal starts at the anchor before epoch 483 and ends at
  height 977,759. The commitment covers 4,032 block hashes.
- **Joining adds 34,875 user cycles** over the control.
- **The added time is not well measured.** The joined proof took 57.4
  seconds longer than the control. The control took 20.8 seconds longer than
  the epoch 483 proof, with 853 more cycles. Times rose through the run, and
  the cause was not measured. Light work, including Cargo dependency
  resolution and script checks, ran on the machine during the proofs. It was
  on a 60 W adapter in the automatic power mode with its battery at 16% to
  19%. Treat 57.4 seconds as one sample that includes this drift.
- **The peak of 9.7 GB resident memory covers all three proofs.**
- **The unmodified library accepts the joined receipt.** The CPU library
  built from the pin at `2da8bf6dff33` verified it in a fresh process in
  15.9 ms, a session measurement. The verifier pins the image ID and the
  anchor and takes the journal from the receipt. It rejected epoch 483's
  receipt in place of the joined one, and refused to run in development
  mode.

Before the control and joined proofs, the executor ran the second step on
six bad inputs. The first four pass every native check, so only the missing
receipt stops them.

| Input | Result |
| --- | --- |
| No predecessor receipt | No receipt found to resolve the assumption |
| The predecessor and the input both name another image | Same |
| The predecessor has another start | Same |
| The predecessor has more chainwork | Same |
| Only the input names another image | The guest halts with status 1 |
| The headers skip a block | The guest halts with status 1 |

The verifier rejects another image ID and another pinned start. The
`RejectedClaims` list in `compose.json` also has seven changed expected
journals. The library compares an expected journal after it verifies the
proof, so those seven do not test the proof. `-verify` does that separately.
The receipt holds the journal twice. The command changes the tag, image ID,
starting digest, tip, height, chainwork or last peak in both copies, so the
copies still agree. Each forged receipt fails in the library, because its
claim no longer matches the hash the proof outputs.

A guest that panics also exits with status 1 and no journal. The last two
rows of the table cannot tell that from a deliberate halt. The native
statement rejects both inputs. A distinct exit status would change the image
ID, so it waits for the next guest change. The native tests recompute the journals in `compose.json`
and hash the two stored receipts. They do not verify a proof.

A predecessor that ends at another state is not in the table, because a
later step has no second state to disagree with.

- **Steps joined this way run in order.** go-zkvm's host takes the
  predecessor's finished receipt as an input, so epoch N waits for epoch
  N - 1. More GPUs do not shorten that chain. The
  [tree](#a-tree-of-proofs) below proves epochs in parallel and joins them.

## On rented GPUs

Four rented pods, each with one GPU, ran the same step guest on 2026-11-30
UTC. Every joined, full-chain and completed tree receipt was copied to the
M4 Max and verified there with the unmodified CPU library. The
`local-verify.log` files hold those results. Every table of results in this
section comes from the logs in [gpu/runs](gpu/runs), and
[summary.json](gpu/summary.json) is computed from them. Other figures are
marked as session results, or say what they come from. A test recomputes it
and checks the two receipts in [gpu/receipts](gpu/receipts) against their
logs. [Summary program](gpu/main.go) · [RunPod steps](RUNPOD.md)

```sh
go -C experiments/chainproof run ./gpu -runs gpu/runs
go -C experiments/chainproof test ./gpu
```

`compose-cuda.sh` wrote each run's `compose.json` and `gpu.csv`.
`provechain` wrote `steps.jsonl`, the `worker-N.jsonl` files and its part of
the `worker-N.log` files. Scripts outside this repository wrote
`tree/summary.csv`, the other GPU samples, the `local-verify.log` files and
the raw files behind each `machine.json`. They also started the runs.
`-import` copied all of these logs and wrote `machine.json`. The raw files
are not checked in, so only the copied logs can be checked here. The
[RunPod guide](RUNPOD.md#7-prove-the-chain-or-a-tree) gives the commands
that the scripts ran for the full chain and the trees.

**These results compare whole pods, not GPUs.** Each pod had another CPU and
another CPU limit. In the three-proof runs, the mean GPU use was
between 21% and 58%, so the CPU or another step may limit it. Which one was
not measured. Costs are the GPU's hourly price multiplied by the time. They
leave out setup and storage. Storage was about $0.02 an hour, a session
reading.

### One joined proof

Each pod made the three proofs of `compose-cuda.sh` three times: epoch 483,
epoch 484 alone, and epoch 484 joined to epoch 483. Times are means of three
runs. GPU use is each run's mean over one-second samples, which include the
checks between proofs.

| GPU | CPU, with its limit | Epoch 483 | Epoch 484 alone | Joined | GPU use | Price per hour | GPU cost per joined proof |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| RTX 4090 | Ryzen 9 7950X, 13 CPUs | 9.50 s | 9.11 s | 9.40 s | 49–58% | $0.89 | $0.0023 |
| RTX 5090 | EPYC 7543, 12 CPUs | 11.07 s | 10.17 s | 10.62 s | 21–47% | $1.39 | $0.0041 |
| H100 | Xeon Platinum 8468, 17 CPUs | 12.67 s | 12.44 s | 12.42 s | 35–42% | $4.39 | $0.0151 |
| H200 | Xeon Platinum 8562Y+, 13 CPUs | 12.19 s | 11.77 s | 11.96 s | 42–51% | $5.29 | $0.0176 |

- The limits are the whole CPUs the build used. The 5090 was built with CUDA
  12.8.93 and the others with 12.4.131. The host library took 5.4, 22.4,
  13.6 and 9.2 minutes to build, in table order.
- One prover peaked at 13,288 to 13,352 MiB of GPU memory on the 4090 and at
  14,191 to 14,901 MiB on the others. The sampler reads once a second and
  can miss a higher peak.
- The joined proof costs little more than the same epoch alone. On the 4090,
  the mean difference was 0.29 s, inside the spread between runs.

### Every header in one receipt

The `provechain` command proves the 485 epochs in order from genesis. Each
step verifies the receipt before it. The 4090 proved the whole chain once.

| Measure | Result |
| --- | --- |
| Heights | 1 to 977,759, from the genesis header, in 485 steps |
| Time | 4,594 s, or 76.6 min. Steps took 9.47 s on average |
| User cycles | 2,978,918,361, at 648,499 per second of step time |
| GPU | 64% mean use, 13,380 MiB peak, sampled every five seconds |
| Receipt | 224,535 B |
| GPU cost | $1.14 at $0.89 an hour, or $0.38 per billion cycles |

The native run in [chain.json](chain.json) pins the end: the height, tip,
chainwork and state digest. `-verify` requires them, along with the pinned
image ID and genesis. In session runs the stock library took 14 to 17 ms to
verify the receipt. It rejected five forged receipts, each with another
image ID, start, tip, height or chainwork, changed in both copies of the
journal.

A run can be stopped and continued. In a session test on the pod, the
process was killed during a proof. The next run dropped the torn log line
and resumed, and it refused to resume from a changed receipt.

### A tree of proofs

Each epoch can be proved from its own natively computed starting state. The
[join guest](joinguest/main.go) then verifies two neighbors and commits one
journal for both, and repeats until one receipt is left.
[Design](../../docs/header-proof-architecture.md)

On the 4090, one prover took 84.6 and 83.0 seconds for a tree of eight
epochs, 476 to 483, and seven joins. Epochs took 9.16 and 9.00 seconds on
average. Joins took 1.25 and 1.23 seconds, about 14% of an epoch. The root
receipt is 224,599 B. In the first run, all five joins with missing or
repeated receipts were refused. A session tool changed eight fields in each
completed root, and the stock library rejected each change. On the M4 Max's
hybrid Metal lane, one join of epochs 483 and 484 took 42.7 seconds and
242,440 cycles, also a session run.

[build-chain.sh](build-chain.sh) builds both guests and `provechain`. It
takes the pinned inputs of `prove.sh`. The guests have to match these image
IDs, which `provechain` checks before it proves.

```sh
STEP=e06820b5c640e70f2c011a3d10fad58e89fcc5bdcc92c112aa47e8c82787cb86
JOIN=42ef4812cc190a7e44fc4c61321ddce969ebf343fa5ab3abc64510134f5470ee
experiments/chainproof/build-chain.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE \
  KERNEL_ELF OUT_DIR
export RISC0_DEV_MODE=0

# Every header, in order. It resumes if OUT_DIR/full has a log.
OUT_DIR/provechain -lib HOST_LIBRARY -guest OUT_DIR/step.bin -image "$STEP" \
  -data HEADER_DIR -chain experiments/chainproof/chain.json \
  -out OUT_DIR/full

# A tree of eight epochs, with one worker.
OUT_DIR/provechain -tree -lib HOST_LIBRARY -guest OUT_DIR/step.bin \
  -join-guest OUT_DIR/join.bin -image "$STEP" -join-image "$JOIN" \
  -data HEADER_DIR -chain experiments/chainproof/chain.json \
  -first-epoch 476 -epochs 8 -worker 0 -workers 1 -out OUT_DIR/tree

# Verify the two checked-in receipts with a CPU library.
OUT_DIR/provechain -lib HOST_LIBRARY -image "$STEP" -data HEADER_DIR \
  -chain experiments/chainproof/chain.json \
  -verify experiments/chainproof/gpu/receipts/full-chain.receipt
OUT_DIR/provechain -lib HOST_LIBRARY -image "$STEP" -join-image "$JOIN" \
  -data HEADER_DIR -chain experiments/chainproof/chain.json \
  -first-epoch 476 -epochs 8 \
  -verify experiments/chainproof/gpu/receipts/tree-476-483.receipt
```

`HEADER_DIR` holds the bulk files `headers-0.bin` to `headers-900000.bin`.
The command compares their hash with `chain.json`. The join tests run
natively. They check that three tree shapes give the journal of one step
over the same headers, and they reject children that do not meet or name
other images. The GPU pods did not prove a tree of the whole chain.

### Provers sharing one GPU

Each H100 and H200 ran one tree of eight epochs for each worker count,
twice. The runs went up from one worker and back down. Times are means of
the two runs.

| Pod | Workers | Tree time | Epoch, mean | Join, mean | GPU use | Peak memory | GPU cost per tree |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| RTX 4090 | 1 | 83.8 s | 9.08 s | 1.24 s | 60–64% | 13,348 MiB | $0.021 |
| H100 | 1 | 115.5 s | 12.23 s | 1.76 s | 41–43% | 14,889 MiB | $0.141 |
| H100 | 2 | 94.7 s | 20.61 s | 2.63 s | 66–67% | 29,647 MiB | $0.116 |
| H100 | 4 | 82.5 s | 35.83 s | 3.66 s | 80–83% | 59,242 MiB | $0.101 |
| H200 | 1 | 105.8 s | 11.30 s | 1.70 s | 43–50% | 14,893 MiB | $0.155 |
| H200 | 2 | 89.9 s | 19.50 s | 2.52 s | 70–71% | 29,641 MiB | $0.132 |
| H200 | 4 | 78.9 s | 34.32 s | 3.49 s | 81–82% | 59,226 MiB | $0.116 |
| H200 | 8 | 74.7 s | 64.48 s | 3.53 s | 86–89% | 118,290 MiB | $0.110 |

- **More workers help less each time.** Four workers finish the tree 1.40
  times as fast as one on the H100. Eight finish it 1.42 times as fast as
  one on the H200, and 1.06 times as fast as four. Each worker proves more
  slowly as the GPU gets busier. Eight epochs are few, so the joins at the
  end leave some workers idle.
- **The 4090 had the lowest cost by a wide margin.** The fastest H200 tree
  was 12% faster and cost 5.3 times as much. The H100's best tree took about
  as long as the 4090's and cost 4.9 times as much.
- **Two workers did not fit on the 4090.** All four runs with two or three
  workers failed, and at least one worker in each reported that the GPU was
  out of memory. One of the runs shows 900 seconds, because
  worker 1 failed at once and worker 0 waited for its receipts until a time
  limit.
- **The 5090 has no tree results.** Its scripts stopped before the first
  proof and the pod was deleted at its deadline. Whether two workers fit in
  its 32,607 MiB, a session reading, is unknown.
- **More than one GPU was not tried.** The program splits the nodes on a
  level by number, so a level with fewer joins than workers leaves some
  idle.

### What it would cost

These are projections. None includes storage, setup, failed runs or moving
data.

| Plan | Time | GPU cost | Grade |
| --- | ---: | ---: | --- |
| In order on one 4090 | 76.6 min | $1.14 | Measured |
| In order on one 5090 | 86 min | $1.99 | Projected from the joined proof |
| In order on one H100 | 100 min | $7.34 | Projected from the joined proof |
| In order on one H200 | 97 min | $8.52 | Projected from the joined proof |
| Tree on one 4090, one worker | 85 min | $1.26 | Projected from eight epochs |
| Tree on one H100, four workers | 83 min | $6.10 | Projected from eight epochs |
| Tree on one H200, eight workers | 75 min | $6.66 | Projected from eight epochs |

The tree rows multiply the eight-epoch time by 485/8. That counts seven joins
for every eight epochs, and leaves out about 60 of the 484 joins in a whole
tree. The assumption that would change these rows first is that a longer
tree keeps the same times.

With several 4090s, the proving work is 485 epochs at 9.08 s and 484 joins
at 1.24 s, or about 5,005 GPU-seconds. The host library took 326 s to build
on the 4090 pod. If every GPU builds its own copy:

- The builds cost as much as the proving at about 15 GPUs. At 15 GPUs, a run
  takes at least 11 minutes and costs about $2.45. One GPU takes 89 minutes
  and $1.32.
- No number of GPUs finishes sooner than the build plus one epoch and nine
  joins, about 5.8 minutes. A machine image with the library already built
  would remove most of that. Nobody has built one.

Both figures assume that the work splits evenly. The program here does not
split it that way, and nobody measured the time to start pods or copy
receipts between them.

A proof for every block's **filter** would cost far more than these headers.
The hashing model gives 40.9 million cycles for the basic filter of a busy
block. Mainnet had 1,486,765,769 transactions on 2026-11-26, about 1,521
per block against 4,199 in the model, so this scales the model by 0.362.
That is about 14.5 trillion cycles. At the 4090's rate they take about
6,200 GPU-hours and cost **about $5,500**. A created-only filter costs about
$2,200. Txids and Merkle trees, in both filters, cost about $2,100 of either
total, so do not add the two. These figures count only the hashing in the
model. They leave out parsing, SipHash, sorting, joins and earlier epochs'
different transaction mix, so they are too low as full costs. A
[filter guest](../filterproof/README.md#proofs-of-filter-a) has since proved
three blocks, which cannot price mainnet. The filter's cycle count would
change these figures first. No proof was priced for the archive, UTXO or
Lightning designs.
[Transaction totals](../../raw/sources.md) ·
[Filter model](../../docs/proof-wave.md#filter-derivation-model)

## Projection

Multiplying 2,652 cycles per header by the 977,760 headers through height
977,759 gives 2.6 billion cycles for this statement over the whole chain.
That is a projection. The missing rules add work per header, and early
epochs have the same header count as late ones, so the per-epoch figure
carries. Folding the epochs into one receipt adds recursion work that no run
here measured. At the measured CPU rate 485 epochs take about 58 hours on
this laptop before any folding, and about 33 hours on the hybrid lane.
Both are projections.

The full step costs 3,014 cycles per header with its read, which projects
to 2.9 billion cycles for the chain. The proved chain counts 2,978,918,361
user cycles, including the joins and the proof system's own work. If all
485 epochs took as long as the joined proof and ran in order, the chain
would take about 57 hours on the hybrid lane. At the first proof's time it
would take about 46 hours. Both are projections from single proofs in a run
whose times rose. The [GPU run](#every-header-in-one-receipt) proved it in
76.6 minutes instead.

An opening for one header under an epoch root is at most eleven siblings,
352 bytes, checked by the native tests for every index.

## Limits

- **The GPU results compare whole pods.** Each pod used a different CPU, and
  no run changed only the GPU. The logs record the pod's own times. Each
  GPU has one set of three proof runs. The tree runs were repeated once, and
  the whole chain was proved once.
- **One machine, three back-to-back runs per lane.** The CPU proof is one
  run from an earlier session. The full Metal time ranged from 205.7 to
  254.1 seconds for a cause that was not measured. The joined proof is one
  run, and its added time includes drift.
- **The Metal lanes have had one independent read and no upstream review.**
  They are a new prover file, a refactor of the CPU circuit layer and a
  source translator in the build script, selected by default on macOS
  arm64. Their receipts verify with the unmodified verifier, which is the
  check that matters for soundness. The generic Metal layer's dispatch
  does not check the command buffer's status, so a GPU error would surface
  only as a receipt that fails to verify.
- **The generic Metal kernels were not compiled by these builds.** The
  build took them from RISC Zero's local kernel cache, compiled in August
  2025 and keyed by source hash. A machine without that cache needs the
  Xcode Metal toolchain to build either lane.
- **The Apple results mostly use the reduced statement.** The step receipts
  and the GPU results prove the full step. The Apple lane comparisons use
  the reduced one.
- **The two-epoch receipt trusts an anchor.** It starts at height 973,727.
  Its verifier pins that block's hash, chainwork and epoch start. The
  full-chain receipt starts at genesis instead.
- **One source for the chain.** The whole-chain run reads one server's
  header files. The genesis hash, the tip hash and three published
  chainwork values bound what that server could have changed.
- **Two epochs.** Epoch 484 is the one the filter floor experiment fetched,
  pinned by its last hash. Epoch 483 comes from the bulk header files and
  links to it.
- **Unpinned build inputs.** The run used the TinyGo release compiler with
  the fork's target and runtime copied over it, as the 16-header measurement
  did, and a platform archive built from the fork's script. The proof used
  the macOS arm64 release of the same compiler.
