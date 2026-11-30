# Which filters are cheaper to prove?

This prototype tests filters of created scripts and spent outpoints, and two
ways for a guest to check a filter without sorting. It covers stages 1 to 4
of the [plan](../../docs/proof-wave.md#prototype). It proves nothing. No RFC
adopts any filter here.

- **A works, and B and C do not.** A holds every spent outpoint. Over
  difficulty epoch 484 it found every receive and spend, for 120 wallets in
  six profiles. An ordinary wallet downloaded 62 MB
  of filters and false blocks with A, and 37 MB with the basic filter. B and
  C hold txids. A txid covers everyone in a batch payment, so wallets fetch
  blocks in which somebody else spends. That took 294 MB with B and
  281 MB with C.
- **The sort hint gives the exact BIP158 filter and saves 8% to 19% of the
  guest's cycles.** It matched btcd's and block-dn's basic filter on all
  2,016 blocks.
- **The fuse filter does not pay.** Its check costs within 0.1% of the
  hint's at `-opt=2`, because both need the same proof of N and the same
  number of hashes. At `-opt=z` it costs 0.2% to 3.8% less. The
  filter is 23% to 28% larger, and a prover can make it match scripts that
  it chooses.
- **SipHash was missing from the cost model.** It takes about 750 to 1,380
  cycles for each distinct element, depending on the filter and the build.
  With A it takes about 910 to 940 at `-opt=2`. The model's SHA-256 figures
  hold. In a session calculation, txids and Merkle trees took 84% to 117% of
  what it gives.

[Replay receipt](judge/receipt.json) · [Cycle receipt](cycles.json) ·
[What the plan got wrong](#what-the-plan-got-wrong)

## The filters

Every filter is a set of byte strings without tags, as in BIP158. Equal
strings count once, wherever they came from. Each one is keyed by the block
hash and uses BIP158's P = 19 and M = 784,931.

| Filter | Elements |
| --- | --- |
| Created only | The script of each output. Empty and OP_RETURN scripts are left out, as in BIP158 |
| A | Created only, and each spent outpoint: the 36 bytes in the input, which are the txid in wire order and the index in little-endian order |
| B | Created only, and the 32-byte txid of each spent outpoint, in wire order |
| C | B without the txids of transactions in the same block |

The coinbase's input is left out. An output that is created and spent in one
block adds both its script and, except in C, its spend.
[Elements](elements.go) · [Sources for the early BIP158 versions](../../raw/sources.md)

[ParseBlock](block.go) reads a block without its witnesses and checks it
against the Merkle root in its header. Two rules stop a prover from using
another list of transactions with the same root. No pair of nodes may be
equal. Only the first transaction may be a coinbase, which fixes the depth
of the tree, so an inner node cannot pass as a 64-byte transaction. The
header itself is trusted. A proof would take its hash from the
[header chain](../../docs/header-proof-architecture.md).

## How a guest checks a filter

**Sort.** The guest hashes every occurrence, sorts them and removes repeats.

**Sort hint.** The prover gives N and each occurrence's position among the
distinct elements. Occurrences at one position have to be equal, and every
position has to be used. The guest hashes one element for each position.
The 64-bit hashes may not decrease, and elements with equal hashes have to
differ. Then the positions are exactly the distinct elements, even if
SipHash has collisions. [checkDistinct](distinct.go)

**Fuse filter.** The prover gives a table of 20-bit slots. Each element's
hash picks three slots and a fingerprint, and the three slots have to XOR to
it. N fixes the size of the table, so the guest checks N as with the sort
hint. The size rule follows the binary fuse filter paper's, written with
integers so that every peer agrees. The key comes from the block hash and a
counter of at most 63. [fuse.go](fuse.go)

A [claim](statement.go) commits to the kind of filter, the method, the block
hash and the hash of the filter.

## What ran

[judge](judge) is a second module, because btcd needs a newer Go version
than TinyGo supports. The core module has no dependencies outside the
guest, so the guest runs the code that judge tests.

1. **Every block.** btcd parses the block apart from this code. The block
   hash, every txid, every created script and every spent outpoint have to
   agree, in order. Every filter, sorted and hinted, has to
   equal the one btcd builds from the same elements. The basic filter also
   has to equal block-dn's. Every fuse filter has to pass its check. A
   mismatch stops the run. All 2,016 blocks passed.
2. **Wallets.** Each wallet has 20 scripts from the chain and 21 that
   appear nowhere. It scans the filters in height order and adds each
   output it finds. A list of every receive and spend, from the full blocks
   and without a filter, decides what it should find.
3. **Fuse filters.** Random scripts measure the false-match rate, and a
   search aims filters at chosen scripts.
4. **Cycles.** The guest runs in the RISC Zero executor on three blocks.

Use the [filter floor fetcher](../filterfloor/README.md#what-ran) for the raw
blocks. It downloads 7.8 GB.

```sh
go run -mod=readonly ./experiments/filterfloor -data DATA fetch
go -C experiments/filterproof test .
go -C experiments/filterproof/judge test -mod=readonly .
(cd experiments/filterproof/judge &&
  go run -mod=readonly . -data DATA -out receipt.json -dump BLOCKS)
experiments/filterproof/cycles.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE \
  KERNEL_ELF R0VM BLOCKS OUT_DIR
```

Give `DATA` and `BLOCKS` as absolute paths. The other inputs of `cycles.sh`
are those of [chainproof's](../chainproof/README.md). `judge` took about 94
seconds on an Apple M4 Max, and an earlier run without the fuse measurements
peaked at 5.3 GB of memory. Both are session readings. Two runs wrote the
same bytes. Only the small block is checked in, and a test recomputes its
twelve journals in `cycles.json`. `judge -dump` writes all three blocks.
`cycles.json` is copied from `OUT_DIR`, and `testdata/small.block` from
`BLOCKS`. The tests fail if either is from another run.

## Filter sizes

Means over the 2,016 blocks. "Against basic" compares the filters, not the
fuse filters.

| Filter | Distinct elements | GCS | Against basic | Fuse filter | Fuse against GCS |
| --- | ---: | ---: | ---: | ---: | ---: |
| Basic | 6,986 | 18,387 B | 1.00 | 22,949 B | 1.25 |
| Created only | 3,989 | 10,501 B | 0.57 | 13,425 B | 1.28 |
| A | 11,708 | 30,813 B | 1.68 | 37,806 B | 1.23 |
| B | 10,810 | 28,450 B | 1.55 | 35,005 B | 1.23 |
| C | 8,248 | 21,708 B | 1.18 | 26,985 B | 1.24 |

These confirm the plan's sizes, which came from counts that no checked-in
command reproduced. The fuse filter is larger because the paper's rule adds
more slots to small sets. At 7,000 elements it gives 1.27 slots for each
one, and the integer rule here gives 1.29 before it fills its last segment. Its 20-bit fingerprints also give a false-match rate of 2^-20, against
about 2^-19.6 for the GCS. With 19 bits, it would be about 5% smaller and
match twice as often. That size was not built. The largest counter any block
needed was 13 of 63.

## Wallet replay

Each profile has 20 wallets with their own scripts. Seed 1 picks them from
scripts whose history fits. All but busy use scripts with at most 20 receives
and spends in the epoch.

| Profile | Scripts |
| --- | --- |
| Ordinary | Paid in the epoch |
| Sweep | Paid, and spent in a block that does not pay the same script |
| Same block | An output is created and spent in one block |
| Batch | Paid by a transaction with at least 100 outputs |
| Late import | As for sweep, and paid before the import. One script is imported halfway, after which a second pass scans the first half for it |
| Busy | Between 21 and 200 receives and spends each |

Events and spends are totals over a profile's 20 wallets. Downloads are a
mean for one wallet over the whole epoch, for its filters and the false
blocks. Every wallet also fetches its own blocks, which are left out. False
blocks are totals for the 20 wallets.

| Profile | Events | Spends missed by created only | Basic | A | B | C | False blocks: basic / A / B / C |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| Ordinary | 1,015 | 373 of 463 | 37 MB | 62 MB | 294 MB | 281 MB | 2 / 0 / 2,886 / 2,885 |
| Sweep | 1,074 | 507 of 541 | 37 MB | 63 MB | 254 MB | 240 MB | 2 / 6 / 2,345 / 2,343 |
| Same block | 1,279 | 74 of 637 | 37 MB | 62 MB | 84 MB | 71 MB | 1 / 1 / 326 / 326 |
| Batch | 937 | 399 of 421 | 37 MB | 62 MB | 814 MB | 801 MB | 1 / 4 / 9,079 / 9,080 |
| Late import | 1,157 | 544 of 589 | 55 MB | 94 MB | 300 MB | 278 MB | 1 / 0 / 2,652 / 2,651 |
| Busy | 16,772 | 3,799 of 8,447 | 37 MB | 63 MB | 994 MB | 981 MB | 0 / 4 / 11,277 / 11,278 |

- **Basic, A, B and C missed nothing.** The command fails if one of them
  misses an event.
- **Batch payments decide against B and C.** For the ordinary wallets,
  2,884 of B's 2,886 false blocks spent another output of a
  transaction that had paid the wallet. A wallet keeps fetching such blocks
  for as long as it holds its own output. The fetches also show which
  transactions paid it. C saves filter bytes, not these blocks.
- **A costs 1.67 times the basic filter's download** for an ordinary
  wallet, close to its size ratio, because neither has many false blocks.
- **Created-only filters hide most sweeps.** They miss every spend in a
  block that pays none of the wallet's scripts and does not match by
  chance. They still find most same-block spends.
- **A wallet has to know its old outputs.** The replay starts with the
  outputs it had before the epoch, as an earlier scan would have found them.
  Without them, A, B and C miss their spends. A test shows this. The basic
  filter still points to those blocks.

The scripts are sampled evenly over distinct scripts, so these are not
typical users. A script that was paid often counts once. The late-import
wallet downloads the first half's filters again. A wallet that keeps them
would not.

## Fuse filters

Six filters of the median block were each tested with 2^28 random P2WPKH
scripts. At a rate of 2^-20, about 256 match, with a standard deviation of
16. All six pass the check.

| Filter | Spare slots | Matches |
| --- | --- | ---: |
| Created only | zeros | 238 |
| Created only | random | 269 |
| Created only | aimed at 338 scripts | 274 |
| A | zeros | 274 |
| A | random | 239 |
| A | aimed at 819 scripts | 268 |

The rate is the same for zeros, random values and an aimed table, so a
prover cannot make random scripts match more often. It **can** make scripts
of its choice match. The search found filters that pass the check and match
this many extra random scripts. It does not show that more would fail.

| Block | Filter | Elements | Slots | Extra scripts that match |
| --- | --- | ---: | ---: | ---: |
| Small | Created only | 82 | 160 | 51 |
| Small | A | 887 | 1,280 | 126 |
| Small | B | 887 | 1,280 | 129 |
| Small | C | 177 | 320 | 77 |
| Median | Created only | 1,904 | 2,816 | 338 |
| Median | A | 9,898 | 12,800 | 819 |
| Median | B | 9,539 | 12,288 | 727 |
| Median | C | 3,809 | 5,120 | 196 |
| Large | Created only | 213 | 384 | 94 |
| Large | A | 8,548 | 11,264 | 831 |
| Large | B | 8,506 | 10,752 | 386 |
| Large | C | 8,503 | 10,752 | 386 |

A prover could aim at scripts that it suspects one wallet holds, and watch
who fetches that block. The sort hint does not allow this, because it
requires the exact set.

## Guest cycles

The blocks are the first percentile, the median and the largest by size
without witnesses. The rule was set before their cycles were counted. The
smallest blocks hold only a coinbase, so they would show nothing.

Many of their created scripts repeat: 82, 1,904 and 213 of them are
distinct. Other blocks of these sizes can cost more.

| Block | Height | Size without witnesses | Transactions | Created scripts | Spent outpoints |
| --- | ---: | ---: | ---: | ---: | ---: |
| Small | 975,846 | 79,558 B | 787 | 829 | 805 |
| Median | 977,564 | 788,403 B | 6,802 | 8,120 | 7,994 |
| Large | 975,859 | 996,014 B | 1,102 | 1,256 | 8,335 |

Totals at `-opt=2`, in millions of cycles. They are from the executor, and
nothing was proved. The last two columns compare the sort hint with sorting,
and the filter with the created-only one, both with the sort hint.

| Block | Filter | Sort | Sort hint | Fuse | Hint saves | Against created only |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Small | Created | 4.18 M | 3.43 M | 3.44 M | 18% | 1.00 |
| Small | A | 5.36 M | 4.38 M | 4.38 M | 18% | 1.28 |
| Small | B | 5.32 M | 4.33 M | 4.33 M | 19% | 1.26 |
| Small | C | 4.47 M | 3.69 M | 3.69 M | 18% | 1.07 |
| Median | Created | 39.30 M | 32.45 M | 32.46 M | 17% | 1.00 |
| Median | A | 51.45 M | 41.85 M | 41.84 M | 19% | 1.29 |
| Median | B | 50.39 M | 41.20 M | 41.19 M | 18% | 1.27 |
| Median | C | 44.13 M | 36.16 M | 36.16 M | 18% | 1.11 |
| Large | Created | 12.86 M | 11.80 M | 11.81 M | 8% | 1.00 |
| Large | A | 25.36 M | 21.60 M | 21.60 M | 15% | 1.83 |
| Large | B | 24.82 M | 21.05 M | 21.04 M | 15% | 1.78 |
| Large | C | 26.61 M | 22.77 M | 22.76 M | 14% | 1.93 |

Where the median block's cycles go, at `-opt=2`:

| Phase | Created only, hint | A, sort | A, hint | A, fuse |
| --- | ---: | ---: | ---: | ---: |
| Read the input | 0.69 M | 0.66 M | 0.72 M | 0.75 M |
| Parse | 4.17 M | 4.17 M | 4.17 M | 4.17 M |
| Txids | 11.01 M | 11.01 M | 11.01 M | 11.01 M |
| Merkle root | 10.73 M | 10.73 M | 10.73 M | 10.73 M |
| List the elements | 0.27 M | 0.39 M | 0.39 M | 0.39 M |
| Match repeats with the hint | 3.80 M | — | 4.02 M | 4.02 M |
| SipHash | 1.42 M | 13.58 M | 8.98 M | 8.98 M |
| Sort, or check the order | 0.05 M | 9.35 M | 0.28 M | 0.28 M |
| Code the set, or check the table | 0.28 M | 1.44 M | 1.44 M | 1.31 M |
| Hash the filter | 0.02 M | 0.10 M | 0.10 M | 0.19 M |

- **SipHash is the largest cost that outpoints add.** The zkVM is a 32-bit
  machine, so 64-bit arithmetic is slow. With the hint, the guest hashes
  each distinct element once. Sorting hashes every occurrence.
- **A keyed hash that suits the zkVM is the next thing to try.** The sort
  order and the filter would both use it, so it would be a new filter type.
  The sort hint would then no longer give BIP158 filters. The accelerated
  SHA-256 costs about 720 cycles for a short call in the model, against about
  910 for SipHash on A's elements here, so it alone would save little.
- **Parsing and matching repeats matter too.** Together they take 20% of the
  cycles for A with the hint. Nobody has tried to make them faster.
- **The basic filter was not counted.** It needs previous transactions, at
  24.9 million cycles for a busy block in the hashing model, and the guest
  for that does not exist. None of these counts covers checking that the
  block is in the header chain.

The executor gave the journal of the native check for all 72 claims: four
filters, three methods, three blocks and two builds. Each build also refused
every bad claim, 21 changes over the three methods, for each of the four
filters on the small block. They cover a changed transaction, another Merkle
root, a missing byte, a wrong N, a missing position, two elements in one
position, positions in reverse, and an empty or short table. The guest
halts with status 1, as it also does if it panics. It prints nothing in the
first case, and the host requires that.

The hashing part of the model holds. Computed from each block's own
transactions, the model gives 1.36, 12.19 and 5.87 million cycles for the
txids and 1.36, 11.70 and 1.90 million for the Merkle trees. Measured
counts are 84% to 117% of those, over both builds. That comparison is a
session calculation with no checked-in command.

## What the plan got wrong

- **Duplicates.** The plan's sort hint required strictly increasing values,
  and gave equal values one position. btcd removes equal scripts, not equal
  values. When two scripts have one value, it keeps both. The old rule would
  have rejected that filter, and nothing in it checked N. A test makes such
  a collision, and compares the result with btcd.
- **The fuse filter's N.** The plan did not say that the fuse filter needs
  the same check of N. It does, because N fixes the table's size. That is
  why the fuse filter saves almost nothing.
- **The same-block failure case.** Leaving a spent outpoint out of a filter
  does not hide a spend in the block that paid the wallet. The wallet finds
  that block by the created script. Leaving out the script does hide both.
- **The early BIP158 drafts.** The plan recalled them from memory. They did
  hold outpoints. [Sources](../../raw/sources.md)

## Limits

- **One epoch.** The wallets, sizes and blocks all come from 2,016 recent
  blocks. Older blocks have other mixes of scripts and batch payments.
- **Sampled wallets.** They do not match real users, and 20 scripts per
  wallet is a choice. Large batch payments are common, but how often a user
  is in one is not measured.
- **Three blocks.** They give cycle counts for three sizes, not a mean for
  the epoch or the chain. No cost for the whole chain follows from them.
- **The executor only.** Proving time, segments and joining filter proofs
  were not measured. The guest has no image ID to pin yet.
- **The parser is new.** It agrees with btcd on every block of the epoch,
  and the tests cover truncation, changes and trees that share a root.
  Nobody has reviewed it outside this repository.
- **A wrong filter in a chain of filters.** A client still has to learn
  which filter is right. A proof binds the filter to its block, not the
  other way round.
