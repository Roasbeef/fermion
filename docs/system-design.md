# System design

A wallet derives receive and change scripts locally, chooses its historical coverage, and hands a block-hash cursor back to Neutrino. The archive answers questions about scripts. A P2P provider serves the same filter object to every wallet asking for a block or range. Those access patterns have different costs and privacy properties.

| Wallet operation | First choice | What changes the choice |
| --- | --- | --- |
| Follow the tip, brief offline interval | Basic P2P filters | Cached filters can be tested against an expanded watch list |
| Recover an HD wallet from seed | Query a sealed directory in batches, then follow the live tail | Gap windows, change branches and absent scripts consume reads. Compare against a scan from the wallet birthday |
| Recover a frequently reused script | Read one directory entry and the ordered pages for that script | Page fill, witness size and distinct matching block count dominate |
| Look up a sparse historical watch | Authenticated range filter or one private lookup | Range overlap and candidate-block volume decide |
| Check a known funding outpoint | Proven UTXO membership at H or authenticated spend history through H | A UTXO snapshot alone cannot rebuild historical wallet activity |

### Trust and state ownership

| Owner | State and decision |
| --- | --- |
| Wallet | Descriptor, derivation and gap policy, observed tips, accepted chainwork, verified roots, wallet transactions and rollback cursor |
| Full-node index builder | Canonical receive and spend extraction, archival page bytes, authenticated prevout lookup and deterministic construction |
| Prover | Attests the declared computation from a known starting state to public roots and block hash |
| PIR operator | Serves fixed records under the advertised snapshot and PIR suite. It sees timing, volume, network origin and any public partition selection |
| P2P peer | Serves public objects. Conditional refinement and block requests expose candidate heights |
| Gossip collector | Chooses and commits an announcement corpus. Its coverage determines what a Lightning registry can claim |

Each accepted snapshot names its network, block hash, coverage and version. A header-only recursive proof can compress verification of linkage, work, difficulty and time rules. Separate proofs establish the index against blocks and authenticated prevouts, or the wallet adopts an explicit root trust policy. A proof about one branch cannot establish global freshness or availability. The wallet compares independently observed tips and handles reorganizations.

### Deployment and costs

Start with a single-server PIR profile. Wallets can learn endpoints from configurable bootstrap catalogs, their own node or an out-of-band URL. Each endpoint advertises its snapshot ID, supported suites, record size and service limits. A directory signature authenticates the advertisement. The wallet independently checks the snapshot root. A two-server profile needs separate operators with a credible non-collusion assumption and identical database versions.

Price a P2P recovery as uncached filter bytes plus bytes in the union of candidate blocks. Price PIR as cold setup plus every physical directory and body read, both directions, with authentication, update traffic and padding. Add server CPU, memory bandwidth, snapshot rebuild time and mobile latency as separate measures. A slow uplink can decide the result even when total bytes fall.

### Experiments in order

1. Reproduce the [fixture replay](../simulations/README.md). Build a real index over the same interval, including multiple events in one block, empty scripts, large witnesses and duplicate cross-script bodies.
2. Compare small-record directory PIR and large-page body PIR at the same privacy budget. Report cold and returning clients and public partition leakage. [PIR candidates](../wiki/private-retrieval.md)
3. Prove a header transition in the Go guest and measure receipt size, prover cycles, preprocessing and verification. Add fully checked prevout lookup and history construction as a separately measured statement. [Proofs](../wiki/proofs.md)
4. Replay a fork during discovery and during the wallet handoff. Test fully spent histories, absent keys and a payment just beyond a growing HD window. Then add the open-channel statement in [RFC 0003](../rfc/0003-open-channels.md).
