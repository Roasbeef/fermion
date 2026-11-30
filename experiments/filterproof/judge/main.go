// Command judge compares the filterproof package with btcd and block-dn on
// difficulty epoch 484. It then replays wallets against the candidate
// filters, and checks every receive and spend they find against a scan of
// the full blocks.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/btcsuite/btcd/wire/v2"
)

// receipt is what the command writes. It holds no times, so the same
// blocks and seed give the same bytes.
type receipt struct {
	FirstHeight int
	LastHash    string
	Blocks      int
	Seed        uint64

	// MatchedBasicFilters counts blocks whose basic filter equals both
	// btcd's and block-dn's, sorted and hinted. A mismatch stops the run.
	MatchedBasicFilters int

	WalletsPerProfile int
	ActiveScripts     int
	AbsentScripts     int

	Samples []sampleBlock
	Filters []filterRow

	// FuseMatches and FuseAims test what a fuse filter that passes its
	// check can match besides its elements.
	FuseMatches []matchRow
	FuseAims    []aimRow

	Replays []replayRow
}

// sampleBlock is a block whose cycles are counted.
type sampleBlock struct {
	Name          string
	Height        int
	Hash          string
	StrippedBytes int
}

// filterRow holds means over the blocks, for one set of elements.
type filterRow struct {
	Filter          string
	Elements        float64
	Bytes           float64
	BitsPerElement  float64
	FuseBytes       float64
	FuseBits        float64
	FuseRetries     int
	FuseMaxCounter  int
	SizeAgainstGCS  float64
	BytesVsBasicGCS float64
}

// replayRow sums over one profile's wallets, for one filter.
type replayRow struct {
	Profile, Filter          string
	Receives, Spends         int
	MissedReceives           int
	MissedSpends             int
	WalletsThatMiss          int
	FiltersScanned           int
	FilterBytes              int
	BlocksFetched            int
	FalseBlocks              int
	LinkedFalseBlocks        int
	FalseBlockBytes          int
	MeanBytesPerWalletWindow float64
}

func main() {
	data := flag.String("data", "", "directory that filterfloor fetch filled")
	out := flag.String("out", "", "write the receipt to this file")
	seed := flag.Uint64("seed", 1, "seed for choosing wallets")
	dump := flag.String("dump", "", "write the three sample blocks here")
	flag.Parse()
	if *data == "" || flag.NArg() != 0 {
		log.Fatal("usage: judge -data DIR [-out FILE] [-seed N] [-dump DIR]")
	}
	blocks, err := load(*data)
	check(err)
	log.Printf("%d blocks match btcd and block-dn", len(blocks))
	samples := sampleBlocks(blocks)
	if *dump != "" {
		for _, s := range samples {
			check(writeStripped(*data, *dump, s.Name, s.Height))
		}
	}
	r := receipt{
		FirstHeight: firstHeight, LastHash: lastHash, Blocks: len(blocks),
		Seed: *seed, MatchedBasicFilters: len(blocks),
		WalletsPerProfile: walletsEach, ActiveScripts: activeScripts,
		AbsentScripts: absentScripts, Samples: samples,
		Filters: sizes(blocks),
	}

	r.FuseMatches, r.FuseAims, err = measureFuse(*data, samples, *seed)
	check(err)
	log.Print("the fuse filters are measured")

	wallets, err := pick(*seed, census(blocks), len(blocks))
	check(err)
	fill(wallets, blocks)
	check(resolve(*data, wallets))
	r.Replays, err = replay(blocks, wallets)
	check(err)
	encoded, err := json.MarshalIndent(r, "", "  ")
	check(err)
	encoded = append(encoded, '\n')
	if *out == "" {
		_, err = os.Stdout.Write(encoded)
	} else {
		err = os.WriteFile(*out, encoded, 0o644)
	}
	check(err)
	for _, row := range r.Replays {
		if mustFind(row.Filter) && row.MissedReceives+row.MissedSpends > 0 {
			log.Fatalf("%s wallets miss events with filter %s",
				row.Profile, row.Filter)
		}
	}
}

// mustFind reports whether a filter has to show every event. The created
// scripts alone do not show a spend.
func mustFind(name string) bool { return name != filterNames[created] }

// sampleBlocks picks the block at the first percentile, the median and the
// largest block by size without witnesses. The lower height wins a tie. The
// smallest blocks hold only a coinbase, so they would show nothing.
func sampleBlocks(blocks []*block) []sampleBlock {
	sorted := slices.Clone(blocks)
	slices.SortFunc(sorted, func(a, b *block) int {
		return cmp.Or(
			cmp.Compare(a.stripped, b.stripped),
			cmp.Compare(a.height, b.height),
		)
	})
	var out []sampleBlock
	for _, pick := range []struct {
		name string
		at   int
	}{
		{"small", len(sorted) / 100}, {"median", len(sorted) / 2}, {"large", len(sorted) - 1},
	} {
		b := sorted[pick.at]
		out = append(out, sampleBlock{
			pick.name, b.height, b.hash.String(), b.stripped,
		})
	}

	return out
}

// strippedBlock reads a block and serializes it without its witnesses.
func strippedBlock(data string, height int) ([]byte, error) {
	raw, err := os.ReadFile(blockFile(data, height))
	if err != nil {
		return nil, err
	}
	var msg wire.MsgBlock
	if err := msg.Deserialize(bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = msg.SerializeNoWitness(&out)

	return out.Bytes(), err
}

// writeStripped writes a block without its witnesses, for the guest.
func writeStripped(data, dir, name string, height int) error {
	raw, err := strippedBlock(data, height)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, name+".block"), raw, 0o644)
}

func sizes(blocks []*block) []filterRow {
	var out []filterRow
	n := float64(len(blocks))
	for f := range numFilters {
		row := filterRow{Filter: filterNames[f]}
		for _, b := range blocks {
			row.Elements += float64(b.elements[f]) / n
			row.Bytes += float64(len(b.filters[f])) / n
			row.FuseBytes += float64(b.fuse[f].bytes) / n
			row.FuseRetries += b.fuse[f].counter
			row.FuseMaxCounter = max(row.FuseMaxCounter, b.fuse[f].counter)
		}
		row.BitsPerElement = 8 * row.Bytes / row.Elements
		row.FuseBits = 8 * row.FuseBytes / row.Elements
		row.SizeAgainstGCS = row.FuseBytes / row.Bytes
		out = append(out, row)
	}
	for i := range out {
		out[i].BytesVsBasicGCS = out[i].Bytes / out[basic].Bytes
	}

	return out
}

// resolve reads the chosen scripts' bytes from the blocks that hold them.
func resolve(dir string, wallets []*wallet) error {
	owners := map[scriptID][]*wallet{}
	need := map[int]struct{}{}
	for _, w := range wallets {
		for id := range w.scripts {
			owners[id] = append(owners[id], w)
		}
		for e := range w.truth {
			if !e.spend {
				need[e.block] = struct{}{}
			}
		}
	}
	var heights []int
	for i := range need {
		heights = append(heights, firstHeight+i)
	}
	slices.Sort(heights)
	var mu sync.Mutex
	err := parallel(len(heights), func(i int) error {
		raw, err := os.ReadFile(blockFile(dir, heights[i]))
		if err != nil {
			return err
		}
		var msg wire.MsgBlock
		if err := msg.Deserialize(bytes.NewReader(raw)); err != nil {
			return err
		}
		for _, tx := range msg.Transactions {
			for _, out := range tx.TxOut {
				id := idOf(out.PkScript)
				if len(owners[id]) == 0 {
					continue
				}
				mu.Lock()
				for _, w := range owners[id] {
					w.scripts[id] = out.PkScript
				}
				mu.Unlock()
			}
		}

		return nil
	})
	if err != nil {
		return err
	}
	for _, w := range wallets {
		for id, script := range w.scripts {
			if script == nil {
				return fmt.Errorf("%w: no output pays script %x",
					errMismatch, id)
			}
		}
	}

	return nil
}

func replay(blocks []*block, wallets []*wallet) ([]replayRow, error) {
	type job struct {
		w *wallet
		f filter
	}
	var jobs []job
	for _, w := range wallets {
		for f := range numFilters {
			jobs = append(jobs, job{w, f})
		}
	}
	results := make([]*result, len(jobs))
	err := parallel(len(jobs), func(i int) (err error) {
		results[i], err = jobs[i].w.run(blocks, jobs[i].f, honest(blocks))
		return err
	})
	if err != nil {
		return nil, err
	}
	var out []replayRow
	for _, p := range profiles {
		for f := range numFilters {
			row := replayRow{Profile: p.name, Filter: filterNames[f]}
			for i, j := range jobs {
				if j.f != f || j.w.profile != p.name {
					continue
				}
				r := results[i]
				receives, spends, err := j.w.missed(r)
				if err != nil {
					return nil, err
				}
				for e := range j.w.truth {
					if e.spend {
						row.Spends++
					} else {
						row.Receives++
					}
				}
				row.MissedReceives += receives
				row.MissedSpends += spends
				if receives+spends > 0 {
					row.WalletsThatMiss++
				}
				row.FiltersScanned += r.scanned
				row.FilterBytes += r.filterBytes
				row.BlocksFetched += r.blocks
				row.FalseBlocks += r.falseBlocks
				row.LinkedFalseBlocks += r.linkedBlocks
				row.FalseBlockBytes += r.falseBytes
			}
			row.MeanBytesPerWalletWindow =
				float64(row.FilterBytes+row.FalseBlockBytes) / walletsEach
			if row.Receives+row.Spends == 0 {
				return nil, errors.New("a profile has no events")
			}
			out = append(out, row)
		}
	}

	return out, nil
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
