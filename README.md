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

## Run the Go prototype

The catalog publisher derives stage-zero commitments from complete basic filters. The recovery actor reconstructs individual filters or falls back to BIP157. The range tool builds a union from original output and spent-prevout scripts across a contiguous interval.

```sh
go test ./...
go run ./simulations/progressive
go run ./cmd/fermion build regtest <filters.tsv >catalog.bin 2>catalog.root
go run ./cmd/fermion serve regtest "$(cat catalog.root)" catalog.bin 127.0.0.1:8080
```

Each input line contains a block hash in Bitcoin display order and canonical BIP158 filter hex. A wallet must obtain the expected root independently of the serving peer. GET `/catalog/<root>` retrieves the full catalog.

- [Progressive recovery architecture](docs/progressive-runtime-architecture.md)
- [Stage encoding, wire messages and catalog](bips/progressive-basic-filters.md)
- [Range construction and verification](bips/range-union-filters.md)
- [Live peer tests](integration/README.md)
- [Synthetic transfer model](simulations/progressive/README.md) and [formal models](formal/README.md)
- [Development conventions](CONTRIBUTING.md)

The implementation targets regtest and simnet. PIR pages, proof-backed catalogs, authenticated UTXO proofs and the open-channel root are research tracks.
