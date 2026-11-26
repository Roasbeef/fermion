# Working on Fermion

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

Record verified state and the next executable step in the handoff at the
end of a wave. Put durable protocol decisions in the RFC and measured
findings in the research wiki with their evidence. Update the issue and
issue plan when a result changes the diagnosis or a dependency.

## Maintaining the Fermion research wiki

Start with [the wiki index](wiki/index.md) and the [source catalog](raw/sources.md). The design follows [Karpathy's LLM Wiki pattern](https://gist.github.com/karpathy/442a6bf555914893e9891c11519de94f/ac46de1ad27f92b28ac95459c782c07f6b8c964a).

### Ingest

Give each new source a stable ID in the catalog. Record its authors or publisher, version or retrieval date, link, and the specific section supporting the claim. Keep source captures immutable. Add a new revision beside the old one when upstream changes. Preserve provenance and redistribution terms. A paper may be represented by a bibliographic pointer.

Write the finding in the relevant wiki page with the source ID and a link. Distinguish measurements, modeled estimates, proposed protocol rules and open questions. Keep competing measurements with their database sizes, record sizes, setup, hardware and units. Update the index and append a dated entry to the log. Change a normative draft only when there is an explicit design decision.

### Query and lint

Answer from the index, then check primary sources before citing a figure. File durable answers in the topic page and link any changed claim to the affected experiment. During a lint pass look for orphan pages, broken links, contradictions, stale parameters, missing evidence and research claims that have become normative by accident. Record corrections in the log. Offline use begins with the checked-in fixture and notebook.

Architecture documents distinguish implemented behavior at a pinned revision from proposed protocol behavior. Give each state transition an owner and a failure path. Render every Mermaid diagram and check code identifiers at that revision before publishing a revision.

For Go development, follow [the contribution guide](CONTRIBUTING.md).
