# Fermion documentation

Start with the [current handoff](next.md). It records the latest working path, the decisions that constrain it and the next issue to take. The [execution guide](execution.md) explains how to split, verify and land a change. The [issue plan](issue-plan.md) gives the exit criterion for each milestone.

| Question | Where to look |
| --- | --- |
| Which path fits a particular wallet? | [System design](system-design.md) and [wallet workloads](../wiki/filters.md) |
| How does a wallet verify a private locator or absence? | [Implemented private lookup](private-locator-recovery.md), [archive profile](../archive/README.md) and [logical RFC](../rfc/0001-private-history.md) |
| How does the peer client recover or skip a block? | [Progressive peer architecture](progressive-runtime-architecture.md) and [staged filter profile](../bips/progressive-basic-filters.md) |
| How do history pages reach wallet state? | [Archive handoff and actual Neutrino adapter](wallet-archive-handoff.md), [body profiles](../rfc/private-body-retrieval.md) and [wallet ownership](wallet-recovery-architecture.md) |
| What do the backends cost on the same wallet? | [Measured comparison](../experiments/ypir/README.md), [BIP157 fixture](../experiments/comparison/README.md) and [real mainnet filter replay](../experiments/filterreplay/README.md) |
| How is the header chain proved, and what does a client check? | [Header proof architecture](header-proof-architecture.md) |
| What is the proving work and where does it resume? | [Proof wave brief](proof-wave.md) and the [epoch probe](../experiments/chainproof/README.md) |
| Which claims can I verify today? | [Header receipt](../experiments/headerproof/README.md), [UTXO openings](../rfc/utxo-proof.md) and [open-channel registry](../rfc/channel-root-profile.md) |
| What evidence supports a design choice? | [Research wiki](../wiki/index.md), [source catalog](../raw/sources.md) and [formal checks](../formal/README.md) |
| When is private retrieval worth its cost? | [Retrieval study](../wiki/retrieval-families.md), [Go measurements](../experiments/retrieval/README.md), [wallet-scale model](../simulations/walletscale/README.md) and [backend projection](../experiments/privatecompare/README.md) |
| How does a wallet choose replicas and survive a snapshot rollover? | [Admission and rollover](../rfc/archive-discovery.md) |
| How is a snapshot derived from blocks, and what is the target design? | [Bounded extractor](../extract/README.md) and [archive protocol architecture](archive-protocol-architecture.md) |
| How do I run the peer extensions against a real node? | [Simnet harness](../integration/README.md) and [range tool](../cmd/fermion-range/README.md) |
