# Matched wallet workload fixture

The fixture gives the BIP157 scan, the XOR reference and the native YPIR
experiment the same 64-block interval, watch sets and transaction locators at
each size. It runs without a Bitcoin peer. Generate it from the repository root
with Go 1.26.10.

```sh
go run -mod=readonly ./experiments/comparison -size 2048 -out /tmp/fermion-comparison-2048
go run -mod=readonly ./experiments/comparison -size 4096 -out /tmp/fermion-comparison-4096
go run -mod=readonly ./experiments/comparison -size 2048 -replacement -out /tmp/fermion-comparison-replacement-2048
go test -mod=readonly ./experiments/comparison -bench FilterMatch -benchtime=300ms -count=3
```

The output contains the archive manifest, its hex root in `pin.txt`, the
logical table in `rows.bin`, the watch sets and exact expected receive and
spend events in `workloads.json`, and the wire-byte breakdown in
`bip157.json`. Each table record carries a 512-byte row followed by its
32-byte Merkle siblings in proof order. The native table may have additional
physical padding.

| Target row class | Logical rows | Directory rows | Record bytes with proof | Manifest pin |
| --- | ---: | ---: | ---: | --- |
| 2,048 | 1,870 | 930 | 864 | `6486444d02185522dfafe8c64e7e5ba36081d5467b95026dc20e4cba57e4a491` |
| 4,096 | 3,918 | 1,954 | 896 | `385eac88c2060c5ef9c95769c81047d52c440e417676a9966858cf893469dd32` |
| 2,048 replacement | 1,870 | 930 | 864 | `14f6e1f7cb698a92a24ed74921cd9ccb5aa05734e1be1d4679e407b7c204b20b` |

The two sizes have one coinbase and respectively 14 or 30 one-input spends
per block. The builder resolves outpoints starting with one synthetic
predecessor output. The blocks contain genuine wire transactions and
transaction Merkle roots generated from the serialized transaction IDs. The
fixture uses synthetic network and predecessor commitments, unsigned spends
and unmined block headers. A run therefore exercises compact filters,
transaction linkage and inclusion accounting over generated wire data.
Mainnet behavior and consensus validity require a chain-backed fixture.
The replacement modifies one unrelated coinbase script, changing the branch,
directory, proof paths and pin while leaving both watch histories and the
table dimensions intact.

Empty discovery checks a five-script unused gap. The reused-script lookup
covers a payment in each even-numbered block and its spend in the following
block. It yields 32 receives, 32 spends and 11 event pages. The reused script
and gap watches are deterministic P2WPKH-format scripts. The workload models
one gap without walking an HD derivation tree. The two cases are independent
scans of the entire interval.

## BIP157 baseline

Each filter is built with btcd's BIP158 basic filter builder from output scripts
and resolved prevout scripts, then serialized, filter-hashed, decoded and
matched with its block key. The scanner checks every result against the
expected events, counts false-positive block fetches and rejects a false
negative. A separate test injects an empty filter over a known payment to
exercise that failure. Fetching a block charges one witness-block `getdata`
and the complete witness-encoded `block` message per match. The fixture
contains no witnesses.

Cold accounts for one peer's `getcfcheckpt` / `cfcheckpt`, one
`getcfheaders` / `cfheaders` range, one `getcfilters` range and its
individual `cfilter` replies, and each matching block request and reply.
Checkpoints are empty at heights 100–163. Filter hash chaining is checked
against fixture metadata. Bitcoin block headers and the prior filter header
are treated as available. A live client may consult additional peers to
resolve or detect equivocation. The measurement excludes those peers,
transport handshakes, block-header sync and network latency. It counts
Bitcoin v1 message envelopes through the actual wire encoders. The
`warm_total` uses cached filter metadata and still transfers all filters.

| Target row class | Wallet case | True / false positive blocks | Cold up / down, bytes | Metadata warm up / down, bytes | Full block payload, bytes |
| --- | --- | ---: | ---: | ---: | ---: |
| 2,048 | Empty discovery | 0 / 0 | 179 / 8,673 | 61 / 6,477 | 0 |
| 2,048 | Old reused script | 64 / 0 | 4,083 / 94,241 | 3,965 / 92,045 | 84,032 |
| 4,096 | Empty discovery | 0 / 0 | 179 / 11,373 | 61 / 9,177 | 0 |
| 4,096 | Old reused script | 64 / 0 | 4,083 / 180,909 | 3,965 / 178,713 | 168,000 |

The filter decode and match benchmark took a median of 55.2 μs and 30.2 μs
over all 64 filters at the smaller size (empty and reused), and 83.4 μs and
42.6 μs at the larger size. These are local Go 1.26.10 Linux/amd64 batch
times on an Intel Xeon Platinum 8573C. The timer covers filter decoding and
matching against each case's full watch set. It excludes filter construction,
metadata verification, block retrieval, block processing and network time.

## Equivalent wallet bodies

BIP157's transfers above deliver complete matching blocks. The PIR tables
deliver authenticated event locators. To compare fetching the same relevant
transactions with the headers already available, a clear body service would
return one transaction and one Bitcoin Merkle branch per distinct matching
locator in this fixture. The command computes the branches and verifies each
one against its block header. Empty discovery has no body traffic. Reuse
requires 64 unique transactions. The raw lower bound is 512 upload bytes
for 64 packed locators, and 5,248 transaction bytes plus 8,192 or 10,240
branch-hash bytes down at the smaller or larger size. These totals exclude
request and proof framing, transaction-count and branch-length encoding,
witness proofs, and any padding or private retrieval for bodies. A clear
body request reveals the transaction positions to that service. Fetching the
same full blocks after PIR instead incurs the full block transfers shown
above and reveals the selected block identities to the block peer.
