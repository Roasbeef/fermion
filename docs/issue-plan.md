# Private history milestone

The milestone measures whether a wallet can recover and authenticate historical
script activity through a fixed archive snapshot, then resume Neutrino on its
accepted chain. Its first slice is a bounded Go reference with a trusted
manifest root. The plan follows the archive RFC and uses the progressive-filter
prototype for comparison. [Private history RFC](../rfc/0001-private-history.md) ·
[Archive architecture](archive-protocol-architecture.md) ·
[Wallet recovery architecture](wallet-recovery-architecture.md) · [GitHub milestones](https://github.com/Roasbeef/fermion/milestones)

## Work and dependencies

| Phase | Owned surface | Opens when | Acceptance evidence |
| --- | --- | --- | --- |
| [M1. Authenticated locator recovery](https://github.com/Roasbeef/fermion/milestone/1) | Archive builder, row codec and verifier, two-replica Go reader, and a btcd extraction fixture | The current reference wave. Extraction follows the reference layout. | Verified present and absent histories with privately read proofs. Rejected tampering, wrong scope, missing and reordered pages. Two-server reads agree with clear fixture reads. A pinned btcd interval replays to the same root, rejects missing prevouts and distinguishes forks. [Reference #4](https://github.com/Roasbeef/fermion/issues/4) · [Extraction #5](https://github.com/Roasbeef/fermion/issues/5) |
| [M2. Single-server PIR and archive operations](https://github.com/Roasbeef/fermion/milestone/2) | YPIR benchmark and Go adapter boundary, manifest discovery and replica metadata | M1's reader and fixture give an oracle | Same authenticated records through the selected suite. Parameter, setup, refresh, padding, upload, download, server CPU, memory and latency receipts. Version and manifest binding, replica identity, freshness and rollover. [YPIR #6](https://github.com/Roasbeef/fermion/issues/6) · [Archive operations #7](https://github.com/Roasbeef/fermion/issues/7) |
| [M3. Wallet restore and body privacy](https://github.com/Roasbeef/fermion/milestone/3) | Body and witness evidence, script discovery, applied history, cursor handoff and fork reconciliation | Authenticated reads and a stable manifest descriptor | End-to-end fixture from initial discovery through accepted history and tip following, checked against a full-block oracle. Rejection and restart tests for incomplete coverage, replay, stale scope and a competing fork. Measure each body's retrieval and disclosure profile. [Bodies #8](https://github.com/Roasbeef/fermion/issues/8) · [Wallet handoff #9](https://github.com/Roasbeef/fermion/issues/9) |
| [M4. Proof-backed commitments](https://github.com/Roasbeef/fermion/milestone/4) | Header work, archive and filter construction, predecessor UTXO state and spentness | Deterministic extraction and a replayable recovery contract | Separate public inputs and independently verified receipts. Compare the header receipt plus public inputs with 80 bytes per header. Test missing prevouts and rollback, then report prover and mobile verifier costs. [Header and construction proofs #10](https://github.com/Roasbeef/fermion/issues/10) · [UTXO proof #11](https://github.com/Roasbeef/fermion/issues/11) |
| [M5. Lightning channel proofs](https://github.com/Roasbeef/fermion/milestone/5) | Announced open-channel root and funding-outpoint spentness | A stated gossip coverage policy. Funding checks use the M4 spentness statement. | Open, closed and omitted-announcement fixtures under the named source assumption. Measured root update, proof size and verification cost. [Lightning #12](https://github.com/Roasbeef/fermion/issues/12) |
| [P2P field validation](https://github.com/Roasbeef/fermion/milestone/6) | Mainnet wallet replay and scalar or SIMD filter benchmarking | The existing peer and replay fixtures can support the initial comparison | Replay identical watch sets across BIP157, staged and range variants. Report metadata, refinement, blocks, false positives, latency and CPU, including the x86 and arm64 crossover. [P2P benchmark #13](https://github.com/Roasbeef/fermion/issues/13) |

The M1 archive and PIR packages can be developed independently against a
fixed record contract. One integration owner exercises their combined behavior
before describing a verified private restore. Subsequent work can explore suite
parameters or proof costs early. Acceptance of those slices requires the
earlier fixture or statement named above. [Execution guide](execution.md)

M2 has a first receipt. Pinned upstream YPIR+SP retrieved and authenticated a
704-byte Fermion row padded to 3,584 bytes in a 2,048-row native table.
The online query used 487,424 bytes up and 12,288 bytes down. Close #6 after
measuring whole workloads and larger tables and choosing the backend and Go
boundary. [Experiment receipt](../experiments/ypir/README.md) ·
[YPIR #6](https://github.com/Roasbeef/fermion/issues/6)

## Architecture decisions and open gates

- The builder owns ordered extraction and deterministic row construction. The
  client owns root selection, verified reads and exact coverage. Proofs against
  a pinned manifest check committed bytes. A separate construction proof must
  establish that those bytes were derived completely from the named chain and
  prior state. [Archive RFC](../rfc/0001-private-history.md)
- The first PIR backend is a two-replica XOR reference for fixed-width rows
  under a non-collusion assumption. The archive, scope and record layout must
  agree at both replicas. Record query count and timing separately from the
  selection privacy of a single query. The single-server phase will measure
  YPIR on the same fixture and account for setup or refresh. [Private retrieval research](../wiki/private-retrieval.md)
- Decide how the client learns the accepted manifest and the backend's record
  address space before relying on discovery. Version and validate metadata
  before allocating buffers. Exercise shared replica control, wrong snapshot,
  retention, reorg and fallback. Count every directory, page, proof and body
  read, including misses, retries and cold setup.
  [Archive operations #7](https://github.com/Roasbeef/fermion/issues/7)
- A clear locator or proof-path fetch discloses its selection. Specify the
  locator-only and body-private profiles separately and measure them at their
  stated leakage. The wallet advances its durable cursor only after applying
  authenticated coverage for the accepted branch. [Archive RFC](../rfc/0001-private-history.md) ·
  [Wallet recovery architecture](wallet-recovery-architecture.md)
- Header validation, complete archive construction, UTXO membership or
  spentness, and the Lightning channel root are distinct proof statements.
  Bind each result to its scope and record which inputs remain trusted.
  [Proof research](../wiki/proofs.md) · [Lightning RFC](../rfc/0003-open-channels.md)

## Closing the current wave

The reference slice closes with one reproducible end-to-end fixture, privately
read row and proof data, wired error paths for unavailable or invalid reads,
and a recorded trusted-root and replica-independence model. Its tests should
cover present and absent scripts, shared transactions and multiple events,
pagination and fork or manifest substitution. Preserve byte vectors and a
clear-read oracle when they become inputs to the next slice. Record the actual
commands, outcomes and open limitations in the handoff.
[Reference #4](https://github.com/Roasbeef/fermion/issues/4) · [Current handoff](next.md)

The milestone closes when the archive and wallet paths have reproducible
positive and negative receipts, the proof claims have explicit public inputs
and a verifier at the named boundary, and the comparison publishes cold and
warm end-to-end costs on common workloads. Review failures and adjust the
corresponding issue if a proposed gate proves unavailable or depends on a
decision still open. [Decision and experiment register](../wiki/experiments.md)
