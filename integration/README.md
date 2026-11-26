# Progressive recovery on simnet

Build btcd from the revision that implements `--experimentalprogressivecfilters`,
then run the opt-in test with that binary.

```sh
BTCD_BINARY=/path/to/btcd go test -tags=integration ./integration -v
```

The test mines two coinbase-only blocks and rebuilds each basic compact filter
from its full block. It checks all four grouped `getcfstages` exchanges against
those independently derived filters, then exercises single-block `getcfstage`
and ordinary BIP157 fallback over the same connection. The recovery actor
verifies the exact canonical bytes for both retrieval paths.

The same package checks the precomputed range over simnet genesis against its canonical outputs. It rejects a wrong network, branch or projection and checks the staged codec and btcd framing against the published JSON vector. CI builds the [pinned btcd revision](https://github.com/Roasbeef/btcd/commit/6d0e227e43150c05b8723db3d2d68d88bf960248) before running the harness.
