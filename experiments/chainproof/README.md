# What one epoch of headers costs a Go guest

Hashing, linking and target-checking the 2,016 headers of mainnet epoch 484
takes **3.16 million guest cycles**, 1,566 per header, with go-zkvm's SHA-256
accelerator. Committing to their block hashes with a Merkle root takes another
2.00 million. The whole run is 5.35 million cycles, about five times 2^20.
Nothing here is proved. The run counts cycles in the RISC Zero executor so
the proving wave starts from a measured workload.
[Receipt](cycles.json) · [Proof wave brief](../../docs/proof-wave.md)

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

Only the `TinyGo` line should differ, and only on another platform.

The script needs Go 1.24.4, go-zkvm at `b301a319944e`, TinyGo 0.40.1 with the
fork's zkVM target and runtime at `3a9a23f2679a`, the platform archive and
`v1compat` kernel from the RISC Zero fork at `2da8bf6dff33`, and `r0vm` 3.1.0.
The brief lists the commands that produced each of those in a Linux x86-64
container. The tests need none of them. [Guest](guest/main.go) ·
[Statement](chainproof.go) · [Host](host/main.go)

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

## Projection

Multiplying 2,652 cycles per header by the 977,760 headers through height
977,759 gives 2.6 billion cycles for this statement over the whole chain.
That is a projection. The missing rules add work per header, and early
epochs have the same header count as late ones, so the per-epoch figure
carries. Folding the epochs into one receipt adds recursion work that no run
here measured.

An opening for one header under an epoch root is at most eleven siblings,
352 bytes, checked by the native tests for every index.

## Limits

- **No proof.** Proving time, segment count under a real prover, receipt
  size and verification time are unmeasured for this guest.
- **Reduced statement.** See "Not checked" above.
- **One epoch.** The fixture is the epoch the filter floor experiment
  fetched, from one source, pinned by its last hash.
- **Unpinned build inputs.** The run used the TinyGo release compiler with
  the fork's target and runtime copied over it, as the 16-header measurement
  did, and a platform archive built from the fork's script.
