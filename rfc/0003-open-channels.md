# RFC 0003 · Authenticated open announced-channel root

**Status** Research draft. The primary deliverable is one reusable commitment to the open announced channels at a named block.

### Statement

Public inputs identify the network genesis, block height and hash, an authenticated UTXO commitment, a versioned announcement corpus commitment, the accepted announcement rules and an output registry root. The prover checks every announcement in the named corpus, verifies the required signatures, resolves its funding outpoint and checks that its script and keys match the applicable announcement rules. It retains valid entries whose funding outputs are unspent at the named block. The proof must justify both inclusion and exclusion as it deterministically constructs the registry. Order leaves by funding outpoint, resolving duplicate identical announcements once. Contradictory valid metadata for one outpoint requires a specified tie-break or an explicit conflict result before a final wire profile.

### Client and updates

A wallet verifies the statement against its accepted branch, then checks membership branches for channel queries. An absence result applies only to the chosen corpus and rules. Different gossip collectors can honestly observe different announcements. The statement covers neither private channels nor directional balances or current routability.

For an individual known funding outpoint, verify UTXO membership at H or a proven spending event through H. A missing membership response means unknown. Continue watching spends above H. A new spend removes the channel from subsequent roots. On reorg roll back to an ancestor and recompute branch-specific entries. A closed and re-opened or spliced channel must be interpreted against the actual funding outpoint and applicable announcement rules.

Fixtures should cover valid open, confirmed close, orphaned close, wrong funding script, conflicting announcements, missing gossip and a proof for a different block at the same height. Precise corpus canonicalization, eligible channel versions, leaf encoding and the completeness proof are open specification work. [Proof research](../wiki/proofs.md)
