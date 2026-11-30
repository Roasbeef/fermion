# Research index

| Topic | Question it answers |
| --- | --- |
| [Current handoff](../docs/next.md) and [execution](../docs/execution.md) | Where does a contributor start, and how is the result verified? |
| [Milestone issue plan](../docs/issue-plan.md) | Who owns each open question and what result closes it? |
| [Private locator reference](../docs/private-locator-recovery.md) | How are a hit, an empty lookup and a corrupted page handled? |
| [Filters and wallet access patterns](filters.md) | Which wallets benefit from range unions, filter cascades and SIMD? |
| [Wallet-scale simulation](../simulations/walletscale/) | How do wallet age, watch sets, HD lookahead, reuse, cache state and observable shard selection change the bandwidth crossover? |
| [Wallet workload comparison](../docs/system-design.md#what-the-wallet-traces-support) | How do the published Pi 5 measurements, range occupancy and modeled PIR bytes affect the recovery plan? |
| [DuetORAM vs SkrrtPIR](../experiments/privatecompare/) | How much does the same restore cost with hidden shard selection and authenticated private body reads? |
| [When private retrieval pays](retrieval-families.md) | Which of PIR, ORAM, MPC, searchable encryption, enclaves and filters fit a public archive with cold wallets, and for which wallets? |
| [Retrieval families in Go](../experiments/retrieval/) | What does one wallet lookup cost through two-server, batched, single-server and ORAM backends on the same table? |
| [Private reads and archive layout](private-retrieval.md) | Which PIR schemes belong in each benchmark? |
| [Mainnet extraction and wallet replay](../docs/next.md) | What actually ran on Bitcoin blocks, matched wallet queries and the Neutrino adapter? |
| [Filter floor on modern blocks](../experiments/filterfloor/) | How few bytes can peer-served filters cost on a real recent epoch, and which lever buys what? |
| [Filters that are cheaper to prove](../experiments/filterproof/) | Which filters of created scripts and spent outpoints find every event on a real epoch, what do wallets download, and how many guest cycles do two ways to check a filter take? |
| [Early mainnet filter replay](../experiments/filterreplay/) | What do staged, grouped and range filters cost on real blocks? |
| [Admission, bodies, UTXO and channel profiles](../rfc/archive-discovery.md) | How are replicas admitted, and what do the [body](../rfc/private-body-retrieval.md), [UTXO](../rfc/utxo-proof.md) and [channel registry](../rfc/channel-root-profile.md) verifiers check? |
| [Proofs and Lightning](proofs.md) | What exactly can the wallet verify? |
| [Decision and experiment register](experiments.md) | Which choices are provisional and what would change them? |
| [Source catalog](../raw/sources.md) | Where is the primary evidence? |
| [Replay](../simulations/README.md) | How were the transfer numbers obtained? |
| [Staged transfer simulation](../simulations/progressive/README.md) | How do one, 24, 128 or 512 watched scripts change the bandwidth tradeoff? |
| [Formal checks](../formal/README.md) | Which prefix, recovery and authentication properties have executable models? |
| [Research log](log.md) | What changed and why? |

Read the [design](../docs/system-design.md) for the system as a whole and the RFCs linked from the [project index](../README.md) for proposed requirements.
