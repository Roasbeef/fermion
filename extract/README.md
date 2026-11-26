# Bitcoin interval extraction

`Build` reads every raw block in an inclusive interval from a `BlockSource` and writes a fixed-row archive. `NewState` accepts the predecessor's UTXO projection. `Replay` can derive that projection from an earlier pinned state, including an empty state immediately before genesis. `ReadBlockRecord` reads the btcd import format, with network magic and a bounded wire block length. A caller reading a sequential export can use the same reader across `Replay` and `Build`.

The extractor checks the supplied predecessor commitment, header linkage, pinned stop hash, transaction sanity, transaction Merkle roots and BIP141 witness commitments. It resolves non-coinbase inputs against the initial state and outputs from earlier transactions, removing each consumed outpoint. A missing outpoint aborts the build. Every original output contributes a receive event, including outputs that btcd excludes from its UTXO view. The genesis coinbase contributes a receive when height zero is covered. The archive builder orders a script's events by height, transaction index, kind and input or output index. Failed builds return no snapshot. Replays operate on a copy of the initial state.

The caller chooses its accepted chain and independently pins the predecessor state and endpoint. The checks establish correspondence to those pins. A pin for a supplied UTXO projection authenticates the projected bytes. It requires separate evidence for consensus validity and completeness. The state stores exact output script and value and omits full consensus metadata, including creation height and the coinbase flag. Replay assumes contextual validity, including work and difficulty rules, script execution, coinbase maturity and activation state. An apparent BIP141 commitment is checked at any height by this profile. The extractor rejects overwrites of live outputs, including the two historical mainnet BIP30 exceptions at heights 91,842 and 91,880. The in-memory state and bounded 128-byte-script, 4,096-row archive profile limit the intervals this implementation can cover. [Archive profile](../archive/README.md)

## Commitments

Both digests use SHA-256. Bitcoin hashes use wire byte order. Integer fields use big-endian encoding.

| Scope field | Preimage |
| --- | --- |
| Prior state root | ASCII `fermion/extract/utxo/v1` followed by NUL, genesis hash, predecessor block hash, first height as u64, coin count as u64, then each coin sorted lexicographically by wire txid bytes and numerically by vout. A coin contains txid, vout as u32, value as u64 satoshis, script length as u32 and exact script bytes. |
| Header root | ASCII `fermion/extract/headers/v1` followed by NUL, start and stop heights as u32, then the 80-byte wire headers in ascending height order. |

## Reproduce

Run `go test -mod=readonly -v ./extract`. The mainnet fixture covers heights 0 through 171. The archive covers 169 through 171, starting with 168 projected UTXOs after replay from genesis through height 168. Block 170 spends outpoint `0437cd7f8525ceed2324359c2d0ba26006d92d856a9c20fa0241106ee5a597c9:0` from block 9. The test validates the fixture blocks' proof of work and sanity with btcd, checks that historical input's script with btcd, then verifies the authenticated receive and spend histories. It rejects the missing input both under the original predecessor pin and under a newly computed pin for the incomplete state. It also rejects a changed transaction body and separates btcd's test branches at height 3. A separate test checks stripped and altered witnesses against a constructed commitment.

| Mainnet pin | Value |
| --- | --- |
| Genesis block hash | `000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f` |
| Predecessor block hash | `00000000567e95797f93675ac23683ae3787b183bb36859c18d9220f3fa66a69` |
| Stop block hash | `00000000c9ec538cab7f38ef9c67a95742f56ab07b0a37c5be6b02808dbfb4e0` |
| Prior state root | `a51b17705801a341d297277fe5db42d08cc01aa2bad9feedf581fdea47263d4f` |
| Header root | `ca2ab8f8e602880e684fb43d07f7f8b5113a0b6d655f9f32da903c78ad9022c7` |
| Archive row root | `60451347b015cde8bdc9a306db328b97475513865d14b6ab496caa8c13061e61` |
| Archive manifest root | `6f7a7e70320a21ba8dd2f4aa20f7adaf230b8e2d62b590cdfe4579a4546209b5` |

## Fixture provenance

The files preserve btcd's eight-byte little-endian record prefix and original wire block payloads. The mainnet file is the first 172 records of btcd's original bootstrap test file. The two separately mined test chains share the mainnet genesis and use mainnet record magic. Their blocks after genesis come from btcd's reorganization tests. The upstream ISC notice accompanies the fixture. [Upstream license](testdata/LICENSE-btcd)

| File | SHA-256 | Pinned upstream |
| --- | --- | --- |
| `mainnet-0-171.dat` | `f015198034c1615ad07d10f2a432f3106b67879f5f2ad33bebf3309e1192cc4a` | [`blk_0_to_14131.dat` at ebc93a34](https://github.com/btcsuite/btcd/blob/ebc93a34ce31121bc6e9bf7c8feff66fbf5d7fa6/blockchain/testdata/blk_0_to_14131.dat) |
| `btcd-0-4.dat` | `a23a01e716542e76f6cfe10502391c6871023bd219d2c357de646f9d5b3b6232` | [`blk_0_to_4.dat.bz2` at 40d7a0a0](https://github.com/btcsuite/btcd/blob/40d7a0a06c7b921384558ae7549bbc09a86f3da9/blockchain/testdata/blk_0_to_4.dat.bz2) |
| `btcd-3a.dat` | `76461678d65b036be086c7f26de54e7c951ef5919015f59c3e0677e285e37f28` | [`blk_3A.dat.bz2` at 40d7a0a0](https://github.com/btcsuite/btcd/blob/40d7a0a06c7b921384558ae7549bbc09a86f3da9/blockchain/testdata/blk_3A.dat.bz2) |

## Build time and memory

Measured with Go 1.26.10 on Linux amd64, Intel Xeon Platinum 8573C, one Go execution thread. Time is the median of five 250 ms benchmark runs. The benchmarks preload the fixture file and exclude compilation and disk I/O from time. Peak RSS is the largest Linux process high-water mark across five fresh instances running one benchmark iteration each. RSS includes startup, the Go runtime, test harness and fixture setup.

| Work | Time | Allocated per build | Peak RSS |
| --- | ---: | ---: | ---: |
| Heights 169 through 171 with predecessor present | 70.2 µs | 39,320 bytes | 7,576 KiB |
| Replay heights 0 through 168, then build heights 169 through 171 | 476.2 µs | 245,823 bytes | 7,704 KiB |

```sh
go test -mod=readonly -run='^$' -bench='^BenchmarkMainnet' \
  -benchmem -count=5 -benchtime=250ms -cpu=1 ./extract

go test -mod=readonly -c -o /tmp/fermion-extract.test ./extract
cd extract
for name in MainnetInterval MainnetPrefixAndInterval; do
  for sample in 1 2 3 4 5; do
    /usr/bin/time -f '%M KiB' /tmp/fermion-extract.test \
      -test.run='^$' -test.bench="^Benchmark${name}\$" -test.benchtime=1x -test.cpu=1
  done
done
```

The recorded RSS used Linux `wait4` and `ru_maxrss`, the high-water mark reported by GNU time's `%M`.
