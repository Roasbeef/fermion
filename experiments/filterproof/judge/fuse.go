package main

import (
	"fmt"
	"math/rand/v2"
	"sync/atomic"

	"github.com/roasbeef/fermion/filterproof"
)

const (
	// Each table is tested with this many random scripts. At the
	// design's rate of 2^-20, about 256 of them match.
	probeChunks = 256
	chunkProbes = 1 << 20

	// slotSize is the size of a fuse filter's slot in bits.
	slotSize = 20
)

// matchRow is how many random scripts match one fuse filter. Each filter
// passes the check.
type matchRow struct {
	Block, Filter string
	Table         string
	Elements      int
	Targets       int
	Probes        int
	Matches       int
}

// aimRow is how many chosen scripts a prover made match in a filter that
// passes the check, beyond the elements. The search tries sizes by halving
// and does not prove that a larger one would fail.
type aimRow struct {
	Block, Filter string
	Elements      int
	Slots         int
	Targets       int
}

// measureFuse tests filters of the median block, and then aims filters of
// each sample block.
func measureFuse(data string, samples []sampleBlock, seed uint64) (
	[]matchRow, []aimRow, error,
) {

	var matches []matchRow
	var aims []aimRow
	for _, s := range samples {
		raw, err := strippedBlock(data, s.Height)
		if err != nil {
			return nil, nil, err
		}
		b, ok := filterproof.ParseBlock(raw)
		if !ok {
			return nil, nil, fmt.Errorf("%w: block %d", errMismatch, s.Height)
		}
		for f := created; f < numFilters; f++ {
			elements := b.Elements(candidates[f])
			aim, fuse, err := aimFuse(&b.Hash, elements, seed)
			if err != nil {
				return nil, nil, err
			}
			aim.Block, aim.Filter = s.Name, filterNames[f]
			aims = append(aims, aim)
			if s.Name != "median" || (f != created && f != outpoints) {
				continue
			}
			rows, err := matchRates(&b.Hash, elements, fuse, aim.Targets, seed)
			if err != nil {
				return nil, nil, err
			}
			for _, row := range rows {
				row.Block, row.Filter = s.Name, filterNames[f]
				matches = append(matches, row)
			}
		}
	}

	return matches, aims, nil
}

// aimFuse finds how many random targets a prover can add.
func aimFuse(hash *[32]byte, elements [][]byte, seed uint64) (
	aimRow, *filterproof.Fuse, error,
) {

	honest, ok := filterproof.BuildFuse(hash, elements)
	if !ok {
		return aimRow{}, nil, fmt.Errorf("%w: no fuse filter", errMismatch)
	}
	slots := len(honest.Table) * 8 / slotSize
	// No filter has more matched elements than slots, because each one
	// sets a slot of its own.
	targets := randomScripts(rand.New(rand.NewPCG(seed, 1)), slots-honest.N+1)
	best, low, high := honest, 0, len(targets)
	for low+1 < high {
		mid := (low + high) / 2
		f, ok := filterproof.Adversary{
			Targets: targets[:mid],
		}.BuildFuse(hash, elements)
		if !ok {
			high = mid
			continue
		}
		if !filterproof.CheckFuse(hash, elements, f) ||
			len(f.Table) != len(honest.Table) || f.N != honest.N {

			return aimRow{}, nil, fmt.Errorf(
				"%w: an aimed filter fails the check", errMismatch,
			)
		}
		for _, target := range targets[:mid] {
			if !f.Match(hash, target) {
				return aimRow{}, nil, fmt.Errorf(
					"%w: a target does not match", errMismatch,
				)
			}
		}
		best, low = f, mid
	}

	return aimRow{Elements: honest.N, Slots: slots, Targets: low}, best, nil
}

// matchRates tests three filters: one with zeros in its spare slots, one
// with random values there, and the aimed one.
func matchRates(
	hash *[32]byte, elements [][]byte, aimed *filterproof.Fuse,
	targets int, seed uint64,
) ([]matchRow, error) {

	zero, ok := filterproof.BuildFuse(hash, elements)
	if !ok {
		return nil, fmt.Errorf("%w: no fuse filter", errMismatch)
	}
	rng := rand.New(rand.NewPCG(seed, 2))
	random, ok := filterproof.Adversary{
		Fill: func(uint32) uint32 { return rng.Uint32() },
	}.BuildFuse(hash, elements)
	if !ok || !filterproof.CheckFuse(hash, elements, random) {
		return nil, fmt.Errorf("%w: no random fuse filter", errMismatch)
	}
	var out []matchRow
	for _, t := range []struct {
		name    string
		fuse    *filterproof.Fuse
		targets int
	}{
		{"zeros", zero, 0}, {"random", random, 0}, {"aimed", aimed, targets},
	} {
		matches, err := probe(hash, t.fuse, seed)
		if err != nil {
			return nil, err
		}
		out = append(out, matchRow{
			Table: t.name, Elements: t.fuse.N, Targets: t.targets,
			Probes: probeChunks * chunkProbes, Matches: matches,
		})
	}

	return out, nil
}

// probe counts the random scripts that match. Each chunk has its own
// seed, so the count does not depend on how the chunks are scheduled.
func probe(hash *[32]byte, f *filterproof.Fuse, seed uint64) (int, error) {
	var total atomic.Int64
	err := parallel(probeChunks, func(chunk int) error {
		rng := rand.New(rand.NewPCG(seed, 1000+uint64(chunk)))
		script := []byte{0, 20, 21: 0}
		n := 0
		for range chunkProbes {
			randomize(rng, script)
			if f.Match(hash, script) {
				n++
			}
		}
		total.Add(int64(n))

		return nil
	})

	return int(total.Load()), err
}

// randomScripts returns P2WPKH scripts that appear in no block.
func randomScripts(rng *rand.Rand, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = []byte{0, 20, 21: 0}
		randomize(rng, out[i])
	}

	return out
}

// randomize sets a P2WPKH script's 20-byte program.
func randomize(rng *rand.Rand, script []byte) {
	for at := 2; at < len(script); at += 4 {
		v := rng.Uint32()
		script[at], script[at+1] = byte(v), byte(v>>8)
		script[at+2], script[at+3] = byte(v>>16), byte(v>>24)
	}
}
