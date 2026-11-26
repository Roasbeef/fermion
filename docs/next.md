# Current handoff

The private-history milestone starts from `main` at `e4f376e459f6`, which
includes the progressive-filter prototype at `11b02525478ea` and its
architecture companion at `51ffed7812d7`. Use the issue plan for acceptance
criteria and phase dependencies.
[Prototype PR](https://github.com/Roasbeef/fermion/pull/2) ·
[Architecture PR](https://github.com/Roasbeef/fermion/pull/3) · [Issue plan](issue-plan.md)

## Baseline

The progressive-filter prototype reconstructs canonical basic filters across
four stages, authenticates the complete filter against an expected basic hash
and falls back to BIP157 when staged recovery fails. The separate catalog
experiment authenticates a stage-zero digest under a root obtained
independently. The range server derives unions from original scripts. The [btcd server](https://github.com/Roasbeef/btcd/tree/experimental/progressive-cfilters) and [Neutrino client](https://github.com/Roasbeef/neutrino/tree/experimental/progressive-cfilters) are the regtest and simnet peer baselines. [Filter RFC](../rfc/0002-filter-flavors.md) ·
[Peer harness](../integration/README.md)

The repository includes a synthetic transfer budget and executable models for
progressive recovery. The budget records its assumed authentication and
framing costs. ProVerif, P, Lean and TLC evidence applies to the model
assumptions and checks stated in the formal README. [Transfer simulation](../simulations/progressive/README.md) ·
[Formal suite](../formal/README.md)

The private-history RFC fixes the logical objects, event order and conditions
for accepting history. The archive and wallet architecture documents describe
which parts are proposed and where the existing Neutrino scan takes over.
[Private history RFC](../rfc/0001-private-history.md) ·
[Archive architecture](archive-protocol-architecture.md) ·
[Wallet recovery architecture](wallet-recovery-architecture.md)

## Authenticated locator reference

[PR #14](https://github.com/Roasbeef/fermion/pull/14) implements this slice and records its verification. The next chain-data task is [btcd interval extraction, #5](https://github.com/Roasbeef/fermion/issues/5).

The reference implementation builds fixed directory and event rows from
supplied records and verifies histories or absence against an independently
pinned manifest. The archive package owns manifest and row verification. The
XOR package owns query shares, replica evaluation and response reconstruction.
The demo uses two in-process handlers to return each row and its proof through
the same private read. It pads directory and page rounds to the public budget.
[Reference issue #4](https://github.com/Roasbeef/fermion/issues/4) ·
[Archive profile](../archive/README.md) · [XOR reference](../pir/xor/) ·
[Demo](../cmd/fermion-pir/)

The local demo verified a 14-event history, proved an absent script, and
rejected a corrupted page proof under the pinned fixture root `7a7b6a56…`.
Each case made nine logical reads and 18 endpoint requests, totaling 1,692
request bytes and 14,274 response bytes in the demo's binary framing.
The archive and XOR tests passed under Go 1.26.10. Reproduce with
`go run -mod=readonly ./cmd/fermion-pir` and
`go test -mod=readonly ./archive ./pir/...`.

The fixture supplies synthetic resolved events and a caller-selected scope.
The trusted manifest fixes coverage relative to that projection. Real block
extraction and construction proofs have separate acceptance gates. Row
selection privacy relies on independent operators with access to one share
each. The measurements cover local framed messages. Timing, public metadata
and later body requests have their own disclosure. [Private retrieval research](../wiki/private-retrieval.md)

Lean 4.19.0 checked full-row recovery for the finite bit model and the
bijection that preserves a uniform selector at either independent replica.
Run `formal/check.sh lean` with the pinned toolchain. [Formal scope](../formal/README.md#two-server-xor-pir)

## First single-server YPIR result

The pinned upstream YPIR+SP implementation retrieved one complete 704-byte
Fermion row and authenticated it against the independently pinned manifest.
It padded the record to 3,584 bytes in a 2,048-row native table. The single
online query used 487,424 bytes up and 12,288 bytes down. This establishes the
row retrieval and verification path. The workload, scaling and backend
selection work remains on #6. [Experiment receipt](../experiments/ypir/README.md) ·
[YPIR #6](https://github.com/Roasbeef/fermion/issues/6)

## Next, in order

1. Extract a pinned btcd block interval using the authenticated locator
   reference. Include the predecessor UTXO state and verify deterministic roots, missing prevout
   failures and a competing fork. [Extraction #5](https://github.com/Roasbeef/fermion/issues/5)
2. Expand the single-server YPIR measurement to complete workloads and
   larger archives, then choose the backend and its Go boundary. Specify
   versioned discovery, replica independence and snapshot rollover.
   Account for cold setup, row and proof bytes, separate upload and download,
   server work and latency. [YPIR #6](https://github.com/Roasbeef/fermion/issues/6) ·
   [Archive operations #7](https://github.com/Roasbeef/fermion/issues/7)
3. Apply authenticated history at the wallet boundary, then follow Neutrino
   above the durable snapshot cursor. Exercise crash and fork replay and
   measure each body's retrieval and disclosure profile.
   [Bodies #8](https://github.com/Roasbeef/fermion/issues/8) ·
   [Wallet handoff #9](https://github.com/Roasbeef/fermion/issues/9)
4. Check header work, index construction and predecessor UTXO state as
   separate statements. Bind receipts to the accepted chain and measure prover,
   verifier and packet costs. [Header and construction proofs #10](https://github.com/Roasbeef/fermion/issues/10) ·
   [UTXO proof #11](https://github.com/Roasbeef/fermion/issues/11)
5. Establish an open announced-channel root under a named gossip coverage
   policy, then attach the funding spentness proof.
   [Lightning #12](https://github.com/Roasbeef/fermion/issues/12)

The P2P comparison can proceed on the existing fixture in parallel. Feed its
metadata, filter, block and CPU costs into the eventual comparison on common
workloads. [P2P benchmark #13](https://github.com/Roasbeef/fermion/issues/13)

## Updating this handoff

After each wave, record the revision, fixture, verification results, and
next executable task here. Keep protocol decisions in the RFC, research
findings in the wiki, and acceptance criteria in the issue plan.
[Execution](execution.md) · [Research index](../wiki/index.md)
