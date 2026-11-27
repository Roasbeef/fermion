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
| [M1. Authenticated locator recovery](https://github.com/Roasbeef/fermion/milestone/1) | Archive builder, row codec and verifier, two-replica Go reader, and a btcd extraction fixture | Verified on the pinned block fixture. | Verified present and absent histories with privately read proofs. Rejected tampering, wrong scope, missing and reordered pages. Two-server reads agree with clear fixture reads. A pinned btcd interval replays to the same root, rejects missing prevouts and distinguishes forks. [Reference #4](https://github.com/Roasbeef/fermion/issues/4) · [Extraction #5](https://github.com/Roasbeef/fermion/issues/5) |
| [M2. Single-server PIR and archive operations](https://github.com/Roasbeef/fermion/milestone/2) | YPIR benchmark and Go adapter boundary, manifest discovery and replica metadata | M1's reader and fixture give an oracle | Same authenticated records through the selected suite. Parameter, setup, refresh, padding, upload, download, server CPU, memory and latency receipts. Version and manifest binding, replica identity, freshness and rollover. [YPIR #6](https://github.com/Roasbeef/fermion/issues/6) · [Archive operations #7](https://github.com/Roasbeef/fermion/issues/7) |
| [M3. Wallet restore and body privacy](https://github.com/Roasbeef/fermion/milestone/3) | Body and witness evidence, script discovery, applied history, cursor handoff and fork reconciliation | Authenticated reads and a stable manifest descriptor | End-to-end fixture from initial discovery through accepted history and tip following, checked against a full-block oracle. Rejection and restart tests for incomplete coverage, replay, stale scope and a competing fork. Measure each body's retrieval and disclosure profile. [Bodies #8](https://github.com/Roasbeef/fermion/issues/8) · [Wallet handoff #9](https://github.com/Roasbeef/fermion/issues/9) |
| [M4. Proof-backed commitments](https://github.com/Roasbeef/fermion/milestone/4) | Header work, archive and filter construction, predecessor UTXO state and spentness | Deterministic extraction and a replayable recovery contract | Separate public inputs and independently verified receipts. Compare the header receipt plus public inputs with 80 bytes per header. Test missing prevouts and rollback, then report prover and mobile verifier costs. [Header and construction proofs #10](https://github.com/Roasbeef/fermion/issues/10) · [UTXO proof #11](https://github.com/Roasbeef/fermion/issues/11) · [Proof wave brief](proof-wave.md) |
| [M5. Lightning channel proofs](https://github.com/Roasbeef/fermion/milestone/5) | Announced open-channel root and funding-outpoint spentness | A stated gossip coverage policy. Funding checks use the M4 spentness statement. | Open, closed and omitted-announcement fixtures under the named source assumption. Measured root update, proof size and verification cost. [Lightning #12](https://github.com/Roasbeef/fermion/issues/12) |
| [P2P field validation](https://github.com/Roasbeef/fermion/milestone/6) | Mainnet wallet replay and scalar or SIMD filter benchmarking | The existing peer and replay fixtures can support the initial comparison | Replay identical watch sets across BIP157, staged and range variants. Report metadata, refinement, blocks, false positives, latency and CPU, including the x86 and arm64 crossover. [P2P benchmark #13](https://github.com/Roasbeef/fermion/issues/13) |

The M1 archive and PIR packages can be developed independently against a
fixed record contract. One integration owner exercises their combined behavior
before describing a verified private restore. Subsequent work can explore suite
parameters or proof costs early. Acceptance of those slices requires the
earlier fixture or statement named above. [Execution guide](execution.md)

M1 has a pinned real mainnet replay and a private lookup through the resulting archive. M2 has complete matched workloads at two table sizes, a replacement-snapshot run and a replica-selection reference. The [current handoff](next.md) gives the backend decision, per-profile totals and the next open gate. [Extraction](../extract/README.md) · [YPIR measurements](../experiments/ypir/README.md) · [Discovery](../rfc/archive-discovery.md)

## Architecture decisions and open gates

- The builder owns ordered extraction and deterministic row construction. The
  client owns root selection, verified reads and exact coverage. Proofs against
  a pinned manifest check committed bytes. A separate construction proof must
  establish that those bytes were derived completely from the named chain and
  prior state. [Archive RFC](../rfc/0001-private-history.md)
- Private retrieval fits this archive in three forms: two replicas with
  DPF keys and a batch code, stateless single-server reads for a few
  lookups on a small table, and an enclave as a separate trust tier.
  Wallet-held ORAM, searchable-encryption tokens and PSI do not fit a
  public archive with cold clients.
  [Retrieval study](../wiki/retrieval-families.md)
- The first PIR backend is a two-replica XOR reference for fixed-width rows
  under a non-collusion assumption. The archive, scope and record layout must
  agree at both replicas. Record query count and timing separately from the
  selection privacy of a single query. The single-server replay measures
  YPIR on the same fixture and records full snapshot replacement. [Private retrieval research](../wiki/private-retrieval.md)
- The implemented selection policy binds the accepted scope, manifest,
  table and retention to independently assessed replicas. The caller
  still supplies the trust anchor, active chain and authenticated endpoints. Count every directory, page, proof and body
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

The wallet-scale study prices fixed page budgets, public routing, all-shard cover and clear body retrieval using mainnet-calibrated inputs. M3 still needs an equal-disclosure comparison with a physical archive, privately retrieved bodies and heavy-script overflow. The early-mainnet replay delivered the first real-block comparison for P2P validation. Recent, dense blocks remain. Compare real mainnet refinement bytes against the staged and range projections on the same matched heights. [Wallet study](../simulations/walletscale/) · [Bodies #8](https://github.com/Roasbeef/fermion/issues/8) · [Peer validation #13](https://github.com/Roasbeef/fermion/issues/13)

For private bodies, the compact DuetORAM fixture now retrieves complete verified transaction evidence. SkrrtPIR has a reproducible byte projection on the same padded schedule. Those totals inherit the epoch and sorted-directory layout. The Go retrieval experiment measures hashed slots, DPF keys and a batch code on one table and projects a 41-script two-replica restore at 0.75 MB against 128 GiB. An unsharded, independently verifiable real-block restore, a multi-core run at archive scale and a native single-server batch execution remain open. [Matched experiment](../experiments/privatecompare/) · [Retrieval experiment](../experiments/retrieval/README.md) · [Bodies #8](https://github.com/Roasbeef/fermion/issues/8)

## Acceptance status

The pinned locator reference, real-block extraction, matched backend comparison and replica admission have met the first two milestone gates. The remaining issues have runnable experiments and explicit next gates in the [current handoff](next.md). Closing later milestones requires live wallet integration, the stated proof and corpus assumptions, and representative measurements on the target hardware. [GitHub milestones](https://github.com/Roasbeef/fermion/milestones) · [Decision and experiment register](../wiki/experiments.md)
