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
