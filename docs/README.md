# Fermion documentation

Start with the [current handoff](next.md). It records the latest working path, the decisions that constrain it and the next issue to take. The [execution guide](execution.md) explains how to split, verify and land a change. The [issue plan](issue-plan.md) gives the exit criterion for each milestone.

| Question | Where to look |
| --- | --- |
| Which path fits a particular wallet? | [System design](system-design.md) and [wallet workloads](../wiki/filters.md) |
| How does a wallet verify a private locator or absence? | [Implemented private lookup](private-locator-recovery.md), [archive profile](../archive/README.md) and [logical RFC](../rfc/0001-private-history.md) |
| How does the peer client recover or skip a block? | [Progressive peer architecture](progressive-runtime-architecture.md) and [staged filter profile](../bips/progressive-basic-filters.md) |
| How do history pages reach wallet state? | [Archive handoff and actual Neutrino adapter](wallet-archive-handoff.md), [body profiles](../rfc/private-body-retrieval.md) and [wallet ownership](wallet-recovery-architecture.md) |
| What do the backends cost on the same wallet? | [Measured comparison](../experiments/ypir/README.md), [BIP157 fixture](../experiments/comparison/README.md) and [real mainnet filter replay](../experiments/filterreplay/README.md) |
| Which claims can I verify today? | [Header receipt](../experiments/headerproof/README.md), [UTXO openings](../rfc/utxo-proof.md) and [open-channel registry](../rfc/channel-root-profile.md) |
| What evidence supports a design choice? | [Research wiki](../wiki/index.md), [source catalog](../raw/sources.md) and [formal checks](../formal/README.md) |
