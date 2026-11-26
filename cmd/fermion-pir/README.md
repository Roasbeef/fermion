# Authenticated private locator reads

Run the fixture and the network integration test from the repository root.

```sh
go run ./cmd/fermion-pir
go test ./cmd/fermion-pir
```

The command exercises two in-process replica handlers with separate immutable copies of the same table. The client pins the synthetic archive manifest root `7a7b6a56f900edb07a09d12444e509a44217ff78ce0d179d094e03713be671db` before querying either replica. It privately reads each directory row needed for binary search, verifies the exact key, and authenticates all pages of the committed history before returning locators. The adjacent authenticated neighbors prove the absent key. One replica corrupts a proof byte on the second page in the third scenario, which rejects the complete result. [Archive format](../../archive/README.md) · [Private history RFC](../../rfc/0001-private-history.md)

The fixture has 17 directory rows and 19 page rows. The present script has 14 events in three pages. A receive and spend at the same transaction position produce two identical eight-byte locators in order. The roots and transactions are synthetic. For an actual wallet, the externally trusted root authority must also vouch for source coverage and the previous-output resolution used by the builder.

## Binary frame and byte budget

Each private table row consists of one 512-byte archive row followed by six 32-byte Merkle siblings in leaf-to-root order. The client knows the selected physical row index and uses it to verify the proof. The two handlers each serve a complete 25,344-byte table. The paths account for 6,912 bytes per replica. The underlying archive rows account for 18,432 bytes, including 15,466 bytes of canonical zero fill for this fixture.

Both request and response frames have an 89-byte header. It contains a one-byte version, 32-byte public snapshot ID, 32-byte public table ID, four-byte row count, four-byte private row size, and 16-byte endpoint-specific correlation token. The integers are unsigned big-endian. The request payload is a five-byte selector share and the response payload is a 704-byte answer share.

The demo allocates five directory slots and four page slots to each lookup. An unused slot is a real private read with fresh shares. Each replica receives one frame per slot. The client continues the fixed schedule when it detects an invalid directory row and discards a history that exceeds the public page budget.

| Case | Logical reads | Requests, both replicas | Replies, both replicas | Padding reads | Request padding bytes | Reply padding bytes |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Present | 9 | 1,692 B | 14,274 B | 2 | 376 B | 3,172 B |
| Adjacent absent | 9 | 1,692 B | 14,274 B | 5 | 940 B | 7,930 B |
| Corrupt page | 9 | 1,692 B | 14,274 B | 2 | 376 B | 3,172 B |

The request and reply totals include 3,204 framing bytes, 90 selector bytes, 9,216 archive row share bytes, and 3,456 proof share bytes. Four bits per selector are outside the 36-row table, or 72 bits across 18 requests. Padding reads are already included in all totals. The counts cover binary handler frames. The client provisions its manifest and pin before the exchange, and a deployment adds its own network and transport overhead.

## Privacy boundary

Both operators must run the same pinned snapshot and avoid sharing queries or logs. Combining the selectors exposes the one-hot row selection. The demonstrated profile fixes query counts and frame widths, including the private proof delivery. The public table and budget remain visible. Timing, adaptive retries and subsequent clear transaction lookups can reveal more information. The CLI runs both replicas in a single process for reproducibility. `TestPrivateFramesOverLoopback` exercises two separate TCP listeners over a fixed HTTP path and verifies the frames each handler sees. HTTP and TCP bytes are outside the CLI budget.

## Benchmark and backend comparison

```sh
GOMAXPROCS=1 CGO_ENABLED=0 go test ./cmd/fermion-pir -run '^$' \
  -bench '^BenchmarkRestore$' -benchtime 200ms -count 5
```

Five runs on one pinned Intel Xeon Platinum 8573C core with Go 1.26.10, Linux amd64, produced these medians. The timed loop includes both replica scans, frame serialization, fresh selectors, reconstruction and proof verification. It uses the present script and excludes table construction, network latency and application-level wallet recovery.

| Directory rows | Total rows × width | Median time | Requests per restore | Replies per restore | Padding per restore |
| ---: | --- | ---: | ---: | ---: | ---: |
| 17 | 36 × 704 B | 0.209 ms | 1,692 B | 14,274 B | 3,548 B |
| 257 | 516 × 832 B | 4.328 ms | 4,004 B | 23,946 B | 4,300 B |

To give another PIR backend the identical proved rows, export the synthetic fixture into a new temporary directory.

```sh
fixture_dir=$(mktemp -d)
FERMION_PIR_FIXTURE_DIR="$fixture_dir" go test ./cmd/fermion-pir \
  -run '^TestExportDemoFixture$' -count 1
```

The export contains `rows.bin`, `manifest.json`, and `target.bin`. The target is physical directory row 5. `target.bin` contains that row and its siblings as an offline oracle for the benchmark. The manifest includes the fixture script, row width and expected root for replay. Verify the result against the separately provisioned pin shown above.
