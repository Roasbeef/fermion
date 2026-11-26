# Private locator recovery

The Go reference builds a finite archive from resolved receive and spend
records and recovers a script's locators through two replica queries per read.
It authenticates the history against a root supplied independently of the
replicas and returns either all committed events, proven absence, or an error.
The source links describe the implementation in this tree. [RFC 0001](../rfc/0001-private-history.md) · [Proposed wallet handoff](wallet-recovery-architecture.md)

## Snapshot and trust

`archive.Build` groups records by exact script bytes and writes sorted
directory rows followed by each script's ordered event pages. Each directory
row declares a contiguous page extent and its event count. The manifest
commits to the network genesis, covered heights, stop hash, prior state and
header commitments, layout, and index-bound row tree. [Builder](../archive/archive.go#L37) · [Manifest root](../archive/manifest.go#L53) · [Row format](../archive/README.md)

```mermaid
flowchart TD
    build["archive.Build"] -->|"directory rows and event pages"| snapshot["archive.Snapshot"]
    snapshot -->|"row and sibling digests"| proof["proofTable"]
    proof -->|"proof-carrying image"| table["replicaTable"]
    table -->|"table copy"| replica1["xor.Database (replica 1)"]
    table -->|"table copy"| replica2["xor.Database (replica 2)"]
    snapshot -->|"archive.Manifest"| verify["archive.VerifyManifest"]
    pin["demoPin"] -->|"expected root"| verify
    verify -->|"accepted manifest"| restore["restore"]
```

`demoPin` represents a root the wallet accepted offline. The command
compares the constructed manifest to the pin before it runs the two
in-process handlers. In a wallet, root acceptance needs a trust policy or
construction proof that covers the advertised branch, script extraction and
prevout resolution. The row checks prove inclusion and completeness relative
to that commitment. [Pin and setup](../cmd/fermion-pir/main.go#L28) · [Manifest admission](../archive/manifest.go#L90)

| Component | Owns | Boundary |
| --- | --- | --- |
| `archive.Snapshot` | Immutable row bytes, manifest and Merkle tree | Row and proof accessors return copies. [Accessors](../archive/archive.go#L115) |
| `xor.Database` and `serve` | Each handler holds a separate immutable table copy under one snapshot and table ID | One query share enters each handler. `Answer` permits concurrent reads and scans every row per query. [Replica setup](../cmd/fermion-pir/transport.go#L115) · [Replica scan](../pir/xor/xor.go#L256) |
| `restore` and `transport` | Target script, search bounds, pending correlation tokens, read budget and accepted results | The command runs the exchanges sequentially and authenticates each used row under the pin. [Lookup](../cmd/fermion-pir/lookup.go#L15) · [Exchange](../cmd/fermion-pir/transport.go#L157) |

## From private reads to locators

`restore` admits a manifest before sending a selector. An empty manifest can
authenticate absence directly. For a nonempty snapshot the caller also checks
the replica's snapshot ID and row dimensions against the pinned manifest.
[Admission and empty path](../cmd/fermion-pir/lookup.go#L15)

```mermaid
flowchart TD
    start["restore"] --> admit["archive.VerifyManifest"]
    admit -->|"pin or shape error"| reject["restore (error)"]
    admit -->|"canonical empty manifest"| empty["archive.VerifyAbsence"]
    empty -->|"verified"| absent["restore (absence)"]
    empty -->|"invalid"| reject
    admit -->|"admitted nonempty manifest"| search["findDirectory"]
    search -->|"match, verified absence or error"| slots["restore (page slots)"]
    search -.->|"directory slots"| read["transport.read"]
    slots -.->|"page slots"| read
    slots -->|"unresolved"| reject
    slots -->|"verified absence"| absent
    slots -->|"all declared pages fetched"| pages["archive.VerifyPages"]
    pages -->|"proof, extent or event error"| reject
    pages -->|"verified events"| result["restore (locators)"]
```

1. **Read one row.** `xor.NewQueries` draws a fresh random selector and
   flips the target bit for the second replica. Bits are packed low bit
   first, and unused high bits are zero. Each `serve` call checks the
   frame version, domain and selector size. `xor.Database.Answer`
   XORs the selected rows into one fixed-size answer share.
   `xor.Request.Combine` checks the domain, length and independent token
   for each replica before XORing the two shares. The reconstructed record
   carries both the archive row and its Merkle siblings.
   [Selector and combine](../pir/xor/xor.go#L144) · [Frames and exchange](../cmd/fermion-pir/transport.go#L24)
2. **Find the script.** `findDirectory` authenticates every directory row
   it uses and compares the full script bytes during binary search.
   `archive.VerifyAbsence` requires adjacent authenticated keys strictly
   bracketing the script, or the authenticated first or last key at the
   corresponding boundary. An unavailable row leaves the lookup unresolved.
   [Search](../cmd/fermion-pir/lookup.go#L68) · [Absence checks](../archive/archive.go#L227)
3. **Verify the extent.** `restore` reads every page declared by the
   authenticated directory row within the public page budget.
   `archive.VerifyPages` checks physical row indices, proofs, script keys,
   ordinals, counts, and strict event order across pages before returning
   events. Each locator packs the block height and transaction position into
   eight big-endian bytes. The wallet fetches transaction bodies, verifies
   Bitcoin inclusion and applicable witness evidence, and checks the branch
   before advancing its durable cursor.
   [Page verification](../archive/archive.go#L283) · [Locator encoding](../archive/rows.go#L32) · [Wallet handoff](../rfc/0001-private-history.md#requests-and-verification)

## Limits and observable traffic

| Quantity | Reference value | Source |
| --- | --- | --- |
| Archive layout | 512-byte rows, up to six events per page, scripts up to 128 bytes and at most 4,096 total rows | [Row bounds](../archive/rows.go#L10) · [Manifest bounds](../archive/manifest.go#L10) |
| PIR core bounds | Up to 1,048,576 rows, 64 KiB per row and 256 MiB per image | [Shape limits](../pir/xor/xor.go#L9) |
| Per logical read | Each replica receives an 89-byte demo frame header plus one selector bit per table row, rounded up to bytes. Each successful reply carries the header and a share sized to one archive row plus 32 bytes per proof sibling. | [Frame and table shape](../cmd/fermion-pir/transport.go#L15) · [Selector size](../pir/xor/xor.go#L61) |
| Fixture | 17 directory rows, 36 total rows, five directory slots and four page slots. Healthy exchanges use 1,692 request bytes and 14,274 response bytes per lookup across both replicas. | [Fixture and report](../cmd/fermion-pir/main.go#L65) · [Byte accounting](../cmd/fermion-pir/transport.go#L210) |

For an admitted nonempty lookup, `findDirectory` uses the bit length of the
public directory count as its slot budget. `restore` fills unused page slots
with reads of row zero. It also uses these padding reads after an error or
when the history exceeds the declared budget. `transport.read` attempts both
handlers even if one fails. The proof-byte corruption in the fixture returns
an error after the same number of exchanges as a successful read.
[Slot handling](../cmd/fermion-pir/lookup.go#L30) · [Corruption case](../cmd/fermion-pir/main.go#L101)

A single replica's selector is uniform for any target. Privacy requires fresh
masks and noncolluding operators, each with access to one query share per
lookup. Pooling both selectors reveals the target index. The public domain,
timing, origin, frame lengths and total number of lookups remain observable.
A replica can withhold or corrupt an answer. Observable retries or fallbacks
can reveal a wallet's response to selective failures. A clear fetch for a
recovered locator reveals its transaction position to the body server.
[PIR assumptions](../pir/xor/doc.go) · [Private retrieval profiles](../rfc/0001-private-history.md#privacy-profiles-and-failure-cases)

## Single-server row experiment

The standalone YPIR+SP experiment recovered directory row 5 from the same
fixture. It padded the 704-byte record to 3,584 bytes
and used a 2,048-row database. The Go verifier checked the reconstructed row
against the independent fixture pin and rejected a modified proof sibling.
[Experiment and receipt](../experiments/ypir/README.md)

That run measures one authenticated directory read. The two-server command
also exercises private search, absence and full locator pagination. A wallet
benchmark would account for those additional reads, preprocessing, transport
and any separate transaction requests under the selected privacy profile.
[System design](system-design.md#deployment-and-costs) · [PIR measurements](../wiki/private-retrieval.md)

```sh
go run -mod=readonly ./cmd/fermion-pir
go test -mod=readonly ./archive ./pir/xor ./cmd/fermion-pir
```
