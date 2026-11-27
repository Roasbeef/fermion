# Progressive filter recovery

This document describes the regtest and simnet experiment. Its purpose is to measure how many historical blocks a wallet can rule out from a short prefix without changing its answer on any block. BIP157 filter headers, the wallet's accepted branch, and the wallet's watch set remain inputs to that decision.

## What crosses the network

A progressive filter encodes the same sorted mapped values as a basic BIP158 filter. Stage zero sends each value shifted right by 12 bits. Stages one through three carry its remaining three hexadecimal digits, in order. Every stage uses the original block's key and element count. Equal mapped values keep their positions. Re-encoding the reconstructed list yields the bytes checked by the existing filter hash.

A grouped query asks for the same stage of up to 16 distinct block hashes. The server returns a response per hash. Each response belongs to one block and can arrive independently. A range union takes original scripts from several linked blocks, deduplicates them, then maps them under a single range key. A client needs independent evidence that the union covers every eligible output and spent prevout before it may discard the entire interval.

```mermaid
flowchart TD
    W["Wallet matcher"] --> S["Scan accepted branch"]
    S --> G["Request grouped stage zero"]
    G --> A{"Authenticated prefix available?"}
    A -->|yes| Q{"Any watched prefix present?"}
    A -->|no| R["Recover remaining stages"]
    Q -->|yes| R
    Q -->|no| N["Skip this block for current scripts"]
    R --> V{"Basic filter hash matches?"}
    V -->|yes| M["Run ordinary filter match"]
    V -->|no| F["Request BIP157 filter or retry"]
```

## Ownership

| Component | Owns | Contract |
| --- | --- | --- |
| btcd compact-filter index | Basic bytes indexed by block hash | Serve one representation of those bytes per block. Bound each request before allocating its response. |
| Wallet chain source | Accepted branch and BIP157 filter-header chain | Resolve the expected basic filter hash independently of the staged response. |
| Catalog publisher | Deterministic tuples of block hash, basic filter hash and stage-zero digest | A client pins a catalog root obtained through an independently trusted path. A self-published root carries no such assurance. |
| Neutrino matcher | Current watch set and verified block-specific results | A newly watched script must be checked even when a previous watch set ruled out the block. |
| Fermion recovery actor | In-flight request, stage assembly, timeout and retry identity | Transition from typed events to effects. Accept a reply only in its originating request and branch epoch. |
| Wallet | Durable cursor, transaction history and application callbacks | Advance from accepted scan results according to the wallet's existing rules. |

The catalog is a bounded file for this experiment. Its root authenticates the contents of that file. Trusting its construction requires trusting the party that supplied the pinned root, or reproducing the catalog from independently verified filters. A header chain or a proof of header work alone does not establish the prefix relation.

## Recovery and failure

The recovery actor obtains an expected hash before dispatch. Its effects carry a block identity and attempt identity. Timeout schedules a standard-filter fetch. If the tip changes, old completions cannot settle the new request. The shell performs network IO and returns replies to the machine. The wallet owns persistence across a process restart.

```mermaid
stateDiagram-v2
    [*] --> Idle
    Idle --> Staged: start with accepted commitment
    Staged --> Staged: next consistent stage
    Staged --> Basic: timeout or invalid stage
    Staged --> Verified: full reconstruction verifies
    Basic --> Verified: BIP157 filter verifies
    Basic --> Failed: unavailable or invalid
    Staged --> Idle: branch epoch changes
    Basic --> Idle: branch epoch changes
    Verified --> [*]
    Failed --> [*]
```

An ordinary peer can ignore the experimental commands. The wallet can still request a basic filter. A malformed response or a missing commitment never justifies skipping a block. Selective refinement reveals which blocks survived a coarse test. Fetching the same layers for every block removes that signal at the cost of the early-exit bandwidth saving.

## CPU and access patterns

Hash each watched script under the block key, reduce the hash to the BIP158 range with the high half of a 64-bit product, then compare prefixes. Different keys preclude reusing mapped values across blocks. Equal-length scripts can be mapped together in SIMD lanes. The Neutrino fork's Go experiment dispatches eligible amd64 batches to an experimental vector implementation and retains a scalar implementation for other machines and short or mixed batches. This repository carries only the scalar path. Cross-check every supported length, batch tail and architecture against scalar SipHash before enabling a fast path.

For a small watch set, early negatives can avoid a large fraction of refinements. A wallet with hundreds of distinct scripts gives the coarse filter many opportunities for a false positive. A power user who reused one address has a small watch set but more genuine hits. Evaluate these cases independently. The PIR path is a separate archive design for historical queries. A locator exposes the subsequent transaction or block fetch to whichever peer serves it.

## Evidence and limits

The first peer exercise mined two simnet blocks, recovered their filters through grouped requests, and exercised BIP157 fallback. The wallet-side exercise covered an ordinary peer and bad prefix replies. Lean models the split and prefix arithmetic. TLC and P explore state transitions under bounded schedules. ProVerif analyzes correspondence under symbolic assumptions. These checks have different scopes, and none proves that a Bitcoin peer's index faithfully tracks mainnet.

No service bit or BIP number is assigned. The current experimental commands, bounds and trust bootstrap require review before deployment. The next full rescan measurement needs separate byte totals for filter requests, filter replies, catalog acquisition, block retrieval and retries, together with wall time on both a desktop and a mobile-class CPU.

## Reproduce the peer path

Check out the btcd branch and Fermion `main` in sibling directories. From the Fermion checkout, build the pinned daemon and run the integration package.

```sh
git -C ../btcd switch --detach 6d0e227e43150c05b8723db3d2d68d88bf960248
daemon="$(mktemp -d)/btcd"
(cd ../btcd && CGO_ENABLED=0 go build -mod=readonly -o "$daemon" .)
BTCD_BINARY="$daemon" go test -mod=readonly -tags=integration -count=1 -v ./integration
```

The harness starts a local simnet node. It exercises a single stage, a grouped recovery, fallback to an ordinary basic filter and a prebuilt range over the simnet genesis block. The range case checks network, branch and original scripts before using the result. [Fermion integration](https://github.com/Roasbeef/fermion/actions/runs/45737907735) · [btcd producer and wire checks](https://github.com/Roasbeef/btcd/actions/runs/45736450791)

## Source anchors

- [Go codec, catalog and recovery actor at the implementation commit](https://github.com/Roasbeef/fermion/tree/e2af5118f6ab66173fe94434e9cdd428131d3ce8)
- [Range server and its live peer fixture](https://github.com/Roasbeef/btcd/tree/6d0e227e43150c05b8723db3d2d68d88bf960248)
- [Optional peer client and scalar/SIMD dispatch](https://github.com/Roasbeef/neutrino/tree/e4645a172ec189a5051173511e11e04805d8c6ee)
- [Wire framing and limits](https://github.com/Roasbeef/btcd/commit/c4dcd26cb80c1f4a0fd000798c9a42cab34701c2)
- [Block matcher interface reviewed in Neutrino #456](https://github.com/lightninglabs/neutrino/pull/456)
- [Filter design and prior replay](../rfc/0002-filter-flavors.md)
- [Historical archive and access-pattern comparison](system-design.md)
