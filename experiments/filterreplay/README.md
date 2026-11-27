# Early mainnet filter replay

This is a bounded field fixture for [Fermion #13](https://github.com/Roasbeef/fermion/issues/13).
It replays Bitcoin mainnet blocks from genesis, resolves spent prevouts,
and derives BIP158 filters using btcd. The four-stage codec and 16-block
raw-script union use the Fermion builders. Tests check reconstructed
stages against canonical BIP158 filter hashes, the final stage match
against btcd's matcher, and watch hits against the original scripts.
The range verifier rebuilds each union from the independently loaded
block projection.

## Reproduce

Use Go 1.26.10 and the repository's pinned btcd v0.26.0, btcutil
v2.0.2, and the wire fork at c4dcd26c. The default 172-block fixture is
already checked in under [extract](../../extract/README.md). The larger
suite accepts the original 16 MiB [btcd bootstrap](https://github.com/btcsuite/btcd/blob/ebc93a34ce31121bc6e9bf7c8feff66fbf5d7fa6/blockchain/testdata/blk_0_to_14131.dat)
at commit `ebc93a34ce31121bc6e9bf7c8feff66fbf5d7fa6`, Git blob
`cc1a789e409130cd125656ea441f1dbfc84df701`. The command checks file
SHA-256 and rejects alternate inputs. The full file hash is
`2e0e722d5ebe84dbc2155d343ed805cab647cbf3a45c1e3ee39b2175439fdd6e`
and height 14,131 ends at
`00000000b3e750f37fdb42e1018799a9f44b546d393b130b369590a072430a1c`.

```sh
go test -mod=readonly ./experiments/filterreplay
go run -mod=readonly ./experiments/filterreplay
go run -mod=readonly ./experiments/filterreplay \
  -fixture /path/to/blk_0_to_14131.dat -end 14131 > replay.json
```

The JSON covers 16-, 128-, 1,024-, and 8,192-block windows ending at
the selected height, where available. It reports both directions,
warm filter transport, shared cold metadata, block fetch costs,
same-stage request counts, candidate counts and false positives at
the range and block levels. Watch sets contain 1, 16 or 128 scripts.
The script for each synthetic watch slot is a P2WSH-shaped byte string
derived from SHA-256 of a fixed label and the slot number. Planted
watches come from actual outputs spaced across each window.
Reused scripts can produce additional hits. Observed true block hits
determine density in the results.

## Byte and latency accounting

- **Classic.** Upload and download bytes come from btcd's v1
  `getcfilters` and `cfilter` encoder, using the protocol's request
  range cap. Cold metadata costs include one `getcfcheckpt` and
  `cfcheckpt` exchange through the stop height and batched
  `getcfheaders` and `cfheaders` exchanges for the tested interval.
  The filter header before the interval is assumed known. Metadata
  sizes exclude additional peers used to cross-check checkpoints.
- **Staged.** Actual experimental `getcfstage`, `getcfstages` and
  `cfstage` encodings are counted. Grouped requests batch up to 16
  surviving hashes at each stage and receive individual responses.
  The singleton and grouped selective totals assume partial negatives
  are already authenticated. They omit the cost of evidence for that
  relation. Without such evidence, the grouped all-layers total
  downloads all four stages and verifies reconstruction through the
  ordinary BIP157 hash. A warm wallet can choose classic instead.
- **Range.** Each union costs its encoded object plus a modeled 24-byte
  v1 envelope. The modeled request is a 24-byte envelope, four-byte
  start height and 32-byte stop hash. The draft `getcfrange` instead
  carries two 32-byte block hashes and `cfrange` adds a CompactSize
  length, so the draft wire costs 28 more request bytes and at least
  one more response byte per range than this model. A positive range
  triggers a full
  BIP157 filter download for its 16 child blocks. An independent local
  projection verifies the union. The modeled total excludes provision
  of that projection or any substitute proof.
- **Block downloads.** Each final candidate fetches a full block with
  one witness-block inventory entry in `getdata`. The JSON reports
  ordinary and range-refined block costs separately. In the range
  profile, a skipped range avoids any false-positive block that its
  child filters would otherwise have triggered.
- **Candidate encoding.** Go's raw DEFLATE at best compression
  compresses the sequence of CompactSize-prefixed BIP158 filters as
  one bulk payload. The 8,192-block input was 42,379 bytes and the
  compressed blob was 30,919 bytes. This is a measured encoding size.
  Framing, random access, streaming policy and authentication are
  unspecified for that candidate.

## Byte break-even

These are warm filter bytes, combined upload and download. Block fetches
and cold metadata appear separately in the JSON. The ranges column shows
which 16-block groups require their classic child filters.

| Horizon | Watches | True hit blocks | Positive ranges | Classic | Staged single | Staged grouped | Range plus refinement |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16 | 1 | 0 | 0/1 | 1,053 | 1,997 | 1,624 | 241 |
| 16 | 1 | 1 | 1/1 | 1,053 | 2,348 | 1,952 | 1,294 |
| 128 | 16 | 1 | 1/8 | 8,005 | 16,541 | 13,302 | 2,982 |
| 128 | 128 | 64 | 8/8 | 8,005 | 41,114 | 32,937 | 10,361 |
| 1,024 | 16 | 8 | 8/64 | 63,744 | 133,898 | 107,245 | 23,937 |
| 1,024 | 128 | 65 | 64/64 | 63,744 | 197,467 | 158,149 | 83,039 |
| 8,192 | 128 | 0 | 0/512 | 509,872 | 1,465,646 | 1,173,579 | 124,439 |
| 8,192 | 128 | 71 | 71/512 | 509,872 | 1,497,901 | 1,199,426 | 199,719 |

For the 8,192-block window, range prefiltering leaves 385,433 bytes for
positive-range refinement before it reaches the classic byte total.
The budget is about 75.6% of the classic filter transport. Group
refinement pays a separate request for each positive group, so the budget
does not directly translate to the fraction of groups or hit blocks.
Classic has the smallest filter transfer in the rows where every group
requires refinement. Staged transport never wins in this fixture
because the basic filters are tiny relative to the per-block response
envelope. With 128 absent watches over 8,192 blocks, 3,955 survive
the first stage and one block remains after the final stage.
Its classical block fetch costs 301 framed bytes. The union rejects
every range and avoids that fetch. Grouped all-layer verification uses
3,071,993 filter bytes on that window.

The JSON's request counts model a serial schedule and exclude metadata
and block-fetch exchanges. For 8,192 blocks and 128 absent watches,
classic, grouped staged and range use 9, 783 and 512 filter requests.
At 50 ms per request with no pipelining, the corresponding delay
components are 0.45 s, 39.15 s and 25.60 s. This is a modeled waiting
time with no processing or transmission time. Pipelining can overlap
requests within one phase, while refinement still depends on earlier
responses. No peer or mobile latency was measured.

The full replay took a median 1.59 s CPU and 1.61 s wall time on a
Linux amd64 Xeon Platinum 8573C, with `GOMAXPROCS=1` on logical CPU 7
and five fresh runs of the prebuilt command. The single-process
measurement includes input, chain checks, all sweeps and JSON encoding.
It supplies no isolated hashing speed or per-profile CPU comparison.

## Remaining field work

The bootstrap contains early, sparse mainnet blocks. The watch sets
model coverage and reuse and carry no production wallet trace. The
fixture checks proof of work, linkage, block sanity, and prevout
resolution against pinned input. It is not a contextual consensus
validator. Early safety and byte accounting do not predict modern
filter widths or network behavior. Issue #13 remains open for modern
mainnet intervals and representative wallet traces, partial-negative
evidence costs, live peer latency, scalar and SIMD hashing comparisons,
mobile-class arm64, and additional candidate encodings such as Fuse.
