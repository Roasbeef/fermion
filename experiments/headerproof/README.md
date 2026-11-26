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

The [serialized succinct receipt](testdata/header-32256-32271.receipt) verified in a fresh process against the unmodified ABI 3 RISC Zero v3.1.0 library, with development mode disabled. The [machine-readable measurement](measurement.json) records the image ID, file hashes and run parameters. All six invalid witnesses halted without a journal. Both the prover's verifier and the unmodified verifier rejected the seven journal mutations and an alternate image ID.

| Measurement | Result |
| --- | ---: |
| Raw interval headers | 1,280 bytes |
| Borsh receipt including journal | 223,455 bytes |
| Receipt plus a duplicate, separately transmitted journal | 223,595 bytes |
| Proof seal | 222,668 bytes |
| Guest execution | 162,751 user cycles across 3 segments |
| CPU prove wall time | 270.055 seconds |
| CPU prover process peak RSS | 1,514,616 KiB |
| Fresh-process verification on the same machine | 22.0 ms |

The measured receipt is 174.6 times the raw interval size. Dividing this specific receipt size by 80 bytes gives a byte parity point of 2,794 headers. This run verified 16 headers on an Intel Xeon Platinum 8573C with four CPU cores assigned. It establishes neither proof cost for a larger interval nor mobile verifier performance. The earlier standard-library-only SHA-256 guest executed the same statement in 668,953 user cycles and eight segments. Its proof attempt reached the 420-second cap before producing a receipt.

## Reproduce

The input fixture comes from [Neutrino at `12dd53b6a09a`](https://github.com/lightninglabs/neutrino/tree/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8/testdata), cache `block-headers-mainnet-1-100_000.bz2` with Git blob `179e070a5cdd2fc1a9e340b97684eec27fa4f840`. The independent Python oracle checks links and proof of work from genesis, derives anchor work and the retarget with Python integers, checks the interval timestamps, and prints the journal used by the Go verifier.

```sh
python3 prepare_fixture.py PATH_TO_NEUTRINO_CACHE /tmp/rebuilt-headers.hex
cmp /tmp/rebuilt-headers.hex testdata/headers-32245-32271.hex
```

Use Go 1.24.4 and the [go-zkvm PR #7 toolchain](https://github.com/Roasbeef/go-zkvm/pull/7) pinned at `8f399329df5fea25417d9f43f09d1818efd72469`. Its CI pins the RISC Zero v3.1.0 Go release at `2da8bf6dff33cbb6e148d5f3b9b639929a582d7c` and the TinyGo fork at `3a9a23f2679af76883390e73f6f362d6785e829e`. Build the platform archive, v1compat kernel and ABI 3 host library from those inputs. The local measurement used the TinyGo 0.40.1 release compiler with the fork's target/runtime overlays. Header and interval SHA-256 operations use the Go SDK's accelerated hash path inside the guest. The native reference uses the standard library.

The measured CPU prover used the ABI 3 host with one local memory setting. To reproduce it, insert `builder.segment_limit_po2(17);` immediately after `let mut builder = ExecutorEnv::builder();` in `build_env_with_assumptions` in `host-core/src/lib.rs` and build the prover library from that copy. Use the unmodified host library for an independent verification run.

```sh
RAYON_NUM_THREADS=4 ./run.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY OUT_DIR
RISC0_DEV_MODE=0 OUT_DIR/headerproof verify UNMODIFIED_HOST_LIBRARY \
  5da7ffc81d926ec9ea086fe1a3d2fba3a05ebcaee816add772d22c346c1eaf4d \
  testdata/header-32256-32271.receipt
```

The measurement compares raw 80-byte header storage with both the serialized receipt and the receipt plus a separately transmitted 140-byte journal. The Borsh receipt already carries the journal. The latter count gives an upper byte budget when the public statement is sent separately. The raw-header comparison excludes the trusted prior context on both paths. It also excludes a cached verifier and its parameters.
