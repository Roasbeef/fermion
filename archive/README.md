# Fixed-row archive profile

This experimental profile implements the script directory, locator pages and row authentication described in [RFC 0001](../rfc/0001-private-history.md). Each receive or spend retains its exact script key and input or output position. The ordered event pages carry transaction locators and outpoints. The caller resolves locators to transaction bytes and checks the required Bitcoin inclusion and witness evidence.

## Layout

All integers use big-endian order. Bitcoin hashes use internal wire byte order. Each row occupies exactly 512 bytes. For either row kind, byte 0 is the row tag, bytes 1–2 are the script length, and bytes 3–130 hold the exact script followed by zeros.

| Tag | Fields after the script slot | Padding |
| --- | --- | --- |
| 1, directory | First physical page index, page count, event count as three u32 values | Zeros after byte 142 |
| 2, event page | Zero-based page ordinal and event count as two u32 values, followed by up to six 57-byte events | Zeros after the last event |

Each event encodes its u64 locator, u8 kind, u32 input or output index, 32-byte outpoint transaction hash, u32 outpoint index and u64 receive value. A spend carries value zero. Locator height occupies the high 32 bits and transaction position the low 32 bits. Height 1 and transaction position 2 serialize as `0000000100000002`.

Directory rows occupy the first indices and sort lexicographically by exact script bytes. The event pages follow in directory order. Within a script, events sort by height, transaction position, kind and input or output index. Receive comes before spend and each position occurs once across the projection. A script contributes one directory row and one or more consecutive pages. All but its final page carry six events.

The profile supports at most 128 bytes per script, 4,096 rows and 24,576 input events. The combination of directory and page rows determines the actual event capacity. Builders return an error when the projection exceeds a bound.

## Commitment

The hash function is SHA-256 over `"fermion/archive/v1\x00"`, one tag byte and the listed fields. A nonempty row tree rounds its leaf count up to a power of two.

| Tag | Fields |
| --- | --- |
| 1 | u32 physical row index and 512 row bytes |
| 2 | Left and right child digests in that order |
| 3 | u32 physical index of a padding leaf |
| 4 | Empty snapshot row root with no fields |
| 5 | Version as u8, genesis hash, inclusive start and stop heights as u32, stop hash, prior state root, ordered header root, row size as u32, events per page as u32, directory count as u32, row count as u32, and the row root |

A proof carries the physical index and exactly `bits.Len32(rowCount - 1)` sibling digests, ordered from the leaf upwards. Empty snapshots authenticate absence from the committed empty manifest. A wallet can use authenticated directory rows for binary search. Two adjacent keys that strictly bracket the query prove absence from the committed directory. At either end, the first or last authenticated key suffices. Verification returns events only after all pages of a declared extent pass their proof, key, ordinal, count and ordering checks.

## Trust and private delivery

The wallet independently accepts a canonical manifest root for its intended Bitcoin branch and coverage. Authenticating that commitment requires its chosen trust or construction-proof policy to cover the completeness of script extraction and prevout resolution. The row checks establish inclusion, absence and page completeness relative to that committed projection. The caller checks the accepted branch again before committing recovery state.

Merkle paths identify physical indices when requested in the clear. A PIR deployment can put each fixed-size row and its fixed-depth path into the same privately selected record. The number and timing of directory and page reads remain observable under variable read schedules.

Run `go test ./archive` for the locator and commitment vectors, canonical ordering, extent checks, immutable accessors and omission and substitution tests.
