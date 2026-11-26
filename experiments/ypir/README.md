# Single-server YPIR+SP recovery

This experiment runs the upstream YPIR+SP research artifact on one CPU and
recovers a proof-carrying directory record from Fermion's private-history demo.
The demo has synthetic transactions and an independently pinned manifest. The
experiment uses the same logical rows as the two-replica XOR demo, with a padded
database for the single-server artifact. Fermion's Go packages have no Rust or
FFI dependency.

## Run the experiment

Use Linux x86-64 with AVX-512F, BW and DQ, Git, Python 3, a C++ compiler,
`taskset`, Rustup and the Go version in `go.mod`. The runner checks upstream
commit `a73e550a469605c2fa23945a4d96c20fb2f4a839` and the compiler commit for
`nightly-2024-02-07`. Cargo resolves the upstream lockfile, including
Spiral at `6929441c6551769b7d099d3af3df347cde3bae7b`.

```sh
rustup toolchain install --profile minimal nightly-2024-02-07
ypir_work=$(mktemp -d)
FERMION_PIR_FIXTURE_DIR="$ypir_work/fixture" go test -mod=readonly -count=1 \
  ./cmd/fermion-pir -run '^TestExportDemoFixture$'
python3 experiments/ypir/run.py "$ypir_work/result" \
  --rows "$ypir_work/fixture/rows.bin" --row-bytes 704 --target 5 \
  --manifest "$ypir_work/fixture/manifest.json"
```

The runner saves `receipt.json` and raw upstream reports in the new result
directory. It checks out and builds upstream in a temporary directory. To use
an already installed copy of the pinned toolchain, pass
`--toolchain-bin /path/to/nightly-2024-02-07/bin`. Omitting the row and
manifest options runs a deterministic synthetic byte-recovery check.
[Demo fixture exporter](../../cmd/fermion-pir/export_test.go)

The first run uses the unmodified upstream driver with
`--is-simplepir 2048 28672 1 3`. The second uses the same parameters with the
fixed row fixture. The adapter replaces the driver's random database and
target selection, checks the decoded row against the input file, and passes
those recovered bytes to the Go verifier. Query generation, server
precomputation, response packing and decryption come from the same upstream
functions in both runs. Debug output and the fixture target are public.

## Fixture and verification

Each Fermion record holds 512 canonical archive bytes followed by six
32-byte Merkle siblings. The resulting 704-byte row is padded with 2,880
zero bytes to the artifact's minimum record width. The 36-row image has
25,344 bytes of proof-carrying input. The YPIR database has 2,048 physical
records at 3,584 bytes, or 7,340,032 bytes of encoded input. The remaining
2,012 records are deterministic SHAKE-256 filler. The server uses 16-bit
words for the 14-bit coefficients and holds additional preprocessing state.

The Go verifier checks recovered row 5 and its siblings against manifest
pin `7a7b6a56f900edb07a09d12444e509a44217ff78ce0d179d094e03713be671db`.
The verifier carries that pin independently of the input file. It checks the
expected script and recovers the directory's claim of fourteen events across
three event pages. Flipping one sibling byte must return `archive.ErrProof`.
This test authenticates that directory row under the pinned snapshot.

## Measured run

The November 25 (Pacific) run used Debian 13, Linux x86-64 on an Intel Xeon Platinum
8573C, and one pinned logical CPU. Both runs built from the same lockfile
with the pinned nightly and GCC 14.2. [Run receipt](receipt.json)

| Metric | Upstream random records | Fermion proved record |
| --- | ---: | ---: |
| Encoded database | 7,340,032 B | 7,340,032 B |
| Cold database construction | 49.452 ms | 52.443 ms |
| Cold server precomputation | 1,158 ms | 1,487 ms |
| Client offline upload and download | 0 B / 0 B | 0 B / 0 B |
| Online upload per query | 487,424 B | 487,424 B |
| Online download per query | 12,288 B | 12,288 B |
| Online server trials after warmup | 34, 33, 42 ms | 34, 35, 62 ms |
| Client query generation, first retained trial | 45 ms | 46 ms |
| Client decoding, first retained trial | under 1 ms | under 1 ms |
| Driver process wall time | 2.119 s | 2.873 s |

The recovered 704-byte record SHA-256 was
`d3f78b3c02744885101ce899564bb7fd4a380c305b29c1f1d409a6b2e571a964`,
which matched the independently exported clear row. The wall time includes the
warmup and all three measured trials. Fixture bytes and digests reproduce.
Cryptographic randomness and timing vary across runs.

## Scope of the measurements

The report separates client offline bytes, server preprocessing, online
request and response payload sizes, and online execution times. The upstream
request byte count accounts for the packed query and packing key. The response
counts the packed ciphertext bytes. Transport framing, network round-trip
time, discovery and manifest delivery are outside this in-process run.
Database loading and transposition are reported separately from server
precomputation. Each set contains three online trials after one warmup.

This run covers one directory lookup at one known index. A wallet benchmark
must count directory probes, proof and event pages, body reads, retries and
snapshot refreshes. The fixed index and in-process endpoints cannot measure
what production operators learn from shard choice, query timing or repeated
requests. [Archive RFC](../../rfc/0001-private-history.md) ·
[Retrieval research](../../wiki/private-retrieval.md)

An additional unmodified upstream process attempted
`--is-simplepir 2048 524288 1 3` on the same host. It was killed before
writing a report. That case requests 64 KiB records, which round up to 68,096
encoded bytes each in the artifact. The encoded database alone would be
133 MiB before preprocessing allocations. This experiment has no local 64 KiB
latency or throughput result.

Table 7 in the paper reports larger-record results on the authors' machine
and lists about 2.2 MB upload, 444 KB download and 5.24 seconds server time
for its 32 GB case with 64 KB records. The numbers describe that setup.
[Menon and Wu, USENIX Security 2024, §§4.4, 4.6](https://www.usenix.org/system/files/usenixsecurity24-menon.pdf) ·
[Artifact version at the source pin](https://github.com/menonsamir/ypir/tree/a73e550a469605c2fa23945a4d96c20fb2f4a839)
