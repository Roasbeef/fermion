# Working on Fermion

Fermion is a research repository. It studies how a Bitcoin wallet can recover
and authenticate its history from an archive without revealing which scripts
it owns, and how peers could serve cheaper filter representations. Most of the
tree is a Go reference with executable evidence. The rest is drafts, a research
wiki and the receipts those conclusions rest on.

## Start here

Read the handoff for the active milestone, the pinned baseline and the next
work. Read the execution guide before planning, assigning or verifying a
slice. The issue plan records which results gate the next phase.
[Handoff](docs/next.md) · [Execution](docs/execution.md) ·
[Issue plan](docs/issue-plan.md)

Read the RFC that owns the changed boundary. The archive RFC covers
manifest commitments, absence, pages and wallet handoff. The filter RFC
covers progressive basic filters and range negatives. The Lightning RFC
covers the announced channel root and funding spentness.
[Archive](rfc/0001-private-history.md) ·
[Filters](rfc/0002-filter-flavors.md) · [Lightning](rfc/0003-open-channels.md)

Four profiles refine those RFCs for code that already runs. Read the one
beside the package you change.
[Replica admission](rfc/archive-discovery.md) ·
[Transaction bodies](rfc/private-body-retrieval.md) ·
[UTXO openings](rfc/utxo-proof.md) ·
[Channel registry](rfc/channel-root-profile.md)

Record verified state and the next executable step in the handoff at the
end of a wave. Put durable protocol decisions in the RFC and measured
findings in the research wiki with their evidence. Update the issue and
issue plan when a result changes the diagnosis or a dependency.

## Repository map

| Path | What it holds |
| --- | --- |
| `archive/`, `extract/` | Fixed-row history snapshot, manifest and verifier. A bounded extractor that derives one from pinned mainnet blocks. [Profile](archive/README.md) · [Extractor](extract/README.md) |
| `pir/`, `cmd/fermion-pir/` | Two-replica XOR reference and the private locator lookup that uses it. [Walkthrough](docs/private-locator-recovery.md) |
| `body/`, `discovery/`, `walletrestore/` | Transaction evidence, replica admission and the wallet journal. `walletrestore/neutrinoadapter` is a nested module. [Handoff reference](docs/wallet-archive-handoff.md) |
| `progressive/`, `rangefilter/`, `recovery/`, `checkpoint/`, `cmd/fermion/`, `cmd/fermion-range/` | Staged basic filters, range unions, the recovery actor and the stage-zero catalog. [Peer architecture](docs/progressive-runtime-architecture.md) · [Range tool](cmd/fermion-range/README.md) |
| `utxoproof/`, `channelroot/` | Native UTXO transition and open-channel registry verifiers. [Proof notes](wiki/proofs.md) |
| `experiments/` | One directory per measured comparison, each with a README and a checked-in receipt. `headerproof`, `chainproof`, `filterproof` and `filterproof/judge` are nested modules. |
| `simulations/` | Transfer models and their calibration inputs. `walletscale` is Python and reproduced byte for byte in CI. |
| `integration/`, `formal/` | Opt-in btcd simnet tests and the Lean, TLA+, P and ProVerif models. [Peer harness](integration/README.md) · [Formal suite](formal/README.md) |
| `rfc/`, `bips/`, `docs/` | Normative drafts, wire profiles, architecture and the handoff. [Documentation index](docs/README.md) |
| `wiki/`, `raw/` | Maintained synthesis and the source catalog with imported fixtures. |

## Commands

The root module needs only the Go version in `go.mod`. It has no cgo, Rust or
FFI dependency, and it should stay that way. Run these before reporting a Go
change.

```sh
gofmt -l $(git ls-files '*.go')
go vet -mod=readonly ./...
go test -mod=readonly ./...
go test -mod=readonly -race ./...
```

The nested modules, opt-in suites and Python models run separately.

```sh
go -C experiments/headerproof test -mod=readonly .
go -C experiments/chainproof test -mod=readonly . ./join ./gpu
go -C experiments/filterproof test -mod=readonly . ./directsha ./hashbench
go -C experiments/filterproof/judge test -mod=readonly .
(cd walletrestore/neutrinoadapter && go test -mod=readonly -race ./...)
BTCD_BINARY=/path/to/btcd go test -tags=integration ./integration -v
formal/check.sh lean   # or tla, p, proverif, after formal/install-tools.sh
python -B -m unittest discover -s simulations/walletscale -p '*test*.py'
python -B -m unittest experiments.privatecompare.test_compare \
  experiments.privatecompare.test_directory_fixture \
  experiments.privatecompare.test_body_fixture
```

The Python scripts write into the tree by default. Pass `--out` or `--output`
with a temporary path and compare, as the wallet-scale workflow does. The
workflows under `.github/workflows` are the reference for what CI checks.
A change that adds a module, a tagged suite or a reproduced result adds its
gate there.

## Evidence

Every number in a document is one of four things, and the sentence says
which.

- **Measured.** A command in this tree produced it on named hardware. The
  receipt is checked in beside the experiment.
- **Published.** A paper, artifact or project page reports it. Cite the
  catalog ID and the table. Keep its database size, record size and hardware
  with it. A published figure holds only at its published shape.
- **Modeled.** A formula in this tree computes it from measured or published
  inputs. A test ties the formula to a receipt at one shape at least.
- **Projected.** A model evaluated at a shape nobody ran. Say so, and name
  the assumption that would change it first.

Verify a private-retrieval backend against the clear answer for the same
table before recording its cost. Count upload, download, one-time downloads,
per-client setup, client state, server bytes read and server time. State what
each party observes. A lower total at a different disclosure is a different
result. [Execution guide](docs/execution.md#verify-the-claim)

Regenerate a receipt with its command. Do not edit one by hand. When a
document quotes a receipt, check the quote against the file. The comparison
README carried a truncated manifest pin until a lint pass regenerated the
fixture, because no gate read it back.

## New experiments

Write new experiments in Go, under `experiments/<name>/`, with tests in the
same package. Keep each backend or primitive in its own small package with a
doc comment that states what it implements, its trust assumption and that it
is a measurement artifact. Implement a published scheme at its published
parameter set and cite it. Do not tune security parameters here.

The Python models remain as oracles for results already published from them.
Port accounting to Go when a Go experiment needs it, and pin the port to the
checked-in output with a known-answer test.
[Go port of the backend comparison](experiments/privatecompare/doc.go)

Prefer the standard library. A new dependency in the root module needs a
reason recorded in the experiment's README. Experiments that need another
toolchain keep it behind a subprocess boundary or a nested module, as the YPIR
and header-proof experiments do.

## Private retrieval

The [retrieval study](wiki/retrieval-families.md) records which families fit
a public archive with cold clients and which do not. Read it before proposing
a backend. In short, the database is public, so only the query is secret.
Searchable encryption, oblivious-PRF tokens, private set intersection and any
ORAM whose client is the wallet do not fit that setting. The candidates are
filters, two-server retrieval with a batch code, stateless single-server
retrieval on a small table, and an enclave as a separate trust tier. Change
that conclusion with a measurement and a catalog entry.
[Experiment](experiments/retrieval/README.md)

## Maintaining the Fermion research wiki

Start with [the wiki index](wiki/index.md) and the [source catalog](raw/sources.md). The design follows [Karpathy's LLM Wiki pattern](https://gist.github.com/karpathy/442a6bf555914893e9891c11519de94f/ac46de1ad27f92b28ac95459c782c07f6b8c964a).

### Ingest

Give each new source a stable ID in the catalog. Record its authors or publisher, version or retrieval date, link, and the specific section supporting the claim. Keep source captures immutable. Add a new revision beside the old one when upstream changes. Preserve provenance and redistribution terms. A paper may be represented by a bibliographic pointer.

Write the finding in the relevant wiki page with the source ID and a link. Distinguish measurements, modeled estimates, proposed protocol rules and open questions. Keep competing measurements with their database sizes, record sizes, setup, hardware and units. Update the index and append a dated entry to the log. Change a normative draft only when there is an explicit design decision.

Record how far each source was checked. A table read in the primary source, an abstract, and a figure repeated by a third party are different grades of evidence. The catalog says which applies when it is not the first.

### Query and lint

Answer from the index, then check primary sources before citing a figure. File durable answers in the topic page and link any changed claim to the affected experiment. During a lint pass look for orphan pages, broken links, contradictions, stale parameters, missing evidence and research claims that have become normative by accident. Record corrections in the log. Offline use begins with the checked-in fixture and notebook.

A lint pass also checks the things that drift silently: `#L` line anchors against the symbol they name, quoted pins and byte totals against their receipts, issue states against the tracker, and "open" or "remains" statements against the handoff. Log dates and receipts use UTC. Entries before 2026-11-27 carry the Pacific day.

Architecture documents distinguish implemented behavior at a pinned revision from proposed protocol behavior. Give each state transition an owner and a failure path. Render every Mermaid diagram and check code identifiers at that revision before publishing a revision.

## Where a result goes

| Result | Home |
| --- | --- |
| What runs today, its evidence and the next step | [Handoff](docs/next.md), rewritten at the end of a wave |
| A protocol rule or wire decision | The owning RFC or profile, with vectors |
| A measurement, comparison or source note | The topic page in the wiki, the [register](wiki/experiments.md) and the [log](wiki/log.md) |
| A new paper, artifact or dataset | [Source catalog](raw/sources.md) |
| A dependency or acceptance change | [Issue plan](docs/issue-plan.md) and the issue |

Wiki pages and READMEs describe and recommend. They carry no MUST or SHALL.
Those words belong to the RFCs and the wire profiles.

## Changes and review

Commit subjects name the area and the outcome, such as
`experiments: compare DuetORAM and SkrrtPIR on a private restore`. The body
says what was verified and how. Reference the issue with `Refs #n`. Keep one
concern per commit and stage named paths.

For Go development, follow [the contribution guide](CONTRIBUTING.md).
