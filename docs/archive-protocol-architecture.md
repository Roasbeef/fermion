# Private archive protocol architecture

This is the target architecture for [RFC 0001](../rfc/0001-private-history.md). The [private locator reference](private-locator-recovery.md) implements a bounded directory, event pages and two-replica private reads. The [wallet baseline](wallet-recovery-architecture.md) describes the Neutrino actor and executable replay. A bounded [block extractor](../extract/README.md) derives snapshots from pinned mainnet blocks, and the [fixed-row profile](../archive/README.md) fixes the first byte-level layout. The [issue plan](issue-plan.md) tracks proof production, placement at archive scale and durable wallet integration.

## Components and ownership

A producer builds a manifest for a specific branch. Wallets choose a chain anchor and verify responses before advancing their own recovery state.

```mermaid
flowchart TD
    subgraph Build["Snapshot construction"]
      B["Receive and Spend"]
      D["Directory entry"]
      P["Page"]
      M["Manifest"]
      B -->|"group by script"| P
      P -->|"ordered page root"| D
      D -->|"dictionary root"| M
    end
    subgraph Recover["Wallet recovery"]
      A["Accepted manifest"]
      H["Verified history"]
      C["Wallet cursor"]
      A -->|"verify entries and pages"| H
      H -->|"atomic wallet commit"| C
    end
    M -->|"verify construction and branch"| A
    A -->|"invalid or stale"| X["Incomplete coverage"]
    H -->|"missing page or wrong ordinal"| X
```

An archive can serve bytes for any published manifest. Only the wallet decides which root and branch its recovery covers.

| Owner | Owned state | Boundary |
| --- | --- | --- |
| Builder | Ordered extraction, prevout join, directory placement and immutable page bytes | Publishes manifest inputs to the prover |
| Prover | Computation witness, verification profile and receipt | Wallet checks public inputs against its chain view |
| Archive | Snapshot availability and PIR preprocessing scoped to its layout | Wallet owns descriptor, private row selection and result verification |
| Wallet | Accepted branch, queried scripts, counts and rollback cursor | P2P scan begins above the durable stop block |

## Snapshot publication and recovery

A valid construction proof permits multiple archives to serve the same bytes. Publishing only a manifest hash cannot substantiate its history coverage.

```mermaid
sequenceDiagram
    participant B as Builder
    participant P as Prover
    participant A as Archive
    participant W as Wallet
    B->>P: Manifest inputs and ordered extraction witness
    P-->>B: Construction receipt
    B->>A: Sealed manifest and fixed records
    W->>A: Manifest lookup
    A-->>W: Manifest and public evidence
    alt branch and commitment accepted
      W->>A: Private directory reads
      A-->>W: Candidate buckets and authentication
      opt committed pages exist
        W->>A: Private page reads
        A-->>W: Padded rows and evidence
      end
    else invalid or unavailable
      W->>W: Retry archive or scan interval
    end
```

The wallet must authenticate absence for all placement candidates. Each present script commits the number and order of its pages. A wallet that loses a connection can retain verified objects keyed by manifest and resume fetching missing ordinals.

## Recovery states

These are proposed wallet states for one historical interval. They specify observable transitions without prescribing a Go actor or storage engine.

```mermaid
stateDiagram-v2
    [*] --> Discovering: manifest and branch accepted
    Discovering --> FetchingPages: present entry
    FetchingPages --> Discovering: pages verified and next key
    Discovering --> ReadyToApply: all branches reach gap policy
    FetchingPages --> Incomplete: missing or invalid page
    Discovering --> Incomplete: unverified absence
    Incomplete --> Discovering: retry or change archive
    ReadyToApply --> FollowingTip: history and stop hash committed
    ReadyToApply --> Reconcile: stop hash replaced
    FollowingTip --> Reconcile: disconnect below cursor
    Reconcile --> Discovering: invalidate coverage above ancestor
```

A failed lookup leaves the interval incomplete. A stale root alone cannot advance the cursor. On a crash before the wallet transaction commits, restart from the durable cursor. On a crash afterward, recover the stop hash and follow its successor.

## Logical storage and execution

| Logical collection | Key | Contents |
| --- | --- | --- |
| Snapshot | Versioned manifest ID | Network, interval, branch, authenticated roots, layout and proof identifiers |
| Directory | Manifest and full script key | Presence or provable absence, ordered history commitment |
| Pages | Manifest, script key and ordinal | Events, body references or bodies, authenticated length |
| Wallet cursor | Wallet and descriptor scope | Applied stop hash, ancestry and undo information |

Worker concurrency is a local implementation choice. Immutable snapshots allow archive reads during a rebuild. Make the new manifest discoverable only after every referenced object and its evidence is available. The wallet serializes its history commit with branch reconciliation. Sensitivity to private query volume and archive freshness is documented in [the design](system-design.md).

## Open decisions

The logical schema fixes the inputs a verifier must check. The fixed-row profile gives one experimental answer for root construction and object bounds at 4,096 rows. Dictionary placement at archive scale, suite security parameters, proof performance and measured failure recovery remain open. The [retrieval study](../wiki/retrieval-families.md) compares a sorted directory with three-choice hashed slots for that placement. Each needs an interoperability vector or experiment before deployment.
