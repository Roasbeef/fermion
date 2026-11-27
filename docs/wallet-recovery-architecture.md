# Wallet recovery architecture

A wallet applies historical results through a block hash and then follows the next block. The implemented parts available for study are the [Neutrino rescan at 12dd53b](https://github.com/lightninglabs/neutrino/tree/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8) and the [fixture replay](../simulations/wallet-restore.ipynb). This map describes those two executable paths. The archive side now has its own reference: the [wallet archive handoff](wallet-archive-handoff.md) verifies archive evidence, commits a block-hash cursor and drives the same rescan actor across a reorg. The construction proof remains a proposal in [RFC 0001](../rfc/0001-private-history.md).

## Components

The rescan calls its chain source to fetch filters, then blocks for potential hits. The callback owner supplies durable wallet storage.

```mermaid
flowchart TD
    subgraph A["rescan"]
      C["Cursor.scanBlock"]
      F["FetchAndMatchFilter"]
      X["ExtractBlockMatches"]
    end
    subgraph B["neutrino"]
      G["ChainService.GetCFilter"]
      Q["cfiltersQuery.handleResponse"]
    end
    subgraph D["filtermatch"]
      M["MatchFilter"]
      V["VerifyBasicBlockFilter"]
    end
    C --> F
    F --> G
    G -->|"network miss in local stores"| Q
    F --> M
    C -->|"possible hit"| X
    X --> V
```

A response that passes the filter-header check can still match a script by chance. The wallet receives a transaction only after the scan examines the block.

| Component | Owns | Delegates |
| --- | --- | --- |
| `RescanActor` | Ordered state transitions, scan cursor and callbacks | Header, filter and block reads to the chain source |
| `cfiltersQuery` | Expected hashes in the current query, accepted responses and the target filter | Header-chain selection to the chain service |
| `VerifyBasicBlockFilter` | Checks regular outputs and the subset of input scripts it can reconstruct | Full prevout validation to a component with authenticated previous outputs |
| `replay`, `history_cost` | Per-profile masks, candidate blocks, page counts and modeled transfer | Transaction multiplicity, page layout construction and proof generation to future experiments |

## Starting a wallet rescan

The start stamp counts as already processed. The actor subscribes before it schedules its first historical step.

```mermaid
sequenceDiagram
    participant R as RescanActor
    participant C as ChainSource
    participant S as StateSyncing
    R->>C: Subscribe(0)
    alt subscription fails
      R->>R: terminate with error
    else subscribed
      R->>S: ProcessNextBlockEvent after initialization
      S->>C: BestBlock and active header
      alt next header extends cursor
        S->>S: scanBlock
      else cursor orphaned
        S->>S: stepOffOrphan
      end
    end
```

The archive handoff must persist historical events and the exact stop hash together. The public adapter can fall back to a height when it cannot resolve the supplied hash. A wallet must reconcile a missing or replaced stop block before accepting coverage. [Start resolution](https://github.com/lightninglabs/neutrino/blob/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8/rescan.go#L469-L496)

## From header to wallet callback

A cursor advances when its block scan succeeds. The actor catches up to the current tip, accepts connected-block notifications and re-enters sync when a gap or failed fetch needs recovery.

```mermaid
stateDiagram-v2
    [*] --> StateInitializing
    StateInitializing --> StateSyncing: chainReady
    StateSyncing --> StateCurrent: cursor at BestBlock
    StateCurrent --> StateSyncing: gap or failed scan
    StateCurrent --> StateRewinding: requested rewind
    StateSyncing --> StateRewinding: requested rewind
    StateRewinding --> StateSyncing: target reached
    StateSyncing --> StateTerminal: end reached
    StateTerminal --> [*]
```

Stop, a closed subscription or a fatal header-store error can terminate the actor outside the normal catch-up path. A retryable fetch failure preserves the cursor. A rollback can orphan a cursor that was valid when a read began.

1. **Select.** `FetchAndMatchFilter` tests the watch list against the block's basic filter. A successful negative avoids the body download.
2. **Inspect.** `ExtractBlockMatches` fetches a candidate block, checks its filter, then processes transactions in order. Watched receives add outpoints for subsequent spend detection.
3. **Notify.** The actor dispatches transaction callbacks, then filtered-block and block-connected callbacks. An empty height still advances wallet sync. The wallet controls its own database transaction and undo state. [Cursor](https://github.com/lightninglabs/neutrino/blob/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8/rescan/cursor.go#L95-L155) · [Callback dispatch](https://github.com/lightninglabs/neutrino/blob/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8/rescan/actor_dispatch.go#L269-L332)

## From fixture to transfer estimate

The notebook runs its models on one thread. It reads the fixture, checks candidate counts and keeps the observed matching block heights fixed while drawing possible refinement matches. It then prices per-script body pages from the same profile.

```mermaid
flowchart TD
    P["profiles"] --> R["replay"]
    R -->|"candidate-count assertion fails"| E["AssertionError"]
    R --> T["selected_tiles"]
    R --> M["merkle_siblings"]
    P --> H["history_cost"]
    T --> B["rows"]
    M --> B
    H --> A["history_rows"]
```

Each partially covered range at a dataset boundary counts as one tile. The range result measures the share of touched tiles. The PIR model uses block incidences as a proxy for events and charges fixed-size reads for individual script pages. See [assumptions and reproduction](../simulations/README.md).

## Storage and concurrency

| Owner | Data and lifetime |
| --- | --- |
| Rescan actor goroutine | Mutable cursor, watches and ordered callbacks during one rescan. Notification bridge and retry timers enqueue messages |
| Query worker | Response handler and outstanding hashes for its query. Accepted filters enter the LRU and optionally the persistent batch writer |
| Wallet consumer | Durable transaction history, applied tip hash and rollback state. The actor does not persist the wallet's state |
| Notebook process | Seeded draw state and result tables. The fixture is read-only |

The SQL filter store at the pinned revision keys regular filters by block hash. The wallet must namespace experimental snapshot caches by network, stop hash, manifest and layout. [Regular filter storage](https://github.com/lightninglabs/neutrino/blob/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8/filterdb/sql_store.go#L20-L26)

## Known gaps

The notebook replay does not query a PIR server, verify a receipt or exercise a reorganization. It predicts bytes under explicit record and proof assumptions. The [wallet archive handoff](wallet-archive-handoff.md) demonstrates private row reads, authenticated absence and a reorg through the snapshot on fixture blocks. A live descriptor, wallet database and measured archive remain open under [Wallet #9](https://github.com/Roasbeef/fermion/issues/9).
