# Formal verification

## Progressive basic filters

The models cover recovery of a single basic filter under RFC 0002. A caller supplies the active branch and expected BIP157 basic-filter hash. The client requests four ordered stages or a standard basic filter. It releases reconstructed or fallback bytes only after they authenticate against that hash. Timeout or invalid staged data can trigger fallback. A newer tip observation or cancellation ends the affected attempt, and replies for obsolete requests have no effect. [RFC 0002](../rfc/0002-filter-flavors.md)

| Tool | Checked property | Run result |
| --- | --- | --- |
| Lean 4.19.0 | Splitting and joining are inverse on natural mapped values and on parts with three bounded digits. Joining the four ordered streams preserves all entries, including duplicates. Projecting an authentic mapped list preserves the prefix of every present value at every stage. | All theorems type-checked. |
| PlusCal 1.11 / TLC 2.19, tools release 1.7.4 | Every match or negative decision in the bounded state graph uses the active branch's complete authenticated filter and consistent watch value. Only bound replies are processed. Pending attempts eventually leave the pending state under weak fairness of honest delivery. | 45,375 states generated, 345 distinct, maximum depth 8, with the full queue exhausted. |
| P 3.0.4 / .NET 8 | The asynchronous client preserves request scope across staged delivery, basic fallback, duplicate and out-of-order replies, replay, reorg, and cancellation. The monitor also checks that a pending attempt finishes in the bounded driver when each request receives a reply or timeout. | 5,000 schedules, seed 20261126, zero bugs, maximum 157 scheduling points observed with a 1,000-step bound. |
| ProVerif 2.05 | Every accepted filter matches an honest anchor event, and each accept corresponds injectively to an attempt start. Reconstructed, direct basic and fallback basic acceptance are all reachable over a public channel. | Both correspondences proved and all three reachability witnesses found. |

## Two-server XOR PIR

Lean proves that XORing both responses recovers every bit of the requested
row when both replicas evaluate their selectors on the same finite table.
It also proves that XOR with the target's unit selector is a bijection.
With a fresh uniform mask drawn independently of the target and prior
lookups, each possible selector seen by the second replica has exactly one
preimage for every target at the same public table and metadata. The first replica
sees the uniform mask directly. The privacy claim assumes each observer has
access to only one share per lookup.
XORing the two selectors exposes the unit selector and its target.
[Lean PIR proof](lean/XorPIR.lean)

The proof models rows and selectors as finite bit vectors. The Go reference
implements the same XOR operations on packed bytes. Its tests cover byte
layout and request binding. Randomness quality, replica independence, wire
validation, timing and lookup metadata are outside the Lean model. The archive
verifies reconstructed history rows separately.
[Go XOR reference](../pir/xor/) · [Archive profile](../archive/README.md)

## Run the checks

On Linux x86-64, use Java 21, the .NET 8 SDK, an OCaml native compiler, a C compiler, Bash, curl, GNU tar, and zstd. The local run used OpenJDK 21, .NET SDK 8.0.414, and OCaml 5.3.0. The installer checks the downloaded Lean, TLA+, and ProVerif release artifacts against pinned SHA-256 hashes. P is pinned through the .NET tool package.

```sh
tools=$(mktemp -d)
formal/install-tools.sh all "$tools"
export PATH="$tools/bin:$PATH"
export TLA2TOOLS_JAR="$tools/tla2tools.jar"
formal/check.sh
```

For individual tools, pass `lean`, `tla`, `p`, or `proverif` to the check script. The installer accepts the same tool names followed by the installation directory. An existing Lean installation managed by elan can use [the toolchain file](lean/lean-toolchain).

## Scope and checks against regressions

- The Lean proof models radix-16 arithmetic and list position. The Go stage vector checks Golomb–Rice encoding, nibble packing and duplicate mapped values at the byte level. [Lean proof](lean/Progressive.lean) · [Go stage vector](../progressive/codec_test.go)
- The PlusCal model allows at most two attempts and two tip changes between two branches. The branches carry one mapped value apiece and share a coarse prefix. Three possible watch values exercise matches and both coarse and refined negatives. The adversary can submit mismatched branches, epochs, attempts, stages and payloads, including replays. A timeout is an abstract caller event. The recovery decision and its use by the watcher are one model step. The check translates the PlusCal source in a temporary directory before running TLC. [PlusCal model](tla/Progressive.tla)
- The P model processes caller and peer events through separate machines. The driver supplies up to three start events and two newer tip observations. The peer emits a completion or timeout for every request and can also enqueue replays, forged stage labels and duplicates. Each schedule is a bounded exploration of that actor model. [P model](p/Progressive.p)
- The ProVerif model treats the filter commitment as a collision-free symbolic constructor. The anchor is set by a trusted source, with filter parts, filter bytes, and commitments public. Public attempt labels abstract response correlation using the callback's request context. The event correspondence concerns content authentication at accept and one accept per modeled attempt. Mailbox timing, branch transitions, and transport failures are covered by the state models. Privacy and wire interoperability are outside the symbolic claims. [ProVerif model](proverif/progressive.pv)
- The Go recovery tests exercise these transition scenarios through the implemented actor. In Go, the caller selects the watch set and checks that the recovered effect still belongs to its current tip when applying it. Header-chain validation and acquisition of the expected hash also belong to the caller. The properties above apply to the checked model and proof definitions, while the Go tests exercise concrete behavior and encodings. [Recovery tests](../recovery/recovery_test.go) · [Request-binding properties](../recovery/property_test.go) · [Mailbox simulation](../recovery/simulation_test.go)

The check script requires counterexamples when TLC is allowed to act on a coarse negative, process an out-of-context reply, or omit fair honest delivery. It also requires ProVerif to refute the anchor correspondence when the reconstructed filter can be accepted without checking its commitment. The script applies these changes only to temporary copies or model configurations.
