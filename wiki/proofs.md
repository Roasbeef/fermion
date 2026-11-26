# Proofs and Lightning

| Statement | Public binding | Remaining assumption or input |
| --- | --- | --- |
| Recursive header verification | Starting state, network, ending block hash, height, cumulative work, ordered header root and difficulty/time context | Independent tip observations and a valid starting anchor |
| Basic-filter derivation | Block commitments, prior filter header and checked input/output extraction | Authentication of every spent prevout and the actual filter contents |
| History index construction | Parent state, covered branch, event extraction and dictionary/page commitments | Deterministic placement and completeness across receives and spends |
| UTXO state | Transition from an accepted UTXO root to the chosen stop block | A way to prove the root's derivation. A membership opening proves one fact relative to that root |
| Open-channel root | UTXO root, stop hash, corpus hash, announcement rules and registry root | Completeness is relative to the committed gossip corpus |

**Measured header proof.** The Go guest verified mainnet heights 32,256–32,271, including nBits, work and median time past across a retarget. The 223,455-byte receipt includes its 140-byte journal and covers 1,280 raw header bytes. In byte count alone that receipt equals about 2,794 raw headers. Testing recursion on such a range still requires proving it. The fixed experiment took 270.1 seconds to prove and 22.0 ms to verify on the measured Xeon. The host pins the starting anchor and time context. The next comparison should measure the same header and index statements with Magnetar and BinarySpartan. [Reproduction](../experiments/headerproof/README.md) · [Machine-readable receipt](../experiments/headerproof/measurement.json) · [Proof research sources](../raw/sources.md)

**State and channels.** Native UTXO transition verification covers the historical height-9 outpoint spent at 170. The channel registry verifies four announcement signatures, the original funding transaction and its status at a pinned checkpoint. The registry's claim covers the committed corpus. Succinct index construction and mobile measurements remain open. [UTXO proof](../rfc/utxo-proof.md) · [Channel-root profile](../rfc/channel-root-profile.md)

**Lightning priority.** Prove which valid announcements in a specified corpus still have live funding outputs at H. Private spentness of one known funding outpoint is a secondary query. A Merkle proof for a channel entry cannot establish the graph's coverage, remote liquidity or a private channel's existence. [RFC 0003](../rfc/0003-open-channels.md) · [BOLT7 and UTX](../raw/sources.md)
