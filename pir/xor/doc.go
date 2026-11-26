// Package xor implements reference two-server XOR-selector private
// information retrieval over an immutable table of equal-size rows.
//
// The client chooses a uniformly random bit vector r and sends r to one
// replica and r XOR e_i to the other, where e_i selects row i. Each replica
// XORs the rows named by its selector. XORing both answers yields row i.
// Each replica's selector is uniform for every i. Privacy requires separate,
// noncolluding operators with access to at most one share per lookup. Pooling
// the shares reveals the requested row. The public domain, request sizes,
// timing, lookup count, and network origin remain visible to the transport.
//
// Replicas serve identical rows for a caller-accepted snapshot and table.
// Request binding checks the public domain and correlates each response with
// its request. The caller verifies the reconstructed row against an
// independently accepted commitment before applying it. A replica can
// withhold or corrupt its answer.
//
// Each query costs ceil(rowCount/8) bytes of selector upload to each replica,
// before framing. Each replica scans the entire table per request. This
// implementation is for protocol experiments with small replicated images.
package xor
