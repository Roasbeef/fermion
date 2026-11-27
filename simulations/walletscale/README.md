# When does a wallet restore use less bandwidth with PIR?

A cold wallet looking up one known script across a year of modern-sized blocks transfers an estimated 1.95 MB with publicly routed two-server XOR, 305 MB with routed single-server YPIR, or 1.16 GB with BIP157. Add 20 unused scripts on each HD branch and the estimates become 78 MB, 12.52 GB and 1.16 GB. The routed results assume a new archive service that sees which shard each script selects. The body service sees each selected transaction. Querying every shard brings XOR to 389 GB in the 41-script case. These are client upload plus download, in decimal units.

The PIR columns price one archive layout: 2,016-block epochs of 4,096-row shards, a sorted directory read in eleven probes, a fixed page budget and a full-length selector or native YPIR query per read. A later Go experiment replaces those with hashed slots, distributed point function keys and a batch code, and measures a two-replica restore of the same 41 scripts at 0.34 MB on a 256 MiB table with no shard named. Read the PIR columns as the cost of this layout. The filter columns do not depend on it. [Retrieval experiment](../../experiments/retrieval/README.md) · [Which families fit](../../wiki/retrieval-families.md)

## Where each approach wins

The one-year example holds the same 53 distinct matched heights, 64 unique transactions and 27 archive epochs fixed. All candidate blocks, including expected false positives, are fetched for the filter protocols. Both PIR backends use the same fixed read schedule. The second-to-last column fetches a full block for every true hit. The last queries every shard for each script, then uses direct body retrieval. [All 80 chart cells](results/chart.csv)

| Watched scripts | Cold BIP157 | Progressive | Range of 16 | Routed XOR + tx | Routed YPIR + tx | Routed XOR + blocks | All-shard XOR + tx |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 1,158 MB | 558 MB | 958 MB | 1.95 MB | 305 MB | 83 MB | 9.59 GB |
| 41 | 1,162 MB | 679 MB | 958 MB | 78 MB | 12.52 GB | 159 MB | 389 GB |
| 201 | 1,178 MB | 982 MB | 959 MB | 383 MB | 61.38 GB | 464 MB | 1.91 TB |
| 1,001 | 1,261 MB | 1,279 MB | 961 MB | 1,905 MB | 305.67 GB | 1,986 MB | 9.50 TB |

An existing full filter cache changes the decision again. At 41 watched scripts, fetching the BIP157 candidate blocks from that cache costs 85.6 MB. The routed XOR estimate also implies 179 GB of aggregate replica table reads before batching or caching. Server work, time to completion, operators and monetary costs are separate from client bandwidth.

For each pair below the first number is the largest total watch set for which routed XOR plus direct transactions beats cold BIP157. The second is the corresponding YPIR cutoff. One script supplies all hits, additional scripts have no history, and the empty column has no hits. Each boundary holds the wallet activity fixed, including the transaction and block counts. Dense wallets with activity on many scripts appear separately in the complete sweep. The public-route assumption materially changes these boundaries. [Thresholds for both time distributions](results/thresholds.csv) · [Full sweep](results/sweep.csv.gz)

| Horizon | Empty | 0.01% of blocks match | 0.1% match | 1% match |
| --- | ---: | ---: | ---: | ---: |
| 30 days | 435 / 2 | 443 / 2 | 466 / 2 | 760 / 4 |
| 1 year | 597 / 3 | 602 / 3 | 643 / 3 | 1,045 / 6 |
| 5 years | 617 / 3 | 621 / 3 | 663 / 3 | 1,079 / 6 |
| 10 years | 619 / 3 | 624 / 3 | 666 / 3 | 1,083 / 6 |

Repricing the 0.1% case using the historical window ending at height 965,089 gives XOR / YPIR cutoffs of 442 / 2 at 30 days and 615 / 3 at one year. At five years they span 709–735 / 4 and at ten years 370–804 / 2–4. These spans vary the missing filter payloads within a conditional envelope. Hit and nonhit blocks use the sample mean of their own era. The archive layout remains fixed, and the different end height changes epoch alignment. [Age-weighted crossings](era_thresholds.csv) · [Historical inputs](history.csv)

Both filter downloads and the number of epochs queried grow with age. Alignment matters especially for a 30-day wallet. At 10% dispersed density a single hot script overflows the central page budget at every horizon. Hatched cells in the plot indicate unavailable restores. The plot uses the same one-active-script slice and dispersed hits.

![Client transfer ratio across wallet age, lookahead and hit density](results/crossover.png)

## Ordinary wallets and heavy reuse

At a one-year birthday, 20 unused scripts on each HD branch and 0.1% dispersed hit density, increasing the number of independently active scripts changes the comparison as follows. As new scripts become active the generator permits multiple touched scripts or transactions in the same block. All six cases have 53 matched heights. [Full data](results/sweep.csv.gz)

| Active scripts | Total watched | BIP157 | Progressive | Range of 16 | Routed XOR + tx |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 41 | 1,162 MB | 679 MB | 958 MB | 78 MB |
| 8 | 48 | 1,163 MB | 698 MB | 958 MB | 91 MB |
| 24 | 64 | 1,164 MB | 739 MB | 958 MB | 122 MB |
| 96 | 136 | 1,172 MB | 886 MB | 958 MB | 259 MB |
| 256 | 296 | 1,188 MB | 1,077 MB | 959 MB | 563 MB |
| 1,024 | 1,064 | 1,267 MB | 1,287 MB | 961 MB | 2,025 MB |

The six imported 50,000-block mainnet workloads retain their published per-script block counts and exact union of matched heights. The fixture omits full transactions and the script assignment for most heights. We generated three consistent assignments and used one transaction per matched block as a lower-bound body workload. On the ordinary 24-script fixture the published basic-filter and candidate-block payload is 2.668 GB. The modeled publicly routed restore costs 43.0 MB with XOR and 6.79 GB with YPIR. Across the six workloads the default budget serves the ordinary wallet and cold vault in all three assignments. The power-user, CoinJoin, Lightning and custody workloads exceed the budget. The CSV includes all three seeds, five epoch/page policies and the observed candidate-block baseline. [Trace results](results/traces.csv) · [Fixture export](../../raw/wallet-fixtures.json)

The 96-script power-user trace illustrates the cost of body privacy. In seed 7 its hottest script has 568 events in one epoch. An allowance of 128 pages restores it at 1.07 GB for routed XOR and direct transactions. Fetching the full matched blocks raises the same lookup to 12.16 GB, close to BIP157 at 12.13 GB including modeled wire overhead. A clear transaction fetch accounts for most of the apparent saving in this case. [Trace results](results/traces.csv)

Reuse and clustering have distinct effects. In the one-year 24-active-script experiment, concentrating 90% of events on one script changes the peak pages required from 6 to 67 for dispersed activity and from 11 to 158 for clustered activity at 10% hit density. Each comparison preserves the exact heights, transactions and event counts. With 526 lifetime matched blocks and 90% concentration, spreading clustered activity over ten years requires six pages. Keeping those same hits in the latest 30 days requires 80. A wallet's birthday alone gives little information about its peak demand. [72 controlled cases](skew.csv)

The central policy reserves 11 pages of six events per script per epoch. Overflow yields an incomplete restore and the report leaves its usable transfer blank. For one hot script at 10% dispersed density, the one-year peak is 355 events. Reserving 64 pages serves it for 10.85 MB XOR or 1.05 GB YPIR against 9.15 GB cold BIP157. Shortening the epoch to 64 blocks also serves it with the original 11 pages, at 62.22 MB XOR or 9.30 GB YPIR. Raising the budget prices dummy page reads on every empty script too. Any adaptive retry would need its own disclosure policy. [Sensitivity results](results/sensitivity.csv)

## Inputs, disclosure and authentication

- **Wallets.** The main sweep covers 30, 365, 1,825 and 3,650 days at 144 blocks/day, ending at height 939,326. Active script counts are 0, 1, 8, 24, 96, 256 and 1,024. Unused lookahead is 0, 5, 20, 100 or 500 per branch, yielding up to 2,024 watched scripts. The zero-gap case uses the known keys with a minimum of one probe. Target distinct matched-block densities are 0%, 0.01%, 0.1%, 1% and 10%. Nonempty wallets use dispersed and clustered activity with seeds 7, 29 and 101. The generator distinguishes script events, transactions and matched blocks. Every queried script covers its entire wallet interval. No descriptor usage checkpoints, incremental gap-extension passes or per-address birthdays are assumed.
- **Bitcoin traffic.** The main grid holds the modern mean filter payload (20,387 B) and block size (1,536,050 B) stationary to isolate wallet effects. The former comes from 50,000 mainnet filters and the latter from 150 blocks sampled in the modern era. BIP157 includes cold filter headers/checkpoint messages, filter messages and candidate block requests/responses. The number of false-positive blocks is an expectation under the standard basic filter parameters. A separate age-weighted calculation ends at height 965,089. Exact recorded filter payload alone is 83.23 MB for its 30-day window and 1.023 GB for one year. Missing pre-709,656 filter measurements yield conditional sample-based ranges of 5.77–5.99 GB at five years and 5.77–13.38 GB at ten. The main grid does not replay those missing filters. [Input provenance and historical sample](calibration/README.md) · [Era-weighted results](history.csv)
- **P2P extensions.** The progressive column prices the current trusted stage-zero policy, grouped requests of up to 16, all three refinement stages for a candidate, and bounded catalogs. The catalog prototype runs on regtest and simnet. Mainnet use depends on an authenticated construction and pin. Range filtering uses the actual occupied 16-block ranges, modeled union payload of 80% of the corresponding child filter bytes, and a 96-byte allowance per range for authentication. A replay of real blocks later measured that share at 80.7%. The 50%/100% alternatives are in sensitivity.csv. Follow-up stage and range requests expose candidate heights or groups to their peer. CPU, SIMD, radio wakeups and latency require separate measurements. [Filter model](filters.py) · [P2P experiments](../../experiments/filterreplay/)
- **Archive geometry.** Every 2,016-block epoch in the central scenario has 17,400 events per block and an assumed 4,000 distinct epoch keys per block after within-epoch deduplication. Global address counts do not measure this last quantity. K nonempty script keys and E events require at most K + floor((E − K)/6) event pages. The model uses that upper count and ideal balanced packing to obtain 5,037 shards, each with at most 4,096 logical rows. Each row carries 512 bytes plus its Merkle path. Directory probes and page slots are padded even for absent scripts. A later replay of one real epoch measured 2,962 distinct scripts and 15,068 outputs and inputs per block, against the 4,000 and 17,400 assumed here. Routing all pages for a hot script to its shard and proving complete routing at this scale remain implementation questions. [Measured epoch](../../experiments/filterfloor/README.md#do-unions-across-blocks-shrink) [Archive model](pir.py) · [Parameters](results/parameters.json)
- **Client privacy and trust.** Public routing queries one shard per script per epoch. Its deterministic selector lets operators link probes or test known candidate scripts. Partition changes can give additional information across epochs. The model charges for descriptor requests, replies and sibling paths under an independently pinned epoch root, allowing up to one descriptor per script per epoch. It assumes the root and chain are already available. The all-shard alternative hides the selected shard by contacting them all on a fixed schedule, with request count, epochs, timing and subsequent body access still observable. XOR requires non-colluding replicas. Single-server YPIR hides the row from one server. Neither backend provides completeness of the index construction from a Bitcoin header alone.
- **Bodies.** A compact direct request reveals the block and transaction position to the body service. Each distinct transaction costs 674 B in this scenario, including 36 request bytes, four length bytes, a 250-byte stripped transaction and 12 SHA-256 siblings. This assumes independently trusted tree width and covers stripped inclusion. The model also prices fetching full matched blocks, which reveals their heights. End-to-end privately retrieved bodies, padding across clients, witness-inclusive proofs, transport setup, chain headers common to the profiles, retries and multi-client server throughput have separate costs. [Body profiles](../../rfc/private-body-retrieval.md)

## Measured backend transfers

The simulator reproduces all eight upload/download pairs in the matched small-archive receipt, covering both backends, both table sizes and both discovery workloads. A separate stock YPIR+SP run recovered random records in native classes from 2,048 through 262,144 rows. Upload per read grew from 487,424 B to 2,308,096 B while download stayed at 12,288 B. The attempted 524,288-row run received SIGKILL without a completed measurement. The wallet model uses only the two classes supported by the bounded Fermion archive. The larger runs measure the primitive. [Calibration](results/calibration.csv) · [Fermion receipt](../../experiments/ypir/wallet-receipt.json) · [Stock YPIR commands and measurement receipt](ypir-shapes.json)

## Reproduce

Run from the repository root with Python 3.12 or newer. These commands rewrite the checked-in results in place. To check a change, pass `--out` or `--output` with a temporary path and compare, as the [workflow](../../.github/workflows/wallet-scale.yml) does. The sweep, trace reconstruction, historical estimates, skew cases and tests work offline using the standard library. The plot requires Matplotlib.

```sh
python -B -m unittest discover -s simulations/walletscale -p '*test*.py'
python -B simulations/walletscale/run.py
python -B simulations/walletscale/skew.py
python -B -m simulations.walletscale.history
python -B -m simulations.walletscale.era_thresholds
python -B simulations/walletscale/plot.py simulations/walletscale/results/chart.csv simulations/walletscale/results/crossover.png
```

The main grid contains 2,900 rows. The CSV fields ending in `_bytes` count bytes, and `*_server_scan` counts aggregate modeled table bytes touched. The cold PIR total includes locator upload/download, descriptors and the chosen body policy. An unserved row retains the fixed-schedule locator estimate as a diagnostic. Only complete rows have a comparable restore total. The raw chart cells allow alternative figures without decoding the full grid.
