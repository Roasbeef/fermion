# Mainnet calibration for wallet restore

[mainnet.json](mainnet.json) gives block, receive/spend event and serialized
BIP158 filter sizes by height. The historical block sample is
[blocks.csv](blocks.csv). Neither dataset describes a wallet's watch set or
the distribution of events across exact scripts.

## Block size and receive/spend events

On November 25, 2026, we queried Mempool's mainnet
[`/api/v1/blocks/:startHeight`](https://mempool.space/docs/api/rest#get-blocks-v1)
endpoint at the ten evenly spaced stratum centers in each listed height band.
Each query returned the 15 blocks ending at the chosen height. The sample
has 1,050 distinct blocks and records each height and block hash. Block size
includes witness. Adjacent samples within a window can be correlated, and volume
sometimes changes within an era. The quantiles summarize the sampled blocks.

| Height band, inclusive | Sample size | Mean block bytes | Mean spends | Mean receives | Mean total events |
| --- | ---: | ---: | ---: | ---: | ---: |
| 0–199,999 | 150 | 19,347 | 88 | 105 | 193 |
| 200,000–399,999 | 150 | 339,872 | 1,696 | 1,750 | 3,445 |
| 400,000–549,999 | 150 | 926,947 | 4,377 | 4,842 | 9,218 |
| 550,000–709,655 | 150 | 1,198,425 | 5,464 | 5,885 | 11,350 |
| 709,656–799,999 | 150 | 1,382,970 | 5,473 | 6,156 | 11,629 |
| 800,000–899,999 | 150 | 1,666,668 | 7,486 | 9,282 | 16,768 |
| 900,000–977,435 | 150 | 1,536,050 | 7,454 | 9,946 | 17,400 |

Canonical block statistics flow from Bitcoin Core's `getblockstats` through
Mempool's `totalInputs` and `totalOutputs` fields. Inputs exclude the coinbase
placeholder, and outputs count all script types, including unspendable outputs.
These counters match the events per input/output described by the archive's
logical projection. The bounded Go extractor may reject a block with an
out-of-profile script.
[Mempool source at eaa0f321](https://github.com/mempool/mempool/blob/eaa0f3211d289d803385a7bcca3c2059f319f87a/backend/src/api/blocks.ts)
· [Bitcoin Core v31.1 RPC source](https://github.com/bitcoin/bitcoin/blob/v31.1/src/rpc/blockchain.cpp)
· [Extractor](../../../extract/state.go)

## Serialized BIP158 bytes

The silent payments measurements project collected the Core v31.1.0
`/rest/blockfilter/basic/<hash>.bin` body length on every block from
709,656 through 965,089. We subtracted the 33-byte type and block hash and the
outer CompactSize length on each observation, preserving the serialized basic
filter's own element count. BIP157 network framing and filter-header traffic
are separate costs.
[Source and provenance at 9cbdbcb8](https://github.com/bitsagarob/silentpayments-measurements/blob/9cbdbcb84914e5cf39872842ac4eedcbff1b1aca/PROVENANCE.md)

| Height band, inclusive | Blocks | Mean serialized bytes per basic filter |
| --- | ---: | ---: |
| 709,656–799,999 | 90,344 | 24,967 |
| 800,000–849,999 | 50,000 | 23,920 |
| 850,000–899,999 | 50,000 | 20,693 |
| 900,000–949,999 | 50,000 | 19,908 |
| 950,000–965,089 | 15,090 | 19,075 |

The JSON also includes overlapping summaries and subdivisions at restore
window boundaries. On the tracked wallet replay interval (889,327–939,326), the independent payload measurements total
972.147 MiB after rounding, matching the checked-in aggregate.
[Wallet trace](../../../raw/wallet-fixtures.json)

For older heights the raw event count can bound the size of any individual
basic filter. For `E` inputs plus outputs, the distinct filter element count
`N` is at most `E`. Each coded value contributes 20 bits plus the unary
quotient, and the sum of those quotients is at most
`floor(784931 * N / 2**19)` because the mapped range is `N * 784931`.
Rounding up to bytes and adding a maximum nine-byte element count gives
`ceil((20*E + floor(784931*E/2**19)) / 8) + 9`. Averaging the envelope over the
sampled blocks gives a sample-based scale. Real filters deduplicate scripts
and omit `OP_RETURN` outputs, so using the envelope as the mean will
overstate their size. The fraction retained must be modeled where direct
filter measurements are absent. [BIP158](https://bips.dev/158/)

## Normalized address stock and modeled locator rows

Maketo reports the following cumulative addresses, including spent addresses.
Its normalized address counts proxy the order of magnitude of standard
script keys. The archive keys exact serialized scripts, including scripts that
do not map one-to-one to those addresses. The standard-address series cannot
reveal the exact number of keys or the frequency distribution needed to pack
pages. [Maketo new and cumulative addresses](https://maketo.com/bitcoin/new-addresses)

| Date (UTC) | Cumulative addresses |
| --- | ---: |
| 2024-11-24 | 1,346,530,968 |
| 2025-11-24 | 1,460,299,890 |
| 2026-10-25 | 1,556,278,138 |
| 2026-11-24 | 1,564,959,238 |

The latest 365-day increase is 104.66 million, about 1,991 per block at 144
blocks/day. The preceding 365-day increase is 113.77 million, about 2,165 per
block. The 30-day increase is 8.68 million, about 2,010 per block on the
same assumption. Glassnode's metric reports approximately 1.57 billion unique
addresses as of November 2026.
[Glassnode addresses.Count](https://studio.glassnode.com/charts/addresses.Count?a=BTC)

For a directory with one row per script, `K` nonempty script histories,
`E >= K` total events, and capacity `c` events per page, the number of
directory plus page rows lies between `K + max(K, ceil(E/c))` and
`2*K + floor((E-K)/c)`. The lower limit follows from the requirement of at
least one page per key and the aggregate minimum number of pages. The upper
limit follows from `ceil(e/c) = 1 + floor((e-1)/c)` for each nonempty history.
These bounds allow for page fragmentation before proof wrapping and PIR
padding. They describe fixed-layout snapshots rather than update traffic.

As an illustration, extrapolating each sampled mean event count over its
height band produces about 8.0 billion events through 977,435. Substituting
1.565 billion for `K` and the reference locator layout's `c = 6` events
per 512-byte row gives 3.13–4.20 billion rows, about 1.46–1.96 TiB raw.
This is conditional on the proxy key count and extrapolated event totals and
excludes transaction bodies, proof wrapping, replication and PIR padding.
The bounded Go reference does not materialize a mainnet archive of this
size. [Reference row encoding](../../../archive/rows.go)

## Reproduce

The simulation can use the checked-in JSON offline. To re-summarize with
exact source data, run from the repository root. The filter CSV is distributed
under CC0 and pinned by both Git revision and SHA-256. The block sample
includes all projected fields needed for local recomputation, and its heights
and hashes permit independent verification from chain data.

```sh
curl -fsSL https://raw.githubusercontent.com/bitsagarob/silentpayments-measurements/9cbdbcb84914e5cf39872842ac4eedcbff1b1aca/bip158.csv -o /tmp/fermion-bip158.csv
python simulations/walletscale/calibration/summarize.py --filters /tmp/fermion-bip158.csv > /tmp/fermion-mainnet.json
diff -u simulations/walletscale/calibration/mainnet.json /tmp/fermion-mainnet.json
```
