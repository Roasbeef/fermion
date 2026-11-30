# Which filters are cheaper to prove?

This prototype tests filters of created scripts and spent outpoints, and two
ways for a guest to check a filter without sorting. It covers stages 1 to 4
of the [plan](../../docs/proof-wave.md#prototype), and the proofs of single
blocks from stage 5. It does not join them. No RFC adopts any filter here.

- **A works, and B and C do not.** A holds every spent outpoint. Over
  difficulty epoch 484 it found every receive and spend, for 120 wallets in
  six profiles. An ordinary wallet downloaded 62 MB
  of filters and false blocks with A, and 37 MB with the basic filter. B and
  C hold txids. A txid covers everyone in a batch payment, so wallets fetch
  blocks in which somebody else spends. That took 294 MB with B and
  281 MB with C.
- **The sort hint gives the exact BIP158 filter and saves 12% to 29% of the
  guest's cycles.** It matched btcd's and block-dn's basic filter on all
  2,016 blocks.
- **The fuse filter does not pay.** Its check costs within 0.4% of the
  hint's at `-opt=2`, because both need the same proof of N and the same
  number of hashes. At `-opt=z` it costs 0.2% to 4.4% less. The
  filter is 23% to 28% larger, and a prover can make it match scripts that
  it chooses.
- **SipHash was missing from the cost model.** It takes about 750 to 1,380
  cycles for each distinct element, depending on the filter and the build.
  With A it takes about 910 to 940 at `-opt=2`. The model's SHA-256 figures
  hold for go-zkvm's package. In a session calculation, its txids and Merkle
  trees took 84% to 117% of what the model gives. Direct calls take less.
- **Direct SHA-256 calls save 18% to 36% of A's cycles at `-opt=2`**, and
  14% to 31% at `-opt=z`, with the same bytes. The same accelerator is called with less code around it. A new hash
  in place of SipHash would also need a new filter type. Direct SHA-256
  projects to 15.0% more on the median block, and Poseidon2 to 17.9%.
  [Cheaper hashes](#cheaper-hashes)
- **Filter A is proved for three blocks.** On one RTX 4090, direct SHA-256
  cut the median block's proof by 27%, from 107.7 to 78.2 seconds. The
  direct proof costs about $0.019 of GPU time. Every receipt is 223,323 bytes.
  [Proofs](#proofs-of-filter-a)

[Replay receipt](judge/receipt.json) · [Cycle receipt](cycles.json) ·
[Hash receipt](hashbench/hashes.json) · [Proof records](proofs) ·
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
5. **Proofs.** An RTX 4090 proves A for the same blocks.

Use the [filter floor fetcher](../filterfloor/README.md#what-ran) for the raw
blocks. It downloads 7.8 GB.

```sh
go run -mod=readonly ./experiments/filterfloor -data DATA fetch
go -C experiments/filterproof test . ./directsha ./hashbench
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

Totals at `-opt=2`, in millions of cycles, with direct SHA-256. They are
from the executor. [Proofs](#proofs-of-filter-a) cover only A with the hint. The last two columns compare the sort hint with sorting,
and the filter with the created-only one, both with the sort hint.

| Block | Filter | Sort | Sort hint | Fuse | Hint saves | Against created only |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Small | Created | 2.61 M | 1.86 M | 1.87 M | 29% | 1.00 |
| Small | A | 3.79 M | 2.81 M | 2.81 M | 26% | 1.51 |
| Small | B | 3.75 M | 2.76 M | 2.75 M | 26% | 1.48 |
| Small | C | 2.90 M | 2.12 M | 2.12 M | 27% | 1.13 |
| Median | Created | 25.35 M | 18.49 M | 18.48 M | 27% | 1.00 |
| Median | A | 37.47 M | 27.86 M | 27.80 M | 26% | 1.51 |
| Median | B | 36.41 M | 27.21 M | 27.15 M | 25% | 1.47 |
| Median | C | 30.17 M | 22.19 M | 22.17 M | 26% | 1.20 |
| Large | Created | 9.00 M | 7.94 M | 7.94 M | 12% | 1.00 |
| Large | A | 21.47 M | 17.71 M | 17.66 M | 18% | 2.23 |
| Large | B | 20.93 M | 17.16 M | 17.11 M | 18% | 2.16 |
| Large | C | 22.72 M | 18.88 M | 18.82 M | 17% | 2.38 |

Where the median block's cycles go, at `-opt=2`:

| Phase | Created only, hint | A, sort | A, hint | A, fuse |
| --- | ---: | ---: | ---: | ---: |
| Read the input | 0.70 M | 0.67 M | 0.72 M | 0.75 M |
| Parse | 4.18 M | 4.18 M | 4.18 M | 4.18 M |
| Txids | 5.12 M | 5.12 M | 5.12 M | 5.12 M |
| Merkle root | 2.65 M | 2.65 M | 2.65 M | 2.65 M |
| List the elements | 0.27 M | 0.39 M | 0.39 M | 0.39 M |
| Match repeats with the hint | 3.80 M | — | 4.02 M | 4.02 M |
| SipHash | 1.42 M | 13.58 M | 8.98 M | 8.98 M |
| Sort, or check the order | 0.05 M | 9.36 M | 0.28 M | 0.28 M |
| Code the set, or check the table | 0.28 M | 1.44 M | 1.44 M | 1.27 M |
| Hash the filter | 0.01 M | 0.06 M | 0.06 M | 0.14 M |

- **SipHash is the largest cost that outpoints add.** The zkVM is a 32-bit
  machine, so 64-bit arithmetic is slow. With the hint, the guest hashes
  each distinct element once. Sorting hashes every occurrence.
- **SHA-256 calls can be made much cheaper.** An earlier version of this
  page said that SHA-256 in place of SipHash would save little. It used the
  cost of go-zkvm's package. Direct calls cost about half as much as SipHash
  for an outpoint, and a quarter as much as the package for a Merkle node.
  The guest now uses them for txids and the Merkle tree.
  [Cheaper hashes](#cheaper-hashes)
- **Parsing and matching repeats matter too.** Together they take 29% of the
  cycles for A with the hint on the median block. Nobody has tried to make them faster.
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
txids and 1.36, 11.70 and 1.90 million for the Merkle trees. With
go-zkvm's package, measured counts were 84% to 117% of those, over both
builds. Direct calls take less than the model. That comparison is a
session calculation with no checked-in command.

## Cheaper hashes

[hashbench](hashbench) hashes the same three blocks' created scripts and
spent outpoints, with repeats, in the executor. It stops if a guest's sums
differ from the native ones. Nothing in this benchmark was proved. Counts
are user cycles, so they leave out paging. Proving time falls by less than
they do. [Proofs](#proofs-of-filter-a) No filter uses these hashes, and this section makes no security claim
about any of them. [Receipt](hashbench/hashes.json) ·
[Code](hashbench/hash.go)

```sh
go -C experiments/filterproof test ./hashbench
experiments/filterproof/hashbench/hashes.sh GO_ZKVM TINYGO \
  PLATFORM_ARCHIVE KERNEL_ELF R0VM BLOCKS OUT_DIR
```

`hashes.json` is copied from `OUT_DIR`. Two runs gave the same cycles for
every hash. That is a session check. The native code is checked against
other sources: the SipHash paper, the HalfSipHash vectors, CPython's
SipHash-1-3, Go's SHA-256, RISC Zero's own Poseidon2 guest test and a
big-integer version of the multilinear formula.

### What each hash costs

User cycles for each element, less those of an empty loop. A range covers
the three blocks. An outpoint is 36 bytes. Scripts have several lengths.

| Hash | Scripts, `-opt=2` | Outpoints, `-opt=2` | Scripts, `-opt=z` | Outpoints, `-opt=z` |
| --- | ---: | ---: | ---: | ---: |
| SipHash-2-4, as in BIP158 | 678–683 | 895 | 1,050–1,057 | 1,360 |
| HalfSipHash-2-4, 64-bit output | 651–658 | 908 | 991–1,000 | 1,378 |
| SipHash-1-3 | 484–487 | 607 | 763–766 | 945 |
| SHA-256, go-zkvm's package | 649–677 | 670–707 | 765–793 | 786–823 |
| SHA-256, accelerator called directly | 385–387 | 444 | 410–412 | 477 |
| Multilinear, two 32-bit lanes | 318–322 | 415 | 369–373 | 497 |
| Poseidon2, RISC Zero's accelerator | 321–322 | 356 | 364–366 | 435 |

- **Moving the bytes and calling SHA-256 cost more than SHA-256.** RISC
  Zero's guide gives 68 cycles for a block and 6 to start. The package
  copies each input, pads it and copies the result. The direct version
  hashes the key block once, then loads each element straight into one
  aligned block. Its result is the SHA-256 of the key block and the element.
- **Poseidon2 saves 88 cycles for an outpoint over direct SHA-256** at
  `-opt=2`, and 42 at `-opt=z`. Its key is hashed again with every
  element, and the SHA-256 key is hashed once for the block. So this
  overstates its cost a little for scripts that would fit one permutation
  without the key. It also needs go-zkvm code that does not
  exist, and a new hash for every client.
- **HalfSipHash saves 4% to 6% on scripts and costs slightly more on
  outpoints.** Its 32-bit words need twice as many rounds for the same
  data, and a 64-bit output takes four more.
- **The multilinear hash is close to Poseidon2, and it is not a
  cryptographic hash.** Search summaries say that its family is strongly
  universal for a random key. We did not read the proof. Our key comes from
  a public block hash, so even that result may not apply here.

### Merkle trees

The same direct calls hash a pair of nodes that are already next to each
other in aligned memory, with no copy. Both versions reject an equal pair.
Both roots equal the one in the block's header. Cycles for each node:

| Block | Nodes | Package, `-opt=2` | Direct, `-opt=2` | Package, `-opt=z` | Direct, `-opt=z` |
| --- | ---: | ---: | ---: | ---: | ---: |
| Small | 792 | 1,576 | 381 | 1,635 | 398 |
| Median | 6,808 | 1,576 | 380 | 1,635 | 397 |
| Large | 1,107 | 1,577 | 381 | 1,636 | 398 |

### What direct SHA-256 saves

[directsha](directsha) now hashes the filter guest's txids and Merkle tree.
It loads each transaction into aligned words with its padding, and it calls
the accelerator once for up to 64 blocks. Nodes are hashed where they are.
The bytes are Bitcoin's, so no format changes. These are counts for the
whole guest with the sort hint at `-opt=2`. The first column is the
[older guest](cycles-package.json), with go-zkvm's package. Both gave the
same 72 journals and refused the same bad claims.

| Block | Filter | Package | Direct | Change | Txids | Merkle tree |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Small | Created | 3.43 M | 1.86 M | −46% | 1.15 → 0.51 M | 1.25 → 0.31 M |
| Small | A | 4.38 M | 2.81 M | −36% | 1.15 → 0.51 M | 1.25 → 0.31 M |
| Median | Created | 32.45 M | 18.49 M | −43% | 11.01 → 5.12 M | 10.73 → 2.65 M |
| Median | A | 41.85 M | 27.86 M | −33% | 11.01 → 5.12 M | 10.73 → 2.65 M |
| Large | Created | 11.80 M | 7.94 M | −33% | 6.25 → 3.72 M | 1.75 → 0.43 M |
| Large | A | 21.60 M | 17.71 M | −18% | 6.25 → 3.72 M | 1.75 → 0.43 M |

Both versions use the same accelerator. The package also accepts input of
any size in pieces. In a session test on a copy of its code at `-opt=2`:

- One accelerator call takes 121 cycles for one block and 189 for two. The
  hash of a 64-byte pair needs three blocks, which is 363 cycles in three
  calls. The direct version takes 380, and the package took 1,447 there. In
  a whole tree it takes 1,576, which also covers comparing and copying the
  pairs.
- Copying 64 bytes takes 129 cycles if they are aligned and 247 if not.
- Resetting its state takes 31 cycles. Padding and clearing a block takes
  112 to 159.

`crypto/sha256` is not mapped to the accelerator. In a guest, it took
11,633 cycles for 64 bytes in a session test, and go-zkvm's `accel/sha256`
took 756. This guest already used `accel/sha256`.

The guest's loading code never runs natively. A self test hashes 301
lengths at four alignments, and pairs, inside both guest builds. The hash
runner stops if the result differs from the native one. It found a crash
for inputs of 4,088 to 4,095 bytes before any proof was made. A block with a
transaction of that size could not have been proved. The bug could not have
made a false proof. [Self test](directsha/selftest.go)

### What another hash would save

These are projections for A with the sort hint at `-opt=2`, on top of
direct SHA-256. Each one is a new filter type. They multiply the net cost
per element by each block's distinct scripts and outpoints. No filter guest
uses these hashes, and how such a guest compiles could change them first.
Only one can be chosen.

| Hash in place of SipHash | Small block | Median block | Large block |
| --- | ---: | ---: | ---: |
| Direct SHA-256 | 13.8% | 15.0% | 21.6% |
| Poseidon2 | 16.5% | 17.9% | 25.8% |
| Multilinear | 14.8% | 16.2% | 23.0% |
| SipHash-1-3 | 8.8% | 9.6% | 13.8% |

1. **Keep SipHash for now.** SipHash is the largest cost of A with direct
   SHA-256, at 32% of the median block's cycles. A new type needs a
   decision on its format and its own security review.
2. **If a new filter type is worth it, use SHA-256.** It gets most of
   Poseidon2's saving: 15.0% against 17.9% on the median block. It is also
   far better studied, and clients already have it.
3. **Do not adopt Poseidon2 for this.** Over direct SHA-256, it saves
   2.7% to 4.2% more of the cycles. That does not pay for a new
   assumption in a public format.

The header step hashes with go-zkvm's package too. Its gain is not
measured. A change there alters its image ID, so its proofs would have to
be made again.

### What is known about the security

- **The key is public.** It comes from the block hash. The SipHash paper
  leaves known keys out of its goals, and says that SipHash is not
  collision-resistant. Its authors say to use a secret key. The filter check
  does not rely on either, because it compares elements whose hashes are
  equal. [checkDistinct](distinct.go)
- **What is left is false matches.** Anyone can look for a script that
  matches an existing block's filter by accident. A random one matches with
  probability about 1/784,931, so this takes about that many tries with any
  hash. To aim a new block, a miner has to find its proof of work again for
  each new key. This is reasoning, not a proof. A new filter type needs its
  own review of this, above all with a linear hash.
- **Poseidon2 lost some of its margin in 2026.** Khovratovich's slides from
  10 May say that a round-skipping attack does not break the recommended
  parameters but substantially erodes their margin, and give it as the
  reason that the Poseidon Initiative moved to Poseidon1. A delegated
  reader read only the paper's abstract, and reported that it does not
  mention RISC Zero's parameters. Other 2026
  papers attack versions with fewer rounds.
- **RISC Zero already relies on Poseidon2.** Its proof system uses it, as
  the executor's paging does. Another use in a filter would be a separate
  assumption that clients make. A filter lasts longer than a proof system,
  because wallets check old blocks with it.
- **We could not confirm that Ethereum dropped Poseidon.** Two news articles
  from August 2026 say that it moves to SHA or BLAKE. The post that one of
  them cites could not be read.

[Sources](../../raw/sources.md): P2SKIP, POSINIT, SIPPAPER, LK14 and R0OPT.

## Proofs of filter A

Each proof is one succinct receipt for A's filter on one block, with the
sort hint. Its journal names the filter, the method, the block hash and the
filter's hash. A client also has to pin the image ID and check that the
block is in its chain. The proofs are not joined to each other or to the
header chain. [Prover](prove/main.go) · [Records](proofs)

One rented RTX 4090 proved all three blocks six times on 2026-11-30 UTC. It
alternated between the guest with go-zkvm's package and the one with direct
SHA-256: package, direct, direct, package, package, direct. All 18 receipts
were copied to the M4 Max. The unmodified CPU library verified each one
there and rejected eight forgeries of it. Those are seven changes to the
journal, in every place it appears, and another image ID. Run 2 also has its
[three receipts](proofs/4090/run2-direct). A test compares them
and all the records with the executor's journals, but only the prover's
`-verify` checks a proof. Times are means of three runs. The cost is the
direct time at $0.89 an hour, the price RunPod reported for the pod, which
is a session reading. It leaves out setup and storage.

| Block | Package | Direct | Time | User cycles | Segments | Time per segment | GPU cost, direct |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Small | 11.28 s | 8.21 s | −27% | −36% | 5 → 4 | 2.26 → 2.05 s | $0.0020 |
| Median | 107.68 s | 78.22 s | −27% | −33% | 48 → 34 | 2.24 → 2.30 s | $0.0193 |
| Large | 63.07 s | 53.57 s | −15% | −18% | 27 → 24 | 2.34 → 2.23 s | $0.0132 |

- **Time falls by less than cycles.** It follows segments more closely: 2.05
  to 2.34 seconds each, against 2.57 to 3.02 seconds for a million user
  cycles. User cycles leave out paging, and the direct guest has fewer of
  them in each segment. Paging is the likely reason, but the host does not
  report it, so it was not measured.
- **Every receipt is 223,323 bytes**, whatever the block's size. In the
  local checks, each took 10 to 18 ms to verify.
- **One GPU kept up with these blocks.** Each took less than 80 seconds with
  direct SHA-256. A block comes every ten minutes on average. A tip proof
  also needs the header chain, and a busier block than these can come.
- **The CPU differs from the earlier 4090 pod.** This one had a Xeon Gold
  6133 with a limit of 13.6 CPUs, and the GPU was 41% to 44% busy on average in
  each run. Compare the two guests with each other, not with the header
  proofs. One prover peaked at 13,380 MiB of GPU memory. The host library took
  15 min 22 s to build.
- **These blocks do not price the chain.** The cost per transaction differs
  by more than four times between them, because the work depends on inputs,
  outputs and bytes too. That needs per-block counts for the whole chain.
- **The first proof was made on the M4 Max.** On the hybrid Metal lane, the
  direct guest took 191.8 seconds for the small block, once.
  [Record](proofs/m4max/proofs.json)

[prove.sh](prove.sh) builds the direct guest and the prover, makes the three
proofs and verifies them. It stops if the guest does not have the pinned
image ID. The package guest is in commit `4c3bd5d`. Scripts outside this
repository started the runs on the pod, and wrote its GPU samples,
`machine.txt` and `setup.log`. `-verify` can also check run 2's receipts
where they are. `prove.sh` has not been run from start to end.

**The pinned image ID is for the guest built on macOS arm64.** The same
source can give another binary, and so another ID, on another host. The pod
had no TinyGo. It proved the `filter.bin` that the Mac built, so copy that
file to a Linux GPU host and run `filter-prove` with it.

```sh
experiments/filterproof/prove.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE \
  KERNEL_ELF HOST_LIBRARY BLOCKS DEVICE OUT_DIR
RISC0_DEV_MODE=0 OUT_DIR/filter-prove -lib CPU_LIBRARY -blocks BLOCKS \
  -image 802ac98b1689fe76506dba611f6e89b8a0afad38eacbc3acc5245e081e69dd7b \
  -verify experiments/filterproof/proofs/4090/run2-direct
```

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
- **Single-block proofs only.** They are not joined to each other or to the
  header chain. Created-only filters, B, C, the fuse filter and the plain
  sort were not proved. One GPU pod ran each guest three times.
- **The parser is new.** It agrees with btcd on every block of the epoch,
  and the tests cover truncation, changes and trees that share a root.
  Nobody has reviewed it outside this repository.
- **A wrong filter in a chain of filters.** A client still has to learn
  which filter is right. A proof binds the filter to its block, not the
  other way round.
