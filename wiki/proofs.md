# Proofs and Lightning

| Statement | Public binding | Remaining assumption or input |
| --- | --- | --- |
| Recursive header verification | Starting state, network, ending block hash, height, cumulative work, ordered header root and difficulty/time context | Independent tip observations and a valid starting anchor |
| Basic-filter derivation | Block commitments, prior filter header and checked input/output extraction | Authentication of every spent prevout and the actual filter contents |
| History index construction | Parent state, covered branch, event extraction and dictionary/page commitments | Deterministic placement and completeness across receives and spends |
| UTXO state | Transition from an accepted UTXO root to the chosen stop block | A way to prove the root's derivation. A membership opening proves one fact relative to that root |
| Open-channel root | UTXO root, stop hash, corpus hash, announcement rules and registry root | Completeness is relative to the committed gossip corpus |

**First proof experiment.** Use the existing Go/RISC Zero toolchain to check real retarget boundaries, timestamps and cumulative work for a short prefix, aggregate receipts and measure the serialized artifact. Compare against 80 bytes for each raw header. A 300 KiB receipt crosses the raw-header byte count at 3,840 headers, before verifier parameters or openings. A receipt size measured for a different guest is a planning input. Benchmark Magnetar (RV64I) and its BinarySpartan proof engine on the actual header/hash and index workloads with proving time, memory, verifier time and setup reported separately. [ZS, GOZK, MAG and BSP](../raw/sources.md)

**Lightning priority.** Prove which valid announcements in a specified corpus still have live funding outputs at H. Private spentness of one known funding outpoint is a secondary query. A Merkle proof for a channel entry cannot establish the graph's coverage, remote liquidity or a private channel's existence. [RFC 0003](../rfc/0003-open-channels.md) · [BOLT7 and UTX](../raw/sources.md)
