# When private retrieval pays

The archive is public and the wallet is cold. Those two facts decide most of
the question. Only the query is secret, so every technique built to hide data
from its own server is out. The wallet has no state, so every technique that
needs a hint, a position map or keys parked at the server pays for them on
each restore. What remains is filters, two-server retrieval with a batch
code, stateless single-server retrieval over a small table, and an enclave as
a separate trust tier.

**Short answer.** Private retrieval is useful for a cold restore that reaches
back more than a few weeks, when two independent operators serve the same
snapshot. A batched two-replica restore of 41 scripts is projected at 0.75 MB
and about 140 server core-seconds against a 128 GiB table, where a one-year
BIP157 scan downloads 1.15 GB. It is useful from a single server only for a
small number of lookups against a table of a few gigabytes. It is not useful
for following the tip, and no ORAM whose client is the wallet is useful at
all. The saving over a filter scan is bandwidth and restore time. The privacy
gain over a careful filter client is small, and the gain over an
address-index server is the whole point.
[Go measurements](../experiments/retrieval/README.md)

## What changed since the earlier studies

The wallet-scale and backend studies priced one layout: an archive cut into
2,016-block epochs of 5,037 shards, a sorted directory searched in eleven
probes, a fixed page budget per script per epoch, and a full-length selector
per read. Their totals follow from that layout. Routed XOR cost 78 MB for 41
scripts over a year only by naming the shard to the server. Hiding the shard
cost 389 GB. SkrrtPIR projected to 492 MB and DuetORAM to 1,018 MB.
[Wallet-scale study](../simulations/walletscale/README.md) ·
[Backend projection](../experiments/privatecompare/README.md)

Three changes to the layout remove most of that cost, and each is measured
in Go on the same table.

| Change | Effect at 2^20 slots, 41 scripts | Source |
| --- | --- | --- |
| Three hashed candidate slots replace the binary search and the per-epoch schedule | 123 reads per restore at any wallet age, where the epoch layout made 27 × 41 × 22 = 24,354 | PBC, ETH-SHARD |
| A distributed point function key replaces the selector | 258 bytes per replica per read, where the selector is 131,072. Upload falls from 32.2 MB to 63 kB | BGI |
| A batch code replaces one scan per read with three table copies scanned once | Server time falls from 12.9 s to 0.28 s. The whole table is one selection domain, so no shard is named | PBC |

Folding the selector up the Merkle tree returns each row's path at a cost of
64 scanned bytes per row. The reference stores the path beside the row, which
is 640 bytes per row at this depth. [Table package](../experiments/retrieval/twoserver/twoserver.go)

The filter columns of the earlier studies stand. Their PIR columns describe
that layout and should not be read as the cost of private retrieval.

## Families that do not fit

**Searchable encryption, structured encryption and oblivious-PRF tokens.**
These hide an owner's index from the server that stores it. The search token
is a deterministic function of the keyword. Here the server holds every
script in the clear and can evaluate the token function over all of them, so
it inverts every query that has history. In the Go run it recovered three of
three such scripts, and linked five unused scripts to the earlier restore
once they appeared on chain. Truncating the token to a bucket prefix gives
one query k-anonymity, as deployed password checkers do. A wallet sends one
prefix per script, and that set is a fingerprint. Against 1.4 billion
scripts, a wallet with three on-chain-linked addresses is unique at every
bucket size from 83 to 21,000 scripts. An oblivious PRF adds nothing for the
client when the data is public. It exists to stop clients enumerating a
private corpus. The one idea worth keeping from this literature is
volume-hiding layouts, which are the same hashed tables used under keyword
retrieval. [SSE-LEAK, PWCHECK and BIP37LEAK](../raw/sources.md) ·
[Token experiment](../experiments/retrieval/tokenleak/tokenleak.go)

**Private set intersection.** Labeled PSI pays to hide the server's set from
the client. The chain is public, so that work buys nothing, and what remains
is keyword retrieval. Published runs with 288-byte labels stop at 2^22 server
items. No result at 2^28 or above with labels was found. [APSI](../raw/sources.md)

**ORAM with the wallet as client.** An ORAM server stores ciphertext that
one client can read and that every access rewrites. For a public table the
wallet must first download and authenticate the table, then upload its own
encrypted tree. In the Go run that is 268 MB down and 2.27 GB up for a
256 MiB table, plus a 4 MB position map, before the first read. At 128 GiB
the setup is 1.25 TB. A seed restore starts with no position map, so the
setup repeats. Mutually distrusting wallets cannot share one tree either: a
multi-client ORAM secure against malicious clients needs server work linear
in the database. [PATHORAM and MCORAM](../raw/sources.md) ·
[Path ORAM package](../experiments/retrieval/pathoram/doc.go)

**Two-server ORAM with client state.** DuetORAM, S3ORAM and their relatives
keep the single trusted client. DuetORAM's client builds both trees and holds
a position map of O(N log N) bits. Its read is a two-server XOR selection
over one tree path, and every read writes to the root. The repository's
1,018 MB figure follows from the paper's formulas and is a lower bound for a
model that cannot serve a cold wallet. Its 7.9 TB setup and 48 GB of position
arrays are the cost of that mismatch. [DUET](../raw/sources.md)

**Distributed ORAM among servers.** Floram and Duoram read by evaluating a
point function over shared memory with linear local work. When the data is
public and read-only, the sharing and the write path fall away and what is
left is the two-server read measured here. The sublinear designs keep a
secret reshuffled layout among three co-located honest-majority servers and
serialize accesses for the whole cluster. No deployment of one as a public
lookup service was found. [DUORAM and GIGA](../raw/sources.md)

**Hint-based and preprocessing single-server schemes.** SimplePIR's hint is
117.5 MB for the 0.94 GB Go table and 121 MB at 1 GB in the paper. It grows
with the square root of the table and is projected at 2.06 GB for 128 GiB.
Piano-class schemes have the client stream the whole database. Respire,
Pirouette and ZipPIR park 3.9 MiB to 1.2 GiB of per-client keys or
precomputation at the server. All suit a returning client. A cold restore
pays the setup every time, and stored keys make its queries linkable.
[SPIR, PIANO, RESP, PIRO and ZIP](../raw/sources.md)

## Families that remain

| Family | Trust | Operator observes | Cold transfer for 41 / 1,001 scripts | Server work per restore | Evidence |
| --- | --- | --- | --- | --- | --- |
| BIP157 filters and matched blocks | Filter-header chain | Which blocks are fetched, and when | 1,155 MB per year scanned, at any watch-set size | Static files | Measured filters, modeled scan |
| Two-server DPF with a batch code | Two operators that do not collude | Batch size and timing | 0.75 MB / 16.1 MB at 128 GiB | About 140 core-seconds, three table copies in memory per replica | Go measurement at 256 MiB, projected |
| Stateless single-server retrieval | Lattice assumptions | Read count and timing | 48 MB / 1,178 MB at 16 GiB with InsPIRe-size queries, 324 MB / 7.9 GB at 32 GiB with YPIR-size queries | One full scan per read without batching | Published sizes on this read schedule |
| Stateless single-server batches | Lattice assumptions | Batch count and timing | Tens of megabytes by the SkrrtPIR tables | Core-hours per restore. No parameters above 8 GiB | Published, preprint only |
| Enclave-hosted ORAM | Hardware vendor, attestation and physical custody | Read count. Every read, if the enclave is broken | 0.23 MB / 5.7 MB | Under one core-second | Published systems, Go path measurement |
| Clear index over Tor, one circuit per script | Tor, and no timing correlation | Every script, unlinked until chain analysis relinks them | About the clear-index bytes plus circuit overhead | Index lookup | Deployed pattern |

[Projection](../experiments/retrieval/README.md#projected-to-archive-scale) ·
[ETH, YPIR, SKRRT, OBLIV, SIGNAL-ORAM, TEEFAIL and WASABI](../raw/sources.md)

**Two-server retrieval is the sweet spot on cost.** A key of a few hundred
bytes selects one row from the whole table. With the batch code a restore
costs three scans of the table at each replica whatever the watch-set size.
One core read 6.6 GB/s here. A published system reports 204 core-seconds
per request over 305 GiB, about twice what that rate predicts.
The cost that remains is organizational: two operators with a credible
reason not to collude, each holding roughly three times the table in memory
per supported batch size. [LIGHTWEB](../raw/sources.md)

**Single-server retrieval is bounded by upload and by one scan per read.**
A stateless read costs 0.4 to 2.5 MiB and grows with the table. Unused
lookahead scripts cost exactly as much as used ones, because the schedule is
padded. Reading a tag table first lowers that to the price of a read on a
table one thirty-second the size, which is two to three times less. A filter scan pays nothing extra for them. At InsPIRe-size queries a
one-year filter scan is cheaper beyond roughly a thousand scripts, and at
YPIR-size queries beyond roughly 150. Batched stateless schemes would change
this. The one candidate is a recent preprint without code, and nothing
published reaches past 8 GiB.

**An enclave is cheaper than everything and trusts the most.** Signal runs
Path ORAM in SGX at a billion records, and a published key-value store
reports 50 µs per access at 2^30 entries. The Go path measurement gives 24 µs
at 2^20. The adversary in this design is the archive operator, who owns the
machine. Interposer attacks demonstrated in 2025 extract attestation keys
from current hardware, and vendors treat physical access as out of scope. An
enclave therefore belongs beside the two-server profile as defence in depth,
with results still verified against the manifest so a break costs privacy
and never integrity.

## How each cost scales

Three wallet properties move the comparison: how far back the rescan reaches, how many scripts the wallet watches, and how often those scripts were used.

| System | Rescan length | Watched scripts | Usage |
| --- | --- | --- | --- |
| BIP157 | 2.9 MB per day and 1.07 GB per year of filters and filter headers | No effect until false positives matter | 1.5 MB per distinct matched block |
| Two-server DPF with a batch code | No effect | 16 to 18 kB per script at 128 GiB | Only through overflow pages, which are unmeasured |
| Stateless single-server | No effect | 1.2 MB per script at InsPIRe-size reads over 16 GiB, 7.9 MB at YPIR-size reads over 32 GiB | The same |
| Enclave-hosted ORAM | No effect | About 6 kB per script | The same |

A long rescan favors retrieval and the margin widens with age. A small watch set favors retrieval linearly and does nothing for filters. Rarely used scripts favor filters, because fewer matched blocks leave only the filter download, while retrieval pads an unused script to the cost of a used one. A heavily reused script is the opposite case: a thousand matched blocks are 1.5 GB against a few pages of events.

The rescan length at which each profile's cold transfer equals the filter download alone, before any matched block:

| Scripts | Two-server batch, 128 GiB | Single server, InsPIRe-size reads, 16 GiB | Single server, YPIR-size reads, 32 GiB |
| ---: | ---: | ---: | ---: |
| 41 | 6 hours | 16 days | 110 days |
| 201 | 1.2 days | 80 days | 1.5 years |
| 1,001 | 5.5 days | 1.1 years | 7.4 years |

The two-server column is projected from the Go run. The single-server columns price published read sizes on three reads per script and were not rerun. The retrieval totals cover locators. BIP157's total includes whole blocks, so a wallet that needs transaction bodies adds a clear fetch or a second table to the retrieval side. A wallet that already holds the filters pays only for matched blocks, 81 MB for 53 of them, which is level with the single-server read at 41 scripts and still far above the two-server batch. [Receipt](../experiments/retrieval/receipt.json) · [Published reads](../experiments/retrieval/README.md#projected-to-archive-scale)

## When each is the right tool

| Wallet situation | Use | Why |
| --- | --- | --- |
| Following the tip, or offline for days | BIP157 | A day of filters is about 3 MB. No archive is fresher than the tip |
| Cold HD restore over months or years, two independent archives available | Two-server DPF with a batch code, then filters from the snapshot height | Under 1 MB for 41 scripts and 16 MB for 1,001, at any age |
| The same restore with one archive | BIP157. Single-server retrieval only for a watch set below about 100 scripts on a table of a few gigabytes | Padding makes every unused script cost a full read |
| One known script or outpoint, such as a channel funding output | Single-server retrieval over a UTXO-scale table | Two reads of about 0.4 MiB each beat any scan |
| A heavily reused script | Either retrieval profile, with overflow pages | A page of events replaces megabyte blocks, which was RFC 0001's motivation |
| An operator who will not run a second replica but will run an enclave | Enclave ORAM, declared as its own trust tier | Clear-index bytes. Privacy rests on hardware custody |
| A wallet that accepts unlinkability in place of secrecy | Clear index over Tor, one circuit per script, jittered | Cheapest. A restore burst and chain analysis can relink it |

The crossover against filters is not a watch-set size any more. A batched
two-replica restore costs less than a filter scan for any wallet more than a
few hours behind the tip. The question is whether its preconditions hold.

## What still decides deployment

1. **Completeness of the index.** A proof under the manifest shows a row is
   in the committed table. It does not show the table holds every script, or
   that each key sits in one of its candidate slots. A sorted directory needs
   the same assurance about ordering. This is the construction proof tracked
   in the proofs milestone, and no retrieval scheme supplies it.
2. **A second operator.** Discovery can check that two replicas serve the
   same snapshot. It cannot establish that they are independent. The one
   live Bitcoin demo with a two-server backend describes its second server
   as a home machine run at best effort. [BTCAUTH](../raw/sources.md)
3. **Memory.** Three copies of a 128 GiB table per batch size per replica is
   about 430 GiB. A few public batch sizes multiply it.
4. **History length.** The experiment gives each script one slot. Scripts
   with more events than a slot holds need overflow pages and a second batch
   at the same cost. The distribution of events per script on mainnet sets
   the slot size and has not been measured here.
5. **Bodies.** A locator-only restore fetches transactions in the clear and
   names them to the body server. A private body table is as large as the
   chain. Whether a wallet needs bodies at all once the index is
   authenticated is an open design question.
6. **Freshness.** A snapshot is rebuilt per epoch. The wallet follows the
   tail with filters, as the handoff already does.
7. **What stays visible.** Batch size, timing, network origin, and whether a
   client reacts to a failure a replica induced.

## Past this design point

The batched two-replica read is close to a floor for its assumptions. Upload is one logarithmic key per bucket, download is the row and its path, and a stateless server without preprocessing has to touch the table at least once where this design scans three copies. Further gains come from changing an assumption.

- **A smaller first table.** Most of a restore is unused lookahead, and for those scripts the wallet needs one fact: whether the script was ever used. A two-byte tag table read first, with keyword slots fetched only for tag matches under a public bound, was measured in Go. It cuts server time 13 times for unbatched DPF reads and 11 times for the hint-based single server, where the server pays per read. It does not cut the batched scan, which already reads the keyword table a fixed three times: there transfer falls 39% and server time rises a fifth. An earlier version of this page expected the scan itself to shrink. Priced with published stateless reads, a single-server restore becomes two to three times cheaper to talk to and six to nineteen times cheaper to run, and a thousand-script restore is still 2.7 GB. [Membership first](../experiments/retrieval/README.md#membership-first)
- **Returning clients.** The cold constraint binds the first contact only. A wallet that keeps state can use hint-based or offline-online reads with sublinear server time.
- **An asymmetric second server.** A hint server beside one full replica would relax the cost of two operators each holding three copies.
- **Stateless single-server batches.** A reviewed implementation at tens of gigabytes would remove the non-collusion assumption. This is the change that would move the best design.

[PIANO, BTCAUTH and SKRRT](../raw/sources.md)

## Next measurements

- Build the hashed directory from the bounded mainnet extraction and record
  events per script, slot overflow and the page budget it implies. Usage is
  the one axis above with no data behind it.
- Run the batched read across cores at 16 GiB or more and record memory
  bandwidth, which the single-core rate cannot predict.
- Put the two-replica read behind the admission and wallet handoff
  references, so the fixed schedule is exercised end to end.
- Price a stateless batched single-server read from a primary table once an
  implementation exists, at the same schedule and table.

## How far the sources were checked

A delegated literature pass on 2026-11-27 read primary tables for YPIR,
Respire, Pirouette, ZipPIR, SimplePIR, the authenticated-PIR papers, the
batch-PIR paper, DuetORAM, Duoram, BITE and the Ethereum and BitcoinPIR
project pages. The ePrint full texts were unreachable from the session, so
InsPIRe, ReinsPIRe, ESCAPE, SkrrtPIR and several ORAM papers were checked at
their abstracts only. The catalog marks each entry. Path ORAM constants, the
DPF construction and the batch-code construction were implemented from the
published descriptions and verified by the Go tests, without re-reading the
papers in this pass. [Source catalog](../raw/sources.md)
