# What one epoch of headers costs a Go guest

Hashing, linking and target-checking the 2,016 headers of mainnet epoch 484
takes **3.16 million guest cycles**, 1,566 per header, with go-zkvm's SHA-256
accelerator. Committing to their block hashes with a Merkle root takes another
2.00 million. The whole run is 5.35 million cycles, about five times 2^20.
Proving it as one succinct receipt took **430.5 seconds on the CPU of an
Apple M4 Max**, 12,455 user cycles per second. RISC Zero 3.1.0 has no Metal
prover, so the proof did not use the laptop's GPU.
[Cycle receipt](cycles.json) · [Proof receipt](proof.json) ·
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
  alias for `prove`. During this run the process opened no GPU client in 208
  samples of the I/O registry taken two seconds apart.
  [Segment prover selection](https://github.com/Roasbeef/risc0/blob/2da8bf6dff33cbb6e148d5f3b9b639929a582d7c/risc0/circuit/rv32im/src/prove/mod.rs#L45-L58) ·
  [Upstream report, R0METAL](../../raw/sources.md)
- **The rate is not comparable with the Xeon run's.** By the same division
  the 16-header receipt proved at 603 user cycles per second on four Xeon
  cores. That statement is thirty-three times smaller and used 2^17-cycle
  segments, so fixed recursion work weighs more in it.
- **Build note.** On macOS 27.2 with Xcode 27.2, build the host library with
  `CARGO_PROFILE_RELEASE_STRIP=none`. The default strip step writes a
  library that the loader rejects with `mis-aligned LINKEDIT string pool`.

## Projection

Multiplying 2,652 cycles per header by the 977,760 headers through height
977,759 gives 2.6 billion cycles for this statement over the whole chain.
That is a projection. The missing rules add work per header, and early
epochs have the same header count as late ones, so the per-epoch figure
carries. Folding the epochs into one receipt adds recursion work that no run
here measured. At the measured CPU rate 485 epochs take about 58 hours on
this laptop before any folding, which is also a projection.

An opening for one header under an epoch root is at most eleven siblings,
352 bytes, checked by the native tests for every index.

## Limits

- **One proof, on a CPU.** No GPU prover ran. Composition of two receipts
  is unmeasured.
- **Reduced statement.** See "Not checked" above.
- **One epoch.** The fixture is the epoch the filter floor experiment
  fetched, from one source, pinned by its last hash.
- **Unpinned build inputs.** The run used the TinyGo release compiler with
  the fork's target and runtime copied over it, as the 16-header measurement
  did, and a platform archive built from the fork's script. The proof used
  the macOS arm64 release of the same compiler.
