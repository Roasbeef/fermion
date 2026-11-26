# Synthetic progressive-filter transfer budget

From the repository root, run the deterministic simulation and check its expected results.

```sh
go run ./simulations/progressive
go test ./simulations/progressive
```

| Queries per block | Injected exact hit | Coarse survivors / 1,024 | Basic v1 bytes | Staged v1 bytes | Staged v1 bytes with cold catalog |
| ---: | --- | ---: | ---: | ---: | ---: |
| 1 | None | 3 | 5,583,629 | 2,483,252 | 2,581,568 |
| 24 | None | 136 | 5,583,629 | 2,934,023 | 3,032,339 |
| 128 | None | 511 | 5,583,629 | 4,193,366 | 4,291,682 |
| 512 | None | 951 | 5,583,629 | 5,670,446 | 5,768,762 |
| 1 | Every fourth block | 259 | 5,583,629 | 3,347,402 | 3,445,718 |

The 1- and 24-query rows show small watch sets with no injected hits. Staging saves about 54% and 46% respectively with the cold catalog. The 128-query row saves about 23%. At 512 queries almost every block survives the coarse stage and staging costs about 3.3% more than basic. The one-query row with hits every fourth block models a reused wallet with frequent activity at the same watch-set size. It still saves about 38% with the cold catalog.

## Workload and byte accounting

Each of 1,024 blocks has 2,048 uniform mapped entries in the interval from zero through `F - 1`, where `F = 2048 * 784931`. The xorshift32 block stream starts at 42 and applies shifts of 13 left, 17 right, and 5 left in that order. Reject draws at least `floor(2^32 / F) * F`, then take the remainder modulo `F`. Sort the block values and retain duplicates. The per-block query stream uses the same mapping with seed `0x9e3779b9 XOR height`, starting at height zero. For the injected-hit row, replace the first query with the smallest mapped block value every fourth height, beginning at zero. A block survives if any query and entry have the same prefix after shifting 12 bits to the right.

- Basic v1 counts each original delta with Golomb–Rice parameter 19, for `20 + (delta >> 19)` bits. Round each payload up to bytes and include the CompactSize item count. Each `cfilter` adds a 24-byte message header, one-byte filter type, 32-byte block hash, and CompactSize payload length. The baseline charges two `getcfilters` requests of 61 bytes each.
- Staged v1 counts the shifted deltas with parameter 7, for `8 + (delta >> 7)` bits. Round each stage-zero payload up to bytes. A `cfstage` response costs `24 + 32 + 1 + CompactSizeWidth(N) + CompactSizeWidth(L) + L` bytes for item count `N` and payload length `L`. Each of the three refinement stages costs one such response per surviving block with a payload of `ceil(N / 2)` bytes.
- Each aligned group of 16 makes a stage-zero request of `24 + 1 + 1 + 32 * 16` bytes. For a nonempty group of survivors, each refinement requests only those block hashes at `24 + 1 + 1 + 32 * survivors` bytes. The cold catalog adds `12 + 96 * 1024 = 98,316` bytes. Common block data and chain header costs are outside both totals.

The staged budget assumes the wallet can authenticate a coarse negative and suppress refinements. The current recovery actor authenticates complete basic-filter bytes against a trusted BIP157 hash. The optional Neutrino matcher implements early suppression with a separately trusted stage-zero catalog. The verifier checks the catalog's asserted basic filter hash against the accepted filter headers. A wallet that lacks this trust path must recover the full filter or use BIP157. The simulation uses a grouped command even for one survivor. The peer client can save one additional byte per such request by using its single-block command. These results cover synthetic requests and filter bytes with the stated framing and catalog costs. Live-network measurements, proof costs beyond the catalog allowance, and PIR are outside the experiment. [Filter extensions draft](../../rfc/0002-filter-flavors.md)
