// Package recovery retrieves a basic compact filter through successive stages
// or the standard BIP157 transport. The caller supplies the expected filter
// hash from its independently validated BIP157 filter-header chain.
//
// A recovery attempt belongs to one block on one observed tip. A caller
// resolves the block on its active chain before starting the attempt, supplies
// monotonically increasing tip epochs, and applies results to the wallet only
// while the recorded tip remains current. Reusing the same tip hash after a
// reorg still requires a new epoch.
//
// The transitions perform only bounded decoding and verification. The caller
// dispatches network requests, maps responses and timeouts to the outstanding
// request, and cancels network work when an attempt is invalidated. The wire
// protocol does not contain the local Request token. A transport must retain
// the original token when demultiplexing responses, including late replies.
// Grouped wire responses can be demultiplexed into separate block attempts.
//
// Recovery emits filter bytes only after verifying the full canonical basic
// filter. Wallet matching stays at the caller, which can use the bytes with
// its current watch set.
package recovery
