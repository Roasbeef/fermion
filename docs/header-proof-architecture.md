# Header proof architecture

This page describes how Fermion proves Bitcoin's header chain in one receipt.
It covers the code in `experiments/chainproof` at the commit that last
changed this page. Everything outside
[Proposed extensions](#proposed-extensions) is implemented there. No RFC adopts the
receipt or its journal, and no wallet uses it yet. Measurements are in the
[experiment README](../experiments/chainproof/README.md). The
[proof wave brief](proof-wave.md) has the plan.

## Components and ownership

```mermaid
flowchart LR
    H["Header files<br/>untrusted"] --> N["Native rules<br/>chainproof"]
    N -->|"expected journals<br/>and starting states"| P["Prover<br/>provechain"]
    P --> S["Step guest<br/>up to one epoch"]
    P --> J["Join guest<br/>two receipts"]
    S -->|"step receipt"| V["Verifier"]
    J -->|"join receipt"| V
    C["Client pins<br/>image IDs and genesis"] --> V
    V --> E["Ending state<br/>tip, chainwork, header root"]
```

| Part | Owns | Does not own |
| --- | --- | --- |
| [`chainproof`](../experiments/chainproof/state.go) | Header rules, the state and its encoding, step journals, and the header commitment | Proving, receipts, and choosing the best chain |
| [`stepguest`](../experiments/chainproof/stepguest/main.go) | Running the rules on up to 2,016 headers and, in a later step, verifying the step before it | The starting state of a first step, which is a witness |
| [`join`](../experiments/chainproof/join/join.go) and [`joinguest`](../experiments/chainproof/joinguest/main.go) | Joining two adjacent journals and verifying a receipt for each | Header rules. Each child's receipt already proves them |
| [`provechain`](../experiments/chainproof/provechain/main.go) | The plan, native checks, resuming, worker shares and the proof log | What a client trusts |
| Client | The pinned image IDs and genesis state, its clock, recent headers, and the choice of tip | Anything a prover reports about itself |

The native rules and both guests share the same Go source. Build tags choose
the SHA-256 implementation. The prover computes every journal natively first,
and it stops if a guest commits a different one. A disagreement between the
builds therefore stops the run before a receipt is used.

## Two ways to cover the chain

Both ways use the same step guest, so they have the same step image ID.

**In order.** The first step starts at genesis. Each later step verifies the
receipt before it and continues from the state that receipt ends at. It takes
no other starting state, so the two cannot differ. The last receipt covers the
whole chain. Each step needs the finished receipt before it, so more GPUs do
not shorten this path.

**As a tree.** The native run gives the state before every epoch, so each
epoch can be proved on its own as a first step. Joins then combine neighbors
until one receipt covers the chain. Work on one level does not depend on other
work on that level, so workers can share it.

```mermaid
flowchart BT
    E1["Epoch 1"] --> A["Join 1–2"]
    E2["Epoch 2"] --> A
    E3["Epoch 3"] --> B["Join 3–4"]
    E4["Epoch 4"] --> B
    A --> R["Join 1–4"]
    B --> R
    E5["Epoch 5<br/>no partner, so it<br/>moves up unchanged"] --> T["Root"]
    R --> T
```

The shape does not change the root's journal. The tests compare three shapes
with one step over the same headers.

A receipt from the in-order path can also be joined, because a step journal
has the same form either way. It starts at genesis and covers every epoch up
to its own, so it can only be the leftmost child in a tree that starts at
genesis. Joining it to the epochs after it extends a chain that was proved in
order. `provechain` does not do this yet.

## Journals and what they bind

| Field | Step journal, `BTCMAIN3` | Join journal, `BTCJOIN1` |
| --- | --- | --- |
| Images | The step guest's ID | The step guest's ID and the join guest's ID |
| Start | SHA-256 of the first encoded state | The left child's start |
| End | The encoded ending state | The right child's ending state |

A guest cannot contain its own image ID, because the ID is a hash of the
guest. The IDs are inputs, and each journal carries them.

1. **Each child names the same images.** A later step requires its
   predecessor to name the image it verifies the receipt against. A join
   requires a step child to name the step image, and a join child to name
   both images.
2. **The child's tag picks the image to verify.** A prover has no separate
   type field to set wrongly. The guest verifies the same bytes it parsed.
3. **Children meet exactly.** A join requires the digest of the left child's
   ending state to equal the right child's start. The digest covers the tip,
   height, chainwork, target, timestamps and the header commitment.
4. **The client pins the rest.** It verifies the last receipt against its
   pinned image. It requires the journal to name the pinned images and the
   pinned start. Without the image check, a different guest could have run
   an earlier step. Without the start check, a chain could begin anywhere.

By induction, each receipt under the final one came from a pinned guest. The
headers from the pinned start to the end therefore pass the rules. This
assumes that the proof system and SHA-256 are sound, and that the pinned
image IDs match the reviewed guest source.

## Verifying a receipt

```mermaid
sequenceDiagram
    participant C as Client
    participant L as Verifier library
    participant P as Peers
    C->>L: Receipt and pinned final image ID
    L-->>C: Journal, or failure
    C->>C: Require the pinned image IDs and genesis digest
    C->>C: Decode the ending state
    C->>C: Compare the largest timestamp with its own clock
    C->>P: Ask for headers after the proved tip
    P-->>C: Headers
    C->>C: Apply the rules and compare total work across peers
```

`provechain -verify` implements the steps up to the ending state. For a
receipt of the whole chain, it then compares that state with the native run
in `chain.json`. For any tree, it requires the journal to equal the one the
native run gives. A tree of part of the chain also needs its
`-first-epoch` and `-epochs`. The later steps are a client's job and
nothing here implements them. The receipt proves that a
chain is valid. It does not prove that no chain has more work.

## Running and failing

| Situation | Who handles it | Result |
| --- | --- | --- |
| The header files are wrong | `provechain` compares their hash with `chain.json`, then checks every header natively | It stops before proving |
| A guest binary has another image ID | `provechain` computes the ID and compares it with the one given | It stops before proving |
| Development mode is on | Each command checks `RISC0_DEV_MODE` | It refuses to make or accept a receipt |
| The in-order run is killed | It writes each receipt and syncs it to disk, then logs the step | A new run verifies the last logged receipt and continues. It removes a torn last line |
| The last receipt is changed | The resumed run compares it with the hash in the log | It stops |
| A tree worker is stopped | Finished nodes are files. A new run verifies each one in its share and skips it | It continues |
| A tree worker never finishes | Workers that need its receipt wait up to an hour | They time out. Whatever starts the workers has to stop the rest sooner |
| A step or join has no matching receipt for a child | The executor cannot resolve the assumption | Execution fails before proving |
| A GPU runs out of memory | The host library reports the failure | That worker stops. No receipt is written for that node |

Workers share only an output directory. They can share one GPU if its memory
allows, or each have their own. Each worker proves the nodes whose index on a
level, modulo the number of workers, is its own number.

## Proposed extensions

None of these is implemented.

- **Prove the whole chain as a tree.** Only trees of up to eight epochs have
  been proved. The in-order path has proved the whole chain.
- **Keep a tree up to date.** The current tree covers a fixed range. Extending
  its root as blocks arrive needs a rule for when to join new epochs.
- **Split epochs.** A shorter run of headers would let more GPUs work at once,
  at the price of more joins.
- **Prepare GPUs ahead of time.** Each test pod built the host library for its
  own GPU, which took 5 to 22 minutes. A prepared image would remove that
  time, which limits how quickly many GPUs can finish.
- **Share the joins better.** Workers take nodes by their index on a level.
  A level with fewer joins than workers leaves some of them idle. No run
  has used more than one GPU.
- **Prove filters the same way.** If a state covers each filter commitment,
  blocks could be proved on their own and joined. This needs the state before
  each block to be computed natively. A [guest](../experiments/filterproof/guest/main.go)
  checks one block's filter, and [three blocks](../experiments/filterproof/README.md#proofs-of-filter-a)
  were proved with it. Each receipt trusts its block hash. None is joined to
  another or tied to a header state.
  [Filters that are cheaper to prove](proof-wave.md#future-extension-filters-that-are-cheaper-to-prove)
- **Use another prover for Bitcoin's hashing.** The joining guest would have
  to verify that prover's proofs. The cost and security of that are unknown.
  [Provers built for hashing](proof-wave.md#provers-built-for-hashing)
- **Tell a panic from a rejection.** Both exit with status 1 today. A separate
  status changes the image ID, so it waits for the next guest change.

## Source anchors

| Claim | Code |
| --- | --- |
| Header rules | `State.Extend` in [`state.go`](../experiments/chainproof/state.go) |
| A step's starting state and images | `CheckFirst`, `CheckNext` and `VerifyStepJournal` in [`state.go`](../experiments/chainproof/state.go) |
| A join's images and boundary | `Check` and `Verify` in [`join/join.go`](../experiments/chainproof/join/join.go) |
| Receipts verified inside the guests | `zkvm.Verify` in [`stepguest/main.go`](../experiments/chainproof/stepguest/main.go) and [`joinguest/main.go`](../experiments/chainproof/joinguest/main.go) |
| Resuming in order | `resume` and `writeFile` in [`provechain/main.go`](../experiments/chainproof/provechain/main.go) |
| Tree planning and workers | `planTree` and `proveTree` in [`provechain/tree.go`](../experiments/chainproof/provechain/tree.go) |
