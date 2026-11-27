# One wallet lookup through six retrieval families

A 41-script wallet reads its history slots from a 256 MiB table for **0.34 MB
through two replicas with a batch code**, against 32 MB with the reference
full-length selectors, 146 MB through a hint-based single server and 2.5 GB
as its own ORAM client. All six backends return the same authenticated
answers as a clear lookup. The projection to a 128 GiB table keeps the
batched two-replica restore under 1 MB and about 140 server core-seconds,
against 1.15 GB for a one-year BIP157 scan. Everything is Go and runs from
`go test`. [Receipt](receipt.json) · [What it means for the design](../../wiki/retrieval-families.md)

## Run it

Use the Go version in `go.mod`. The small table finishes in seconds. The
receipt's table takes about six minutes on four cores and 5 GiB of memory,
nearly all of it computing the single-server hint.

```sh
go test -mod=readonly ./experiments/retrieval/...
go run -mod=readonly ./experiments/retrieval -log-slots 14
go run -mod=readonly ./experiments/retrieval -log-slots 20 \
  -out experiments/retrieval/receipt.json
```

`-backends clear,xor,dpf,batch` skips the slow single-server and ORAM runs.
`-scripts` and `-active` change the wallet. Timings and the query randomness
vary between runs. Every byte count and the table root reproduce.

## What ran

The table is a keyword index of 2^20 slots of 256 bytes. It holds 838,860
synthetic scripts at a 0.8 load, each placed in one of three slots chosen by
hash. A slot carries the script key and a payload standing in for inline
events and an overflow pointer. One SHA-256 tree commits every slot to its
index under root `d6d25a68…9725b`. The wallet watches 41 scripts, three with
history and 38 unused. It reads all three candidate slots of every script,
123 reads in total, whether or not an earlier slot matched. A hit is the slot
whose key equals the script. An absence is three authenticated slots that
hold other keys or nothing. Every backend's answers are compared with the
clear lookup, and the tests corrupt a committed slot to check rejection.
[Index and schedule](index.go) · [Tests](main_test.go)

| Backend | What the client sends and holds | Package |
| --- | --- | --- |
| Clear index | The slot number. The server returns the slot and its path, as an address-index server would | [`backends.go`](backends.go) |
| XOR selector | A random bit per slot to each of two replicas, as `pir/xor` does. Each replica XORs the selected slots and tree siblings | [`twoserver`](twoserver/twoserver.go) |
| DPF | A distributed point function key to each replica, which expands it to the same selector | [`dpf`](dpf/doc.go) |
| DPF batch | One DPF key per bucket of a probabilistic batch code. The replicas store three copies of the table across 185 buckets | [`cuckoo`](cuckoo/cuckoo.go) |
| LWE hint | A SimplePIR-style query to one server, after downloading its hint. Rows carry their Merkle path inline | [`lwe`](lwe/lwe.go) |
| Path ORAM | The wallet downloads the public table, uploads it as its own encrypted tree and keeps a position map | [`pathoram`](pathoram/doc.go) |

The two-replica backends return the Merkle path from the same selector. A
replica folds the selector once per tree level and XORs the siblings of the
selected nodes, so authentication adds 64 bytes of scanning per slot at any
depth. The reference instead stores each path beside its row, which would be
640 bytes per slot here.

## Measured

Go 1.26.10 on four cores of an Intel Xeon at 2.10 GHz with AVX-512 present
and unused, since the code is portable Go. Server time is one thread, summed
over replicas. Bytes are application payloads without transport framing.

| Backend | Reads | Upload | Download | One-time download | Per-client setup upload | Server bytes read | Server time |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Clear index | 123 | 492 B | 110,208 B | — | — | — | — |
| XOR selector | 123 | 32,243,712 B | 220,416 B | — | — | 82.5 GB | 12.5 s |
| DPF | 123 | 63,468 B | 220,416 B | — | — | 82.5 GB | 12.9 s |
| DPF batch | 185 | 64,010 B | 272,320 B | 5,920 B | — | 2.39 GB | 0.28 s |
| LWE hint | 123 | 14,330,976 B | 14,116,464 B | 117,522,432 B | — | 205.6 GB | 83.3 s |
| Path ORAM, wallet as client | 123 | 2,799,972 B | 2,799,972 B | 268,435,456 B | 2,273,311,684 B | 5.6 MB | under 1 ms |

- **Keys replace selectors.** A DPF key is 258 bytes for 2^20 slots where a
  selector is 131,072. Expanding it costs 0.93 ns per slot on one core.
- **The batch code removes the per-read scan.** Unbatched, each of the 123
  reads scans both replicas' tables. Batched, the replicas scan three copies
  once. Server time falls from 12.9 s to 0.28 s. Each replica holds
  1.19 GB instead of 0.34 GB. Laying out the buckets took 2.0 s.
- **Scan speed.** One core reads 6.6 GB/s of row and tree storage while
  answering. The single-server scan reads 2.5 GB/s of its 16-bit matrix,
  which is 1.4 GB/s of record bytes.
- **The hint dominates a cold single-server client.** The 117.5 MB hint is
  four times the 28 MB of queries and answers. Computing it took 221 s on
  four cores for 0.94 GB of rows.
- **ORAM needs the whole table twice.** The wallet downloads 268 MB to
  authenticate the public rows and uploads a 2.27 GB tree, 8.5 times the
  table. It then keeps a 4.2 MB position map. Each access moves 45.5 kB
  where a DPF read moves 2.3 kB, and takes 24 µs.

## Projected to archive scale

The byte formulas in [`model.go`](model.go) equal the measured traffic and
server bytes at the receipt's shape, which a test asserts. The rows below
evaluate them at shapes that did not run, with the measured single-core
rates. A 1 KiB row holds sixteen 64-byte directory entries. 2^27 rows are
128 GiB, about the all-time script set at that entry size. Memory bandwidth
across cores, NUMA and paging at this size are unmeasured.

Cold client transfer and server core-seconds for one restore:

| Table | Scripts | DPF, unbatched | DPF batch | LWE hint | Path ORAM, wallet as client | Clear index |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 16 GiB, 2^24 × 1 KiB | 41 | 0.52 MB, 682 s | 0.70 MB, 18 s | 875 MB, 2,996 s | 157 GB | 0.22 MB |
| 128 GiB, 2^27 × 1 KiB | 41 | 0.56 MB, 5,458 s | **0.75 MB, 140 s** | 2.55 GB, 25,250 s | 1.25 TB | 0.23 MB |
| 128 GiB | 201 | 2.7 MB, 26,760 s | 3.4 MB, 135 s | 4.49 GB | 1.25 TB | 1.1 MB |
| 128 GiB | 1,001 | 13.6 MB, 133,265 s | 16.1 MB, 137 s | 14.2 GB | 1.25 TB | 5.7 MB |

- **Batched two-replica cost is flat in the wallet.** A restore scans three
  copies of the table at each replica whatever the number of scripts. The
  transfer is 16 to 18 kB per script. Each replica holds about 430 GiB for
  one batch size. A deployment would fix a few public batch sizes.
- **An enclave that holds the ORAM state would serve the same reads at the
  clear-index byte cost** and well under a second of server time, since each
  access reads and rewrites about 230 kB of path. That trades the two-operator assumption for
  trust in the hardware and its physical custody.
- **Filters for comparison.** A cold BIP157 scan with 53 matched blocks
  downloads 170 MB for 30 days, 1,155 MB for a year and 5,448 MB for five
  years. That simplified baseline is within 1% of the wallet-scale study's
  row. [Wallet-scale study](../../simulations/walletscale/README.md)
- **An independent check on the scan cost.** A published two-server system
  reports 204 core-seconds per request over 305 GiB. The measured rate here
  gives about 100 for the same size.
  [LIGHTWEB](../../raw/sources.md)

Published single-server reads, priced on the same three-reads-per-script
schedule at the database size each source measured:

| Scheme and size | Per read, up + down | 41 scripts | 201 | 1,001 | Note |
| --- | ---: | ---: | ---: | ---: | --- |
| InsPIRe on a GPU, 16 GiB | 371 + 12 KiB | 48 MB | 237 MB | 1,178 MB | Unauthenticated. Excludes a per-block update broadcast |
| YPIR, 1 GiB of 256-byte records | 686 + 120 KiB | 102 MB | 498 MB | 2,479 MB | |
| YPIR, 32 GiB | 2.5 MiB + 12 KiB | 324 MB | 1,588 MB | 7,909 MB | 2.6 s on one AVX-512 core per read |
| Respire, 1 GiB | 7.7 + 2 KiB | 5.3 MB | 10.1 MB | 33.9 MB | 3.9 MiB of keys per restore. 3.5 s per read |
| Pirouette, 8 GiB | 36 B + 2 KiB | 1,259 MB | 1,260 MB | 1,265 MB | 1.2 GiB key upload. 60 s per read |

[ETH, YPIR, RESP and PIRO](../../raw/sources.md)

## Membership first

A second mode reads a small tag table before the keyword table. The tag
table holds a two-byte tag for every slot, 32 to a 64-byte row, under its own
root. The wallet reads the tag row of each script's three candidate slots.
It then reads exactly eight keyword slots: one for each tag match and
dummies for the rest. Both schedules depend only on the number of scripts
and the public bound of eight. The tests check that traffic is identical
with and without history, that a wallet over the bound is refused, and that
a corrupted tag row is rejected. [Tiers](membership.go) · [Receipt](membership-receipt.json)

```sh
go run -mod=readonly ./experiments/retrieval -membership -log-slots 20 \
  -out experiments/retrieval/membership-receipt.json
```

Measured on the same 2^20 slots and 41-script wallet. The tag table is
2 MiB of rows against 256 MiB. Each pair is direct, then membership first.

| Family | Cold transfer | Server bytes read | Server time, one core |
| --- | ---: | ---: | ---: |
| DPF, unbatched | 283,884 B → 194,846 B | 82.5 GB → 6.4 GB | 11.4 s → 0.87 s |
| DPF batch | 342,250 B → 207,464 B | 2.39 GB → 2.45 GB | 0.25 s → 0.30 s |
| LWE hint | 146.0 MB → 137.4 MB | 205.6 GB → 16.9 GB | 85.8 s → 7.8 s |

- **It helps where the server pays per read.** Unbatched reads scan the
  whole table each time. Moving 123 of them to a table 80 times smaller and
  keeping eight on the large one cuts server time 13 times for DPF and 11
  times for the single server.
- **It does not help the batched scan.** A batch scans three copies of the
  keyword table whatever it wants from them, and the padded second tier is
  still a batch. Server time rises by a fifth for the extra tag scan.
  Transfer falls by 39%, because most buckets now return a 64-byte row.
- **The single server still ships a hint per table.** Online traffic falls
  from 28.4 MB to 5.6 MB. The two hints total 131.8 MB, more than the
  117.5 MB of the one.

Projected to 128 GiB with sixteen 64-byte entries per slot and a bound of
sixteen. The tag table is 4 GiB of rows, 8 GiB with its tree. This receipt
timed the scan once at 5.3 GB/s, so its core-seconds run about a quarter
above the main receipt's. Compare within a row.

| Scripts | DPF batch, transfer | DPF batch, core-seconds | DPF unbatched, core-seconds | Expected false tag matches |
| ---: | ---: | ---: | ---: | ---: |
| 41 | 0.75 MB → 0.49 MB | 175 → 190 | 6,808 → 1,300 | 0.02 |
| 201 | 3.42 MB → 1.70 MB | 168 → 187 | 33,375 → 2,917 | 0.12 |
| 1,001 | 16.1 MB → 7.2 MB | 171 → 188 | 166,212 → 11,002 | 0.59 |

The same split priced with published stateless single-server reads, a 1 GB
tag table before a 32 GB keyword table:

| Scripts | Transfer | Server time |
| ---: | ---: | ---: |
| 41 | 324 MB → 150 MB | 325 s → 58 s |
| 201 | 1,588 MB → 572 MB | 1,595 s → 120 s |
| 1,001 | 7,909 MB → 2,681 MB | 7,942 s → 427 s |

Those sizes are YPIR's for one-bit records at each database size. A record
that carries a Merkle path needs a larger response. The split makes a
single server two to three times cheaper to talk to and six to nineteen
times cheaper to run. A thousand-script restore is still 2.7 GB, more than
two years of filters. [YPIR](../../raw/sources.md)

The split adds a round trip, a second committed table and a public bound. A
wallet with more hits than the bound needs a fixed policy, since a visible
retry reveals that it exceeded the bound. A false tag match uses one
second-tier read and is resolved by the key in the slot.

## What tokens and buckets disclose

A deterministic search token is the query shape of searchable encryption and
of oblivious-PRF lookups. On a public index the server can evaluate the token
function over every script it stores. In the run it inverted all three
queried scripts that had history. The 38 unused scripts matched nothing, and
the five that later appeared on chain were linked to the earlier restore.

Sending only a token prefix gives each query k-anonymity. The wallet's set of
prefixes is a fingerprint. Against 1.4 billion scripts with 16-byte bucket
entries, and an observer who knows 100 million address clusters:

| Prefix | Scripts per bucket | Bucket size | Unrelated two-address clusters matching by chance | Three-address clusters |
| --- | ---: | ---: | ---: | ---: |
| 16 bits | 21,362 | 342 kB | 39 | 0.02 |
| 20 bits | 1,335 | 21 kB | 0.15 | 0.000006 |
| 24 bits | 83 | 1.3 kB | 0.0006 | below 10^-8 |

A wallet with three on-chain-linked addresses is identified at every bucket
size shown. The closed form is checked against a simulated population in the
tests. [`tokenleak`](tokenleak/tokenleak.go)

## Limits

- **Measurement artifacts.** The primitives are unreviewed, not constant
  time, and the DPF generator uses fixed-key AES as a heuristic PRG. The
  single-server code uses the published SimplePIR parameter set and makes no
  security claim of its own.
- **One machine, one process.** No network, no concurrency between wallets,
  no multi-core scan. Server seconds are single-threaded.
- **A synthetic table.** One slot per script with a fixed payload. Real
  histories have variable length, so heavy scripts need overflow pages and a
  second batch. Transaction bodies are not retrieved.
- **A trusted root.** The tree proves a slot is in the committed table. It
  does not prove the table is complete or that every key sits in one of its
  candidate slots. That is the same construction assumption the sorted
  directory makes about ordering.
- **Malicious replicas.** A wrong share fails verification. A replica can
  still learn whether a client reacts to a failure it induced.
- **Batch failure.** Assigning 123 slots to 185 buckets failed in none of
  2,000 trials. A deployment needs a fixed public policy for a failure,
  because the event depends on the wanted slots.
- **Published rows hold at their published sizes.** None was rerun here.
