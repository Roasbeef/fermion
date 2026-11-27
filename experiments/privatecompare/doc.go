// Package privatecompare prices a bounded private wallet restore under
// SkrrtPIR and DuetORAM. It is a Go port of the accounting in skrrt.py,
// duet.py and compare.py and reproduces every number those modules write to
// comparison.json from the pinned restore geometry.
//
// The wallet generator, the directory and body fixtures, the P2P control
// figures and the native DuetORAM runs remain in Python. Compare therefore
// takes the geometry the Python wallet simulation produced as an explicit
// input and does not recompute it.
//
// All quantities are exact int64 row, batch and byte counts, except for the
// published SkrrtPIR answer times, which are float64 sums evaluated in the
// same order as the Python model. Inputs are checked for their domain. The
// model does not guard against int64 overflow for parameters far beyond the
// pinned workload.
package privatecompare
