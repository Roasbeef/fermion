# Fermion

Fermion studies private recovery of Bitcoin wallet history. A wallet can ask an archive for the receives and spends of a script, verify that history through a particular block, then follow the tip with Neutrino. Neutrino Flavors is the companion research track for peers serving refinements and range filters. Neither proposal requires a consensus change.

| Start here | What it covers |
| --- | --- |
| [System design](docs/system-design.md) | P2P vs. PIR by wallet workload, filter and SIMD measurements, trust assumptions and milestones |
| [Archive protocol architecture](docs/archive-protocol-architecture.md) | Proposed snapshot lifecycle, wallet recovery states, ownership and failure handling |
| [Wallet recovery architecture](docs/wallet-recovery-architecture.md) | Implemented Neutrino handoff, replay model and ownership of wallet state |
| [Private history RFC](rfc/0001-private-history.md) | Snapshot commitments, events, page authentication and recovery |
| [Filter extensions draft BIP](rfc/0002-filter-flavors.md) | Negotiation, progressive basic filters and range negatives |
| [Lightning proof RFC](rfc/0003-open-channels.md) | An open announced-channel root and funding spentness |
| [Simulation](simulations/README.md) | Executable mainnet-fixture replay, transfer assumptions and sensitivity |
| [Research wiki](wiki/index.md) | Source notes, comparisons, decisions and outstanding experiments |

The specifications are local drafts. The repository currently contains documents, data and a runnable simulation. Protocol interoperability, proof generation and live PIR costs remain experimental.
