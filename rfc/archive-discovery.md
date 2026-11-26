# Archive discovery and snapshot rollover

This draft specifies admission for the version 1 fixed-row archive and the
two-server XOR profile. The [private history RFC](0001-private-history.md)
defines what authenticated coverage allows a wallet to accept. The
[discovery package](../discovery/) implements the decision over typed inputs.

## Snapshot identifiers and coverage

The snapshot ID is the 32-byte manifest root. The manifest commits the
archive version and row format, genesis hash, inclusive start and stop
heights, terminal block hash, predecessor state and ordered-header
commitments, row counts and row root. A different branch, predecessor state
or interval produces a different ID. A request names an exact scope. The
wallet determines the necessary confirmations before admitting that scope.

Under the **Pinned Manifest** policy, the wallet acquires each scope's
root independently of discovery and replica traffic. For example, it
can verify a manifest pin signed by a wallet-configured release authority,
or compute a root from its own complete projection of the relevant blocks
and predecessor state. With the release pin, the release authority is
trusted for construction and completeness. Headers establish the active
chain and the wallet supplies only eligible scopes in its active-root map.
Row proofs establish coverage relative to the pinned projection. Replica
agreement carries no authority for the pin. A reorg removes orphaned
scopes from the active map even if their roots remain in a cache.

## Metadata and negotiation

The wallet chooses the required suite before inspecting endpoints. Each
advertisement supplies the fields below. The wallet stamps its receipt time
and binds it to the transport-authenticated endpoint identity. Transport
framing, enumeration and release-pin distribution are deployment choices.

| Field | Version 1 rule |
| --- | --- |
| Metadata version | `1` |
| Suite | `1`, two-server XOR over archive rows and their proof siblings |
| Manifest | Passes version, scope and row bounds checks under the independent pin |
| Snapshot ID | The pinned manifest root for the exact requested scope |
| Table ID | SHA-256 of the ASCII string `fermion-pir/rows-and-proofs/v1` |
| Dimensions | Committed row count and width of `archive.RowSize + 32 * manifest.ProofDepth()` |
| Freshness | Receipt time at or before the current wallet time. The receipt plus the wallet's maximum age must cover the requested session |
| Retention | Both endpoints promise availability until at least the requested exclusive deadline |

Unknown versions, unsupported suites, invalid dimensions and empty XOR tables
are ineligible. A future single-server profile needs distinct suite and
table identifiers. The wallet must explicitly authorize its use.

Admission takes at most 32 observations. Within one request, repeated
observations for the same canonical endpoint and scope make that endpoint
ineligible. The wallet assembles a new batch on refresh. Endpoint and authority
labels use up to 128 printable non-whitespace ASCII bytes. The wallet assesses
up to eight additional control domains per endpoint. A decoder must apply
its input bounds before constructing typed observations. Admission validates
dimensions before using them to size any PIR buffers.

## Replica independence

The wallet provisions a control policy tied to authenticated canonical
endpoint identities, with aliases resolving to one identity. It maps each
endpoint to its operator and any additional parties with access to its
plaintext query shares. These may include a common parent, infrastructure
administrators, relays that terminate encryption and shared query logging
or support services. A public archive mirror that only copies published
data does not observe shares.

Two operators can form a pair when the assessed sets of share observers are
disjoint and the wallet assumes both parties will keep their shares separate.
Different hostnames, TLS certificates, IP ranges or companies can still have
shared access. The same operator cannot fill both slots. Unassessed endpoints
are ineligible. Operator and control-domain identities share one namespace so
an operator at one endpoint cannot also act as an auxiliary share observer
at the other. Combining both XOR shares reveals the selected row.

## Rollover, expiry and fallback

An operator can advertise old and new snapshots during a retention overlap.
New work uses the pinned snapshot for the exact requested scope and requires
two fresh and independent endpoints with identical table domains and enough
remaining retention. Selection follows wallet-supplied observation order.
Two endpoints serving different snapshots cannot form a pair.

An in-flight old session can finish until its exclusive deadline while its
scope and pin remain active, its freshness remains acceptable and its
control assessments remain unchanged. Bind each request to the original
lease. Recheck the lease before sending work or consuming results and
authenticate recovered rows and proofs as prescribed by the archive RFC.
Updated advertisements cannot extend an admitted lease. A retention
deadline is a service promise and an endpoint can still fail early.

Discard work for an orphaned or expired lease or for a changed control
assessment. Transport errors, early removal or failed proofs end that
attempt. The wallet can retry with an eligible pair for the same scope
after excluding failed endpoints or pairs. Generate fresh XOR query shares
and a correlation token on each attempt. Incomplete or failed archive
reads confer no coverage. When no suitable pair is available, use
authenticated wallet filter and block scanning for the uncovered interval
on the current chain. The wallet rolls back any already applied orphaned
history to the common ancestor and remains responsible for the durable scan
cursor. The reference returns these admission and scan decisions to the
caller. A transport and wallet integration can execute them.

## Observable metadata

A replica sees the selected snapshot, table and suite parameters. This
profile uses one table for the whole snapshot. Public shard selection in a
future profile reveals the requested partition and can narrow the possible
scripts, heights or locators. A profile needs a key-independent schedule
or private shard selection to hide that choice.

Replicas can count requests, misses observable through follow-up behavior,
failures and retries. A public fixed search and page budget with dummy
rounds can hide hit and history-length distinctions within that budget.
Timing, session identity, correlation tokens, overflow, pacing changes and
fallback can expose activity even with fixed counts. Traffic observers can
correlate connections by timing and size. A clear transaction-body fetch
can reveal the selected transaction. Count all directory, page, proof and
body traffic including padding, retries and cold setup when comparing
profiles. [Private retrieval research](../wiki/private-retrieval.md)

Run `go test -mod=readonly ./discovery` for the admission, shared control,
root and branch mismatch, malformed metadata, retention, rollover, reorg
and fallback fixtures.
