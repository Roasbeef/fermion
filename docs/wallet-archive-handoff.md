# Wallet archive handoff reference

The [walletrestore package](../walletrestore/) verifies archive evidence
before committing wallet history. Its [Neutrino adapter](../walletrestore/neutrinoadapter/)
starts the public rescan actor at the journal's last covered block.
The actor scans from that block's successor.

## Archive discovery and commit

The wallet supplies an independently pinned manifest and its receive and
change address derivation. Discovery verifies each exact script against
the manifest. A used script requires its authenticated directory entry
and every committed page. An unused script requires authenticated
adjacent bounds or the canonical empty archive. A missing page does not
count as unused. A used index resets the branch's consecutive-unused
counter. Each branch ends after its own gap, with a separate upper bound
that makes failure explicit if discovery cannot complete. A reused script
gets one complete history, and a script shared by derived addresses is
applied once. The trailing unused addresses are included in the watch set.

The journal records the root, stop height and hash, event history, and
watch set together. The scope must begin immediately after the journal's
base block. The base and stop hashes are checked against active headers
before publication, along with the network genesis. An identical archive
reply is idempotent. The journal writes to a temporary file in the same
directory, syncs it, renames it over the old version, then syncs the
directory. The reference uses a local POSIX filesystem and assumes one
wallet writer for a path. The caller should stop the adapter before
rewinding or replacing its watches.

## Following Neutrino

The adapter builds an explicit start stamp and matching active header
and passes them directly to Neutrino's public `rescan.NewRescanActor`.
The initial watch set includes derived addresses and unspent outputs
from archive history. Rescan callbacks carry the active block header
and relevant transactions with their original block positions. The
wallet checks height, hash and predecessor before committing each
block's events, including an empty block. A duplicate current block
callback has no additional effect.

A disconnect ends the actor run. The wallet calls `Rewind` with a
common-ancestor stamp it obtained independently. A fork above the
snapshot discards the affected scan blocks. A fork through the snapshot
removes the entire archive frame and returns to the preceding covered
checkpoint, because a proof for the old complete archive does not
authenticate a new partial interval. Recheck the persisted start when
resuming. If a reorg occurs during publication, the next scan or
reconciliation rejects the orphaned cursor before continuing.

The adapter takes an authenticated chain view through Neutrino's
`rescan.ChainSource` interface. The fixture provides that source with
synthetic blocks and BIP158 filters, and uses the real actor to reach the
tip. A live wallet supplies its descriptor, chain source and database
integration. This reference journal rewrites its history file per commit.
It assumes the birthday checkpoint predates the wallet's activity and
keeps the watch set fixed after discovery. Extending the gap after
post-snapshot activity and reconciling concurrent chain notifications
with an existing wallet database remain integration work.

## Reproduce

Run the suite in the nested module, which isolates Neutrino's storage
dependencies and its pinned migration fork from the root module.

```sh
cd walletrestore/neutrinoadapter
go test -mod=readonly -race ./...
```

The fixture extracts two competing archives from full blocks, retrieves
proof rows through two in-process XOR replicas, and verifies them at the
wallet boundary. It exercises 24 payments to one script in a block, an
empty change branch, withheld pages, an interrupted atomic replacement,
reopening, duplicate archive delivery, spending an archive output after
handoff, an empty scan height, and a reorg crossing the archive stop.
Both resulting histories and the replacement cursor are checked against
an independent pass over the full blocks. The fixture's row selection
implements the neutral evidence interface locally. It does not run the
command's private transport, claim a fixed traffic budget or connect to
live Neutrino peers.
