# Execution

The current handoff names the next work and the evidence already available. The issue plan records the dependencies between slices. Use both before changing a protocol boundary or producing a new benchmark. [Handoff](next.md) · [Issue plan](issue-plan.md)

## Plan and assign a wave

Start from a pinned source revision and a specific claim. Read the issue against the code, the applicable RFC and the evidence it cites. If the diagnosis is uncertain, reproduce it or run a read-only investigation first. Record a corrected diagnosis on the issue with the command, revision and result that changed it.

The person coordinating a wave owns sequencing, integration and the final claim about what passed. Give each parallel slice a distinct file set or worktree and a named owner. Keep shared interfaces and generated artifacts with one owner. If two slices need to change the same contract, agree on the contract and its vectors first, then assign its implementation before opening the callers.

A brief includes the following.

- Issue, base revision, required reading and the specific behavior under change.
- Owned paths, shared dependencies and the point at which another slice can start.
- Settled decisions and the reasons behind them, with unresolved choices tied to their issue.
- A runnable acceptance check and a failure case that exercises the claim.
- A receipt listing changed paths, commands, exit status and limitations.

Check for conflicts and unblock dependencies while a slice runs. A completion report tells the coordinator what to verify. Integration requires checking the candidate and its interaction with adjacent slices.

## Verify the claim

Verify the exact candidate you plan to land, in a clean worktree or a hosted run on its commit when possible. Read the log and the exit status of the gate itself. If output is piped through `tee`, use `pipefail` or report the test process status directly. Report prerequisites, skipped checks, seeds, time bounds and reruns. When a failure looks inherited or environmental, run the same command on the base revision and record both outcomes.

| Changed surface | Evidence |
| --- | --- |
| Go implementation | Format changed files and run targeted tests, then run `go test -mod=readonly ./...` and `go vet -mod=readonly ./...` against the integrated candidate. Run the race suite for actor, worker or shared-state changes. [Go conventions](../CONTRIBUTING.md) |
| Archive layout or verifier | Check deterministic root and byte vectors, complete receives and spends, authenticated absence, pagination, tampering and manifest or branch substitution. Include an omission case for any verifier that claims completeness. [Private history RFC](../rfc/0001-private-history.md) |
| PIR suite or cost model | Compare the backend's result to the reference row for the same manifest and fixture. Record cold setup, online transfer in both directions, follow-up reads, server cost, record and database size, and what the observer learns. Pin fixture, parameters, hardware, command and seed. [Private retrieval research](../wiki/private-retrieval.md) |
| Protocol or state model | Run the affected model with the pinned tools and report what it proves or searches, its bounds, and its assumptions. Exercise an invalid transition, bad proof or deliberately broken invariant when the claim depends on rejection. Run the corresponding Go tests for concrete behavior. [Formal suite](../formal/README.md) |
| Filter or peer comparison | Reuse the same fixture, watch sets and branch coverage across baselines. Check exact bytes and the cost of any fallback or extra authentication, then label simulation and live peer receipts by their actual execution. [Peer harness](../integration/README.md) · [Progressive simulation](../simulations/progressive/README.md) |
| Architecture or RFC | Check links, named code symbols at the cited revision, state ownership and failure paths. Render every changed Mermaid diagram. Record protocol decisions in the applicable RFC and update affected vectors. [Archive architecture](archive-protocol-architecture.md) |

For measurements, preserve the command and the minimum fixture required to rerun it. Keep a known-answer case and a case the proposed fix should reject. With a performance claim, compare equivalent work and make the metric sensitive to the change. A lower transfer total with a different watch set or weaker authentication establishes a different result. [Benchmark register](../wiki/experiments.md)

## Land and hand off

Review the diff against the issue and against the precise source revision used for validation. Stage named paths in a shared worktree. Keep changes atomic by concern and link the issue with the relevant test or run receipt. When a hosted gate is blocked or fails, record its state and the exact local evidence available. Add any newly discovered dependency or open decision to the issue that owns it before claiming the slice complete.

Rewrite the active sections of [the handoff](next.md) at the end of the wave. Record the resulting revision or PR, the completed gates and their limits, decisions that affect the next slice, and the next executable step. Keep durable protocol decisions in the RFC, research conclusions in the wiki, and dependency or acceptance changes in the issue plan. The handoff should let a new contributor resume without reconstructing prior chat or reading every merged PR.

The workflow borrows disjoint ownership, independent verification and the rewritten handoff from Loom. [Loom execution model at d6e3551](https://github.com/Roasbeef/loom/blob/d6e3551a1c440cde8a3de5877fbf12badb84065b/docs/execution.md)
