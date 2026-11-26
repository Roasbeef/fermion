# Clear locator schedules

`directory_fixture.py` runs two fixed schedules against the same deterministic
walletscale case as the body fixture. The input is 365 days, one active script,
a 0.001 dispersed hit density, seed 7, and 40 additional unused scripts. Each
of the 27 touched 2,016-block epochs gets one bounded test shard. Filler keys
give each directory exactly 1,601 sorted live rows. The fixture omits the
background history and sharding work of a full archive.

Each shard has one 4,096-leaf tree over 512-byte row payloads. The epoch and
position enter the leaf commitments, with 12 sibling hashes appended to each
authenticated reply for 896 bytes per reply. The fixture commits a directory
prefix and a page region in the same tree. It reserves the last index for an
authenticated empty row. Implicit lower and upper boundaries come from the
known sorted directory count. The route reply uses the 32-byte key projection
without a proof. Keys, tags, tree hashing, event encoding, and padding are
local fixture formats. The locator page contains up to six events, each with
the big-endian height and transaction position, its per-script event index,
and the expected stripped transaction ID. The body oracle independently
checks stripped bytes and Bitcoin inclusion paths. The production manifest,
chain branch binding, archive row encoding, and PIR transport are outside the
scope of this executable check.

The ordinary search retains previously authenticated comparison rows until
it proves inclusion or an adjacent bracket. The routed search runs the same
comparisons on the projected keys and always requests two authenticated rows.
Inclusion uses the matching row and a dummy. Absence uses adjacent live
indices with the target strictly between their committed keys. At a boundary,
it verifies the first or last live row and a dummy. Missing or invalid replies
switch remaining requests to dummies while keeping the public sequence of
request kinds and counts fixed. Correctness assumes a trusted manifest for a
strictly sorted, unique live prefix. The proof authenticates the answer
against that committed archive view. It does not prove that the snapshot
incorporated all chain history.

The two schedules check the same expected events against pinned shard roots.
Both return 18 present and 1,089 absent script-epoch pairs. They recover
80 events in 21 actual pages and decode the same 64 distinct locators as the
body oracle. Each schedule makes 12,177 full page reads, of which 12,156
are dummies. The rounded-up 64-byte projection can be priced separately.
The fixture's 32-byte projection has 13,284,000 bytes of raw rows and proofs,
compared with 21,821,184 bytes for ordinary search. These counts exclude PIR
queries, cryptographic answer expansion, setup, and network framing.

Run the commands from the repository root after placing the directory and
body fixture files together under `experiments/privatecompare`.

```sh
python -B -m unittest experiments.privatecompare.test_directory_fixture
python -B -m experiments.privatecompare.directory_fixture
```

The public two-page sensitivity also replays all 1,107 script-epoch pairs
with both directory schedules and the same pinned roots. Every decoded
distinct locator retrieves its matching fixture body row and verifies
against the independently pinned synthetic Bitcoin root. The one-slot
counterexample rejects a seven-event history and still issues its one
scheduled page read. A peer can force rejection by censoring hints or
steering to the wrong bracket, so padded rejection provides integrity and
retains the public read schedule while successful service still depends on
an available peer. The cross-epoch root substitution test rejects authentic
rows from a different shard root. The fixture has one shard per epoch and
uses the epoch to domain-separate these roots.
