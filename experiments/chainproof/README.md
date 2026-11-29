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
  chainwork. The journal is therefore not a header-validity claim. The pinned
  16-header experiment checks those rules on an early interval.
  [Header work proof](../headerproof/README.md)

```sh
go -C experiments/chainproof test -mod=readonly .
experiments/chainproof/cycles.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF R0VM OUT_DIR
diff OUT_DIR/cycles.json experiments/chainproof/cycles.json
```

The cycle fields matched on Linux x86-64 and macOS arm64. The `TinyGo` line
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

## Projection

Multiplying 2,652 cycles per header by the 977,760 headers through height
977,759 gives 2.6 billion cycles for this statement over the whole chain.
That is a projection. The missing rules add work per header, and early
epochs have the same header count as late ones, so the per-epoch figure
carries. Folding the epochs into one receipt adds recursion work that no run
here measured. At the measured CPU rate 485 epochs take about 58 hours on
this laptop before any folding, and about 33 hours on the hybrid lane.
Both are projections.

An opening for one header under an epoch root is at most eleven siblings,
352 bytes, checked by the native tests for every index.

## Limits

- **One machine, three back-to-back runs per lane.** The CPU proof is one
  run from an earlier session. The full Metal time ranged from 205.7 to
  254.1 seconds for a cause that was not measured. Composition of two
  receipts is unmeasured.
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
- **Reduced statement.** See "Not checked" above.
- **One epoch.** The fixture is the epoch the filter floor experiment
  fetched, from one source, pinned by its last hash.
- **Unpinned build inputs.** The run used the TinyGo release compiler with
  the fork's target and runtime copied over it, as the 16-header measurement
  did, and a platform archive built from the fork's script. The proof used
  the macOS arm64 release of the same compiler.
