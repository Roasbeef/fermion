package main

import (
	"crypto/rand"
	"time"

	"github.com/roasbeef/fermion/experiments/retrieval/dpf"
)

// expandSecondsPerRow times DPF key expansion for a table of the given
// size on one core and returns the best of three runs per row.
func expandSecondsPerRow(rows uint32) float64 {
	keys, err := dpf.Gen(rand.Reader, rows, rows/3)
	if err != nil {
		return 0
	}

	best := 0.0
	for range 3 {
		start := time.Now()
		if _, err := keys[0].Selector(); err != nil {
			return 0
		}
		elapsed := time.Since(start).Seconds()
		if best == 0 || elapsed < best {
			best = elapsed
		}
	}

	return best / float64(rows)
}

// scanBytesPerSecond times one authenticated answer over the table with
// a pseudorandom selector.
func scanBytesPerSecond(idx *index) float64 {
	keys, err := dpf.Gen(rand.Reader, idx.slots, idx.slots/3)
	if err != nil {
		return 0
	}
	selector, err := keys[0].Selector()
	if err != nil {
		return 0
	}

	start := time.Now()
	if _, err := idx.table.Answer(selector); err != nil {
		return 0
	}

	return float64(idx.table.ScanBytes()) / time.Since(start).Seconds()
}
