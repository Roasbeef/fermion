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

## Wallet workloads and backend decision

The wallet benchmark replays five absent discovery scripts and one old reused
script against each deterministic 64-block fixture. The reused script has 64
ordered receive and spend events across 11 authenticated event pages. The
fixture generator obtains the BIP157/BIP158 result by matching serialized
filters and replaying the hits, with a full block scan as the event oracle.
Both PIR backends recover the same ordered events or verified absences under
the fixture's separately exported manifest pin. The Go client runs the same
binary search, absence proof checks, page verification and fixed budgets with
either backend. Each run recovers a known-answer directory row and rejects a
mutated Merkle proof before measuring the workloads.
[Fixture and BIP157 accounting](../comparison/README.md)

```sh
# Use the same prerequisites and pinned Rust nightly as the single-row run.
ypir_work=$(mktemp -d)
python3 experiments/ypir/run_workloads.py "$ypir_work/result" --larger-records
```

The runner saves a summary receipt, ordered per-query measurements, fixtures
and logs under the new result directory. `--upstream-checkout` can use a local
Git object store carrying the pinned upstream commit. `--toolchain-bin` can
select an installed copy of the pinned compiler. `--larger-records` runs stock
8 KiB and 64 KiB records in separate processes after the wallet workloads.
Those cases can use several GiB of memory. Omit the flag for the proof-row
wallet experiment alone.

The adapter changes the upstream benchmark's input, keeps precomputed state
resident, and takes one target at a time from the Go fixture driver. It calls
the upstream client query/key generation, server preprocessing, database scan,
ring packing and result decryption. The server function borrows its offline
state unchanged. The original driver cloned that state inside each trial
before starting its online timer. The adapter reuses it across queries and
drops the staging copy after server construction. The subprocess carries the
clear target and decrypted result on local pipes for this test. The measured
upload and download are the upstream cryptographic payload sizes, counted
inside the same process. XOR counts both replica messages with their demo
headers. BIP157 counts serialized Bitcoin P2P messages, including message
headers, and hashes checked against trusted fixture commitments. There are
no network round trips in these measurements. All timings use one pinned
logical CPU and one active wallet. XOR invokes the two replica handlers
sequentially. Host contention, random keys and runtime noise can change
timings between runs.

### Transfer results

Each upload/download pair uses bytes. BIP157 includes the cold checkpoint,
filter headers, filters and matching blocks. PIR covers authenticated
locators.

| Native YPIR rows | Workload | Directory / page / dummy reads¹ | YPIR upload / download | XOR upload / download | BIP157 cold upload / download |
| ---: | --- | ---: | ---: | ---: | ---: |
| 2,048 | Empty discovery | 50 / 55 / 55 | 51,179,520 / 1,290,240 | 67,830 / 200,130 | 179 / 8,673 |
| 2,048 | Reused script | 10 / 11 / 1 | 10,235,904 / 258,048 | 13,566 / 40,026 | 4,083 / 94,241 |
| 4,096 | Empty discovery | 55 / 55 / 56 | 55,193,600 / 1,351,680 | 127,380 / 216,700 | 179 / 11,373 |
| 4,096 | Reused script | 11 / 11 / 0 | 11,038,720 / 270,336 | 25,476 / 43,340 | 4,083 / 180,909 |

¹ Dummy reads are included in the directory and page counts. Each script gets
10 directory slots on the smaller table, 11 on the larger table and 11 page
slots on either table.

The proof-row image grows from 1,870 logical rows × 864 B to 3,918 rows ×
896 B. YPIR rounds both widths to 3,584 B, so its encoded image grows from
7,340,032 B to 14,680,064 B. Row tails plus filler are 5,724,352 B and
11,169,536 B. The server holds 16-bit coefficients and visits 8,388,608 B
or 16,777,216 B of coefficient storage per query, before ring packing. These
values describe a full pass over coefficient storage. Hardware memory
traffic was outside the instrumentation. XOR scans
1,615,680 B or 3,510,528 B at each replica per read. The YPIR online query
grows from 487,424 B to 501,760 B, including the packing key. The response
stays 12,288 B. Client offline upload and download are zero for both PIR
backends, excluding manifest and endpoint discovery. The receipt includes
dummy upload and download as subsets of the online totals.

### Compute, memory and larger records

The recorded run used one logical CPU on a Xeon Platinum 8573C with the
pinned nightly. Per-query p95 combines distinct adaptive query rounds in one
wallet replay using the nearest-rank calculation. YPIR wall times include
client query generation and decryption, Go verification and local pipe
exchange. Server CPU timings enclose the upstream online computation.

| Native YPIR rows | Workload | YPIR total wall | YPIR online server CPU | YPIR server p95 per query | XOR total wall |
| ---: | --- | ---: | ---: | ---: | ---: |
| 2,048 | Empty discovery | 7.830 s | 2.425 s | 27.29 ms | 200.0 ms |
| 2,048 | Reused script | 1.432 s | 0.470 s | 23.61 ms | 25.0 ms |
| 4,096 | Empty discovery | 7.968 s | 2.800 s | 31.54 ms | 283.9 ms |
| 4,096 | Reused script | 1.518 s | 0.497 s | 23.85 ms | 58.9 ms |

| Snapshot | Database construction | Offline YPIR precomputation | YPIR process peak RSS | XOR replica preparation | XOR process peak RSS |
| --- | ---: | ---: | ---: | ---: | ---: |
| 2,048 rows | 52.67 ms | 1,621.32 ms | 559.3 MiB | 2.25 ms | 14.1 MiB |
| 4,096 rows | 116.06 ms | 1,179.77 ms | 567.3 MiB | 3.15 ms | 20.1 MiB |
| Replacement, 2,048 rows | 50.93 ms | 1,201.30 ms | 559.4 MiB | 1.87 ms | 16.1 MiB |

The stock 2,048-row run with requested 8 KiB rows rounds to 10,752 B per
row. With random data and the stock equality check, it transferred 487,424 B
up and 36,864 B down per query. Three post-warmup server times were
95, 98 and 99 ms. Precomputation took 3.326 s and combined process peak
RSS was 2,245 MiB. For requested 64 KiB rows (68,096 B physical), the
stock process received SIGKILL after 7.01 s and produced no measurement
report. The OS reported 2,701 MiB peak RSS at termination. The bounds
describe these runs on a shared host. Peak RSS includes the upstream
client and server, and the stock driver clones offline state before its
online timing starts. The 8 KiB run exercises larger record parameters;
the fixture's body follow-up accounting is separate.

[Measured receipt](wallet-receipt.json) · [Per-round measurements](wallet-rounds.csv)

### Body reads, refresh and deployment boundary

Empty discovery has no body follow-up. The reused script produces 64
distinct body locators in each fixture. A clear locator request costs at
least 512 B for the locators and the bodies plus transaction-inclusion
siblings cost 13,440 B on the small fixture and 15,488 B on the larger one.
Those are measured fixture payload lengths. They exclude body framing,
block headers already assumed available, and witness evidence. The fixture
transactions are witness-free. A clear body request reveals the locators
to its server. BIP157 fetches all 64 matching blocks in this workload and
reveals that subset to the block peer. The two-server XOR privacy assumption
requires independent, non-colluding operators. YPIR hides the target from
one server under the scheme assumptions, while query count, timing, table
choice and later clear requests are observable. The workload measures
locator recovery and clear follow-up sizes. Private transaction-body
storage, retrieval and witness verification need a separate authenticated
store and receipt.

Replacement changes an unrelated coinbase script and the committed archive
and branch at the same dimensions. The runner constructs and preprocesses a
fresh image and replays both workloads against the new pin. That measures
full replacement preparation, including file load and preprocessing for
YPIR and independent replica copies for XOR. Incremental updates,
background rollout, simultaneous old and new resident snapshots, and pin
distribution are outside the experiment. The receipt separates process CPU,
peak RSS and wall latency from the timed server phases. XOR process CPU and
RSS cover the client and both replicas together. Per-round XOR server time
is the sum of the two handler wall durations. The zero values for XOR
query generation, server CPU and decoding in the receipts denote
uninstrumented phases. The successful runs needed zero retries.

Keep XOR as the pure-Go authenticated locator reference and BIP157 as the
wallet's authenticated filter and block fallback. Retain upstream YPIR as a
research backend. On these fixtures it adds roughly 10–55 MB of upload per
wallet workload and hundreds of MiB of peak process memory. A deployment
decision needs representative large snapshots and a private-body result.
The Go boundary is a fixed-width row read for a pinned manifest and table.
Go owns version and shape validation, lookup, proof checks, page completeness
and failure handling. Keep the YPIR client and server cryptography behind
that boundary in the experiment. A production adapter would need an explicit
protocol that binds encrypted requests and replies to the accepted manifest,
table and suite. Standard Go builds and tests require neither Rust nor FFI.
