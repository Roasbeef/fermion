# Working on Fermion

Read the repository instructions before planning or editing. They identify the
current handoff, the execution guide and the protocol and research documents
relevant to each change. They are the source of truth for every agent.
[AGENTS.md](AGENTS.md)

@AGENTS.md

## Claude Code notes

These points are specific to working here through Claude Code. They add to the
repository instructions and never override them.

### First ten minutes

1. Read [the handoff](docs/next.md) and the README of the package or
   experiment you will touch.
2. Run `go test -mod=readonly ./...` once to confirm the baseline before
   editing. It takes a few seconds after the modules download.
3. Check the open decision in [the register](wiki/experiments.md) that your
   change affects. If the work is about private retrieval, read
   [the retrieval study](wiki/retrieval-families.md) first.

### Before reporting a change

```sh
gofmt -l $(git ls-files '*.go')
go vet -mod=readonly ./...
go test -mod=readonly ./...
```

Add `-race` for actor, worker or shared-state changes. Run the nested modules
and the Python gates in [AGENTS.md](AGENTS.md#commands) when you touched their
inputs. Report what you ran, what you did not run and why.

### Working habits that fit this repository

- **State the evidence grade.** Say measured, published, modeled or projected
  for each number you write, in chat and in documents.
- **Reproduce before quoting.** Rerun the command behind a figure, or read the
  receipt, before repeating the figure in another document.
- **Delegate reading, verify findings.** A subagent is useful for a lint pass
  across the documents or a literature check. Its report is a list of leads.
  Confirm each one against the file, the receipt or the primary source before
  you edit. Record in the catalog how far a source was checked.
- **Keep generated output out of the tree.** Write scratch output to a
  temporary directory and compare it with the checked-in file. Commit a new
  receipt only when the experiment's README names the command that made it.
- **Leave normative drafts alone unless asked.** A measurement updates the
  wiki and the handoff. An RFC changes on an explicit design decision.
- **Long runs go in the background.** The retrieval experiment's hint
  computation and the wallet-scale sweep take minutes. Start them, keep
  working, and read the receipt when they finish.

### Limits of a cloud session

The session can reach `roasbeef/fermion` only. The pinned btcd and Neutrino
forks, the upstream PIR artifacts and the formal tools are not available
unless the environment provides them. The simnet suite, the YPIR and DuetORAM
native runs, the zkVM prover and the formal checks therefore stay unrun in
most sessions. Say so in the report instead of inferring their result.

Counting guest cycles is the exception. On 2026-11-27 a cloud session built
a Go guest and ran it in the RISC Zero executor from public release
archives, with no prover and no Git LFS. The commands are in
[the proof wave brief](docs/proof-wave.md#toolchain). Proving belongs on a
machine with a GPU.
