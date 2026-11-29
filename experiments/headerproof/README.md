# Mainnet header work proof

This experiment targets [Fermion #10](https://github.com/Roasbeef/fermion/issues/10). A Go guest checks Bitcoin mainnet headers 32,256–32,271. The interval starts at the first mainnet retarget that changed the encoded target. Its pinned anchor is height 32,255.

The guest checks each header's previous-block hash, double SHA-256 proof of work against the prescribed target, strict median-time-past over the prior 11 timestamps, and an inclusive historical timestamp ceiling of 1,262,163,960 Unix seconds. Starting from the anchor's difficulty, it computes the mainnet retarget using the 14-day timespan, the fourfold adjustment clamp, the proof-of-work limit and compact rounding. Each accepted header adds `floor(2^256 / (target + 1))` to chainwork. The fixed profile admits a 64-bit work encoding and rejects overflow. The result is 138,621,868,538,656 total work and compact target `1d00d86a`.

The verifier obtains the accepted anchor hash, previous epoch start time at height 30,240, starting chainwork and timestamp ceiling independently. The eleven preceding headers in the witness supply median-time-past context. The guest links their hashes through the anchor so the pinned anchor also binds that window. The historical timestamp ceiling is a deterministic fixture parameter chosen one second after the final fixture timestamp. A live verifier needs its own clock policy and independently observed candidate tips. Header work, archive and filter construction, UTXO completeness, block-body consensus and recursive aggregation are separate proof statements.

## Public journal

The journal is 140 bytes. Integers use unsigned little-endian encoding. Block hashes are in Bitcoin wire order. The ordered interval commitment is one SHA-256 of the 16 concatenated 80-byte headers.

| Byte offsets | Field |
| --- | --- |
| 0–7 | Profile and network tag `BTCMAIN1` |
| 8–15 | Anchor and ending heights |
| 16–47 | Anchor block hash |
| 48–63 | Previous epoch start time, timestamp ceiling and starting work |
| 64–95 | Ending block hash |
| 96–107 | Ending work and retargeted compact target |
| 108–139 | Ordered interval commitment |

The host checks the complete journal against an independently derived known-answer vector and verifies the RISC Zero receipt under the guest image ID. The separate verify command consumes the serialized receipt, a trusted expected image ID and the embedded expected journal. It needs only the verifier library, with no guest binary or header fixture. The proof harness mutates the witness to trigger failures for linkage, compact target, both timestamp checks, work threshold and chainwork overflow. It also submits altered public journal fields with the valid receipt to exercise claim binding.

## Measured result

Two receipts are checked in for the same statement and the same 140-byte journal. The first was proved on 2026-11-26 with the SDK's earlier hash call, `zkvm.SumSHA256`, at go-zkvm `8f399329df5f`. The second was proved on 2026-11-29 after the guest moved to go-zkvm's `accel/sha256` package at `b301a319944e`. The guest binary changed, so the image ID changed with it. Both receipts verify in a fresh process against the unmodified RISC Zero v3.1.0 library built from `2da8bf6dff33`, each under its own image ID, with development mode disabled. In both runs all six invalid witnesses halted without a journal, and the verifier rejected the seven journal mutations and an alternate image ID.
[Earlier receipt](testdata/header-32256-32271.receipt) · [Earlier measurement](measurement.json) · [Accelerated receipt](testdata/header-32256-32271-accel.receipt) · [Accelerated measurement](measurement-accel.json) · [The same guest on the Metal lane](measurement-accel-metal.json)

| Measurement | `zkvm.SumSHA256` at `8f399329df5f` | `accel/sha256` at `b301a319944e` |
| --- | ---: | ---: |
| Image ID | `5da7ffc8…1eaf4d` | `e9e11667…195652` |
| Guest execution, as the host counts it | 162,751 user cycles | 92,614 user cycles |
| Segments | 3, with the segment size capped at 2^17 | 1, at the default segment size |
| Borsh receipt including journal | 223,455 bytes | 223,455 bytes |
| Proof seal | 222,668 bytes | 222,668 bytes |
| Machine | Intel Xeon Platinum 8573C, four cores | Apple M4 Max, 16 threads |
| CPU prove wall time | 270.055 seconds | 10.911 seconds |
| Prover process peak RSS | 1,514,616 KiB | 2,231,248 KiB |
| Verification inside the proving process | 18.6 ms | 10.6 ms |
| Fresh-process verification on the same machine | 22.0 ms | 10.7 ms |

- **The guest runs in 57% of the cycles.** The drop combines the new hash package with the newer go-zkvm revision. A session measurement in [the proof wave brief](../../docs/proof-wave.md#session-measurements) separates them: 154,425 cycles on the old call at the new revision and 83,953 with the package, both counted inside the guest before it commits. The host's 92,614 is consistent with that, since it also counts the commit and the halt.
- **The fresh-process times come from the run's output.** `run.sh` prints the time of its last step, which verifies the stored receipt in a new process. The measurement files do not hold it.
- **The proving times are not a comparison.** The machines, the thread counts and the segment sizes differ. The earlier run capped segments at 2^17 to fit four cores' memory, which is why it has three segments.
- **Raw headers are 1,280 bytes.** Either receipt is 174.6 times that. Dividing the receipt size by 80 bytes gives a byte parity point of 2,794 headers. A receipt plus a duplicate, separately transmitted journal is 223,595 bytes.
- **On the Metal lane the same guest proves in 7.359 seconds.** That is one run, as the CPU figure is. It used the fork's Apple Silicon prover at `8960149a0a03` on the same laptop, and the unmodified library verifies its receipt. [What that lane is](../chainproof/README.md#check-polynomial-on-metal)

These runs verified 16 headers. They establish neither proof cost for a larger interval nor mobile verifier performance. The earlier standard-library-only SHA-256 guest executed the same statement in 668,953 user cycles and eight segments. Its proof attempt reached the 420-second cap before producing a receipt.

## Reproduce

The input fixture comes from [Neutrino at `12dd53b6a09a`](https://github.com/lightninglabs/neutrino/tree/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8/testdata), cache `block-headers-mainnet-1-100_000.bz2` with Git blob `179e070a5cdd2fc1a9e340b97684eec27fa4f840`. The independent Python oracle checks links and proof of work from genesis, derives anchor work and the retarget with Python integers, checks the interval timestamps, and prints the journal used by the Go verifier.

```sh
python3 prepare_fixture.py PATH_TO_NEUTRINO_CACHE /tmp/rebuilt-headers.hex
cmp /tmp/rebuilt-headers.hex testdata/headers-32245-32271.hex
```

Use Go 1.24.4 and go-zkvm at `b301a319944e48a6498f8f84ddf680a6f4b23a1f`, with the RISC Zero v3.1.0 Go release at `2da8bf6dff33cbb6e148d5f3b9b639929a582d7c` and the TinyGo fork at `3a9a23f2679af76883390e73f6f362d6785e829e`. Build the platform archive, v1compat kernel and host library from those inputs. The measurement used the TinyGo 0.40.1 release compiler with the fork's target and runtime overlays, and built the guest with `-opt=z`. The guest hashes headers and the interval commitment through `accel/sha256`. The native reference uses the standard library. [Toolchain notes](../../docs/proof-wave.md#toolchain)

`RISC0` is the checkout the host library was built from, and `DEVICE` names what it proves on. The script records both and writes `OUT_DIR/measurement.json` and `OUT_DIR/header.receipt`.

```sh
./run.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY RISC0 cpu OUT_DIR
RISC0_DEV_MODE=0 OUT_DIR/headerproof verify UNMODIFIED_HOST_LIBRARY \
  e9e116670b5f29a8738fe89f677f1d2d4a3d91a2d43d410ce3da83b047195652 \
  testdata/header-32256-32271-accel.receipt
```

The image ID can depend on the build host. The accelerated receipt was built on macOS arm64, and the chain proof probe's guest came out 8 bytes longer there than on Linux. Verify a checked-in receipt against the image ID in its measurement.

The earlier receipt came from this experiment as it stood before the move, with go-zkvm at `8f399329df5fea25417d9f43f09d1818efd72469` and a prover library that set `builder.segment_limit_po2(17)` in `build_env_with_assumptions` in `host-core/src/lib.rs`, run with `RAYON_NUM_THREADS=4`. Its measurement file was assembled from that run's log. It still verifies:

```sh
RISC0_DEV_MODE=0 OUT_DIR/headerproof verify UNMODIFIED_HOST_LIBRARY \
  5da7ffc81d926ec9ea086fe1a3d2fba3a05ebcaee816add772d22c346c1eaf4d \
  testdata/header-32256-32271.receipt
```

The measurement compares raw 80-byte header storage with both the serialized receipt and the receipt plus a separately transmitted 140-byte journal. The Borsh receipt already carries the journal. The latter count gives an upper byte budget when the public statement is sent separately. The raw-header comparison excludes the trusted prior context on both paths. It also excludes a cached verifier and its parameters.
