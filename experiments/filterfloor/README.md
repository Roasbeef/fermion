# How few bytes can peer-served filters cost?

On 2,016 recent mainnet blocks, a BIP158 basic filter is already within 23%
of the least a single public filter per block can cost a 41-script wallet.
Tuning its precision saves 11%. The large savings come from changing what the
filter contains: a taproot-only filter is **11% of the basic filter**, and
dropping spent scripts takes another 39%. Every design here still costs a
fixed amount per block scanned, from 989 MB per year for BIP158 down to 38 MB
for the narrowest staged flavor. A query between two peers costs 15 MB per
year at 41 scripts and grows with the watch set instead.
[Receipt](receipt.json) · [What it means for the design](../../wiki/filters.md#measured-floor-on-modern-blocks)

## What ran

The window is difficulty epoch 484, heights 975,744 through 977,759, pinned by
the hash of its last block. The raw material is every block, the previous
outputs each block spends, and the source's own filters, all from block-dn.
Nothing is modeled below the filter: every size is a Golomb-coded set built by
btcd's encoder over the block's real scripts.

- **Independent check.** For every block the harness rebuilds the basic
  filter and four type-restricted filters and requires them to equal the
  source's bytes. All 2,016 basic and 8,064 flavor filters matched. A
  mismatch aborts the run.
- **Guard.** Each design replays against real filters for sampled wallets
  and must reach every block that holds a wallet script. No design missed a
  block.
- **Held out.** Precisions are tuned on the first 1,008 blocks and every
  figure is reported on the second 1,008.

```sh
go test -mod=readonly ./experiments/filterfloor
go run -mod=readonly ./experiments/filterfloor -data /path/to/raw fetch
go run -mod=readonly ./experiments/filterfloor -data /path/to/raw \
  -out experiments/filterfloor/receipt.json analyze
```

`fetch` downloads 7.8 GB and took 14 minutes. `analyze` took 67 seconds on
four cores of a 2.10 GHz Xeon. The tests need no network. The raw blocks stay
outside the repository. [Fetcher](fetch.go) · [Digest and check](data.go) ·
[Analysis](analyze.go)

## What a block contains

Means over the 2,016 blocks.

| Quantity | Per block |
| --- | ---: |
| Serialized size | 1,676,345 B |
| Transactions | 4,199 |
| Outputs, excluding OP_RETURN | 7,349 |
| Inputs | 7,719 |
| Distinct filter elements | 6,986 |
| of which created in the block | 3,989 |
| of which only spent in the block | 2,997 |
| Basic filter | 18,387 B |

| Script class | Distinct elements | Share | Source's filter |
| --- | ---: | ---: | ---: |
| P2WPKH | 4,675 | 67% | 12,305 B |
| P2PKH | 863 | 12% | — |
| P2TR | 690 | 10% | 1,819 B |
| P2SH | 492 | 7% | — |
| P2WSH | 253 | 4% | 668 B |
| Other | 13 | 0.2% | — |

A filter costs 21.06 bits per element at BIP158's precision and 2.06 bits
above its Golomb-Rice parameter at every precision tried.

## Do unions across blocks shrink?

They do. Distinct scripts in a union, as a share of the sum of its blocks'
elements:

| Range | All scripts | Created outputs only | Distinct scripts per range |
| ---: | ---: | ---: | ---: |
| 1 | 1.000 | 1.000 | 6,986 |
| 16 | 0.807 | 0.892 | 90,212 |
| 144 | 0.626 | 0.798 | 629,819 |
| 1,008 | 0.468 | 0.662 | 3,296,152 |
| 2,016 | 0.424 | 0.614 | 5,970,980 |

The 16-block figure confirms the 80% the wallet-scale model assumed. The
epoch holds 2,962 distinct scripts per block, where that model assumed 4,000,
and 15,068 outputs and inputs per block, where it assumed 17,400.
[Wallet-scale study](../../simulations/walletscale/README.md)

Shrinking the set does not make range filters win. A union says which range
to open and nothing about which block, so each true hit costs sixteen full
filters. At 41 scripts a 16-block union is 502 MB per year and a 144-block
union 525 MB, against 531 MB for the per-block staged design below. At a 1%
hit rate the 144-block union costs more than BIP158.

## Designs priced on the held-out week

Bytes are per year of blocks scanned, for a wallet whose transactions touch
0.1% of blocks. They cover everything up to knowing which blocks to fetch,
plus blocks fetched by mistake. The blocks that truly hold a wallet
transaction are the same for every design and are left out. A request counts
when its target depends on the wallet.

| Design, 41 scripts | Bytes per year | Wallet-dependent requests per year |
| --- | ---: | ---: |
| BIP158 basic filter | 989 MB | 0 |
| One filter per block, tuned to P=16 | 883 MB | 0 |
| Tuned P=8 filter, then the full filter on a match | 581 MB | 5,679, of which 0.9% name a true block |
| Tuned P=8 filter, then its remaining bits | 531 MB | 5,679 |
| Created outputs only, P=19 | 566 MB | 0 |
| P2WPKH only, P=19 | 661 MB | 0 |
| P2WPKH, created only, staged | 213 MB | 5,679 |
| P2TR only, P=19 | 110 MB | 0 |
| P2TR, created only, P=19 | 67 MB | 0 |
| P2TR, created only, staged | **38 MB** | 5,679 |

- **The floor is close.** An ideal filter of log2(M) bits per element, at
  the best M for the wallet, costs 805 MB per year over all scripts. BIP158
  is 1.23 times that and the tuned filter 1.10 times. No single public
  filter per block can do much better for this element set.
- **Precision follows the watch set.** One script tunes to P=10 and 624 MB.
  At 1,001 scripts P=19 is already the best on the grid, and 117 MB of the
  1,102 MB is blocks fetched on false matches.
- **Staging trades bytes for requests that are mostly cover.** A coarse
  first filter matches 108 blocks a week by chance for 41 scripts. The
  wallet asks for each one's full filter. Fewer than one request in a
  hundred names a block it cares about.
- **Flavor is the large lever, for now.** Taproot scripts are 10% of
  elements, so a taproot wallet scans a tenth of the bytes with no request
  at all. A P2WPKH wallet saves a third. The saving shrinks as a class
  grows.
- **Created-only filters need another way to see spends.** They find
  receives and any spend that pays change back to the wallet. A sweep to an
  outside script is invisible. A per-block filter of spent outpoints would
  hold 7,719 elements, more than the basic filter, so the saving holds only
  where spentness comes from elsewhere, such as a UTXO proof at the tip.
  Spent outpoints also make a filter cheaper to prove. A
  [planned prototype](../../docs/proof-wave.md#created-scripts-and-spent-outpoints)
  weighs that against the download and tries smaller sets.

Staging stops paying when the wallet is busy. In the replay of 1,001 scripts
with twenty reused ones, 435 of 1,008 blocks held a wallet script. The staged
design then downloaded 25.1 MB of filters where plain BIP158 downloaded
18.9 MB, and the 16-block union 30.5 MB.

## Scan time

Testing a wallet against every full-precision filter took 0.24 s for 41
scripts and 0.29 s for 1,001 over 1,008 blocks, on one core with btcd's
matcher. That is 12.5 and 15.0 seconds per year scanned. Bandwidth, and not
matching, bounds a rescan on this hardware.

## A query between two peers

The alternative to public objects is a private query. Two peers hold the same
deterministic table and each answers a distributed point function read.
Sized from the measured epoch, one table per 2,016 blocks indexes 5.97
million scripts in 0.51 GB. Byte counts use the batched read measured in the
retrieval experiment. [Retrieval experiment](../retrieval/README.md)

| Scripts | Transfer per epoch table | Per year of rescan | Both peers read, per table |
| ---: | ---: | ---: | ---: |
| 41 | 0.59 MB | 15.4 MB | 3.1 GB |
| 201 | 2.71 MB | 70.6 MB | 3.1 GB |
| 1,001 | 12.6 MB | 329 MB | 3.2 GB |

Per-epoch tables grow with rescan length and watch-set size both. One table
over all history removes the first: 0.75 MB for 41 scripts and 16.1 MB for
1,001 at any age, projected. No table here was built or served. This prices
the read, and assumes a commitment chain like filter headers and two peers
that do not collude.

## Against the four goals

| Goal | Public filters | Two-peer query |
| --- | --- | --- |
| Fast | 12 to 15 s of matching per year scanned. One or two round trips per file | About half a core-second per epoch table at each restore, at the single-core rate measured elsewhere |
| Minimal bandwidth | 989 MB per year, 67 MB zero-request for a taproot wallet, 38 MB staged | 15 MB per year at 41 scripts with epoch tables, under 1 MB with one table |
| Private | Nothing wallet-dependent is sent, or mostly-cover height requests when staged | Each peer sees a batch size. Two colluding peers see everything |
| Longer rescans | Linear in blocks | Linear with epoch tables, flat with one table |
| Many scripts | Flat until false matches bite near a thousand | Linear, 16 to 18 kB per script per table |

## Limits

- **One epoch.** Two weeks in November 2026. Script-class shares and reuse
  drift, and the yearly figures multiply a per-block mean by 52,560.
- **Synthetic wallets.** Hit rates are parameters. The replay samples real
  scripts, which favors heavily reused ones.
- **Unauthenticated partial objects.** A tuned or type-restricted filter has
  no header chain today. Skipping a block on its negative needs a commitment
  for that flavor, as the basic filter has.
- **Precision grid.** P stops at 19. Small flavors with a thousand scripts
  sit 1.8 to 2.4 times above their floor and would want more.
- **One source.** Blocks, spent outputs and filters come from one server.
  The header chain is pinned by a hash two explorers agreed on, and the
  rebuilt filters tie the three inputs to each other.
- **No peer protocol ran.** Message framing, capability negotiation and
  latency are not measured.
