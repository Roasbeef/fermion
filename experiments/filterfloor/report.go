package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// selectorSizes reports real filter sizes for one flavor.
type selectorSizes struct {
	Selector string

	// Elements is the mean number of distinct elements per block on
	// the held-out half.
	Elements float64

	// BytesPerBlock and BitsPerElement are held-out means for each
	// precision in the receipt's grid. TuneBytesPerBlock is the same
	// on the tuning half.
	BytesPerBlock     []float64
	BitsPerElement    []float64
	TuneBytesPerBlock []float64
}

// unionRow reports real union-filter sizes for one range length.
type unionRow struct {
	RangeBlocks int
	Selector    string

	// BytesPerRange is the held-out mean for each precision.
	BytesPerRange []float64

	// ShareOfChildren divides the full-precision union by the sum of
	// its blocks' full-precision filters.
	ShareOfChildren float64
}

// walletResult prices every design for one wallet.
type walletResult struct {
	workload
	Designs []design
}

// receipt is the experiment's machine-readable output. It holds derived
// counts only. The raw blocks stay outside the repository.
type receipt struct {
	GoVersion    string
	GOOS, GOARCH string
	CPUs         int
	CPUModel     string

	Source      string
	FirstHeight int
	LastHeight  int
	FirstHash   string
	LastHash    string

	// VerifiedBasicFilters and VerifiedFlavorFilters count the source
	// filters that equal a filter rebuilt here from the raw block and
	// its spent outputs. A mismatch aborts the run.
	VerifiedBasicFilters  int
	VerifiedFlavorFilters int

	Census        census
	TuneCensus    census
	HeldOutCensus census
	Dedup         []dedupRow

	Precisions []uint8
	Moduli     []uint64
	Filters    []selectorSizes
	Unions     []unionRow

	Wallets     []walletResult
	Replays     []replay
	PeerQueries []peerQuery
}

func cpuModel() string {
	raw, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if name, ok := strings.CutPrefix(line, "model name"); ok {
			return strings.TrimSpace(strings.TrimLeft(name, "\t :"))
		}
	}

	return "unknown"
}

// analyzeBlocks runs every measurement on a digested window. The first
// half tunes each design and the second half prices it.
func analyzeBlocks(blocks []*block) (*receipt, error) {
	if len(blocks) < 4*rangeLengths[len(rangeLengths)-1] {
		return nil, fmt.Errorf("window of %d blocks is too short",
			len(blocks))
	}
	half := len(blocks) / 2
	tuneBlocks, evalBlocks := blocks[:half], blocks[half:]

	out := &receipt{
		GoVersion: runtime.Version(), GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH, CPUs: runtime.NumCPU(),
		CPUModel:    cpuModel(),
		FirstHeight: blocks[0].height,
		LastHeight:  blocks[len(blocks)-1].height,
		FirstHash:   blocks[0].hash.String(),
		LastHash:    blocks[len(blocks)-1].hash.String(),
		Census:      takeCensus(blocks), TuneCensus: takeCensus(tuneBlocks),
		HeldOutCensus: takeCensus(evalBlocks),
		Dedup:         dedupCurve(blocks),
		Precisions:    precisions,
	}
	for _, p := range precisions {
		out.Moduli = append(out.Moduli, modulus(p))
	}

	sizes, err := perBlockSizes(blocks)
	if err != nil {
		return nil, err
	}
	tuneTable := summarize(tuneBlocks, sizes[:half])
	evalTable := summarize(evalBlocks, sizes[half:])
	for s, sel := range selectors {
		row := selectorSizes{
			Selector: sel.Name, Elements: evalTable.elements[s],
			BytesPerBlock:     evalTable.bytes[s],
			TuneBytesPerBlock: tuneTable.bytes[s],
		}
		for p := range precisions {
			row.BitsPerElement = append(row.BitsPerElement,
				evalTable.bytes[s][p]*8/evalTable.elements[s])
		}
		out.Filters = append(out.Filters, row)
	}

	tuneUnions := map[int][][]float64{}
	evalUnions := map[int][][]float64{}
	last := len(precisions) - 1
	for _, length := range rangeLengths {
		if tuneUnions[length], err = unionSizes(
			tuneBlocks, length,
		); err != nil {
			return nil, err
		}
		if evalUnions[length], err = unionSizes(
			evalBlocks, length,
		); err != nil {
			return nil, err
		}
		for s := range 2 {
			out.Unions = append(out.Unions, unionRow{
				RangeBlocks: length, Selector: selectors[s].Name,
				BytesPerRange: evalUnions[length][s],
				ShareOfChildren: evalUnions[length][s][last] /
					(evalTable.bytes[s][last] * float64(length)),
			})
		}
	}

	for _, w := range []workload{
		{1, 0.001}, {41, 0.001}, {41, 0.01}, {1001, 0.001},
	} {
		out.Wallets = append(out.Wallets, walletResult{
			workload: w,
			Designs: priceDesigns(
				tuneTable, evalTable, tuneUnions, evalUnions, w,
			),
		})
	}

	// Replay the tuned designs on real filters for two sampled wallets.
	for _, sample := range [][2]int{{41, 3}, {1001, 20}} {
		w := workload{sample[0], 0.001}
		strictP := precisions[tune(tuneTable, 0, w, strict)]
		stagedP := precisions[tune(tuneTable, 0, w, twoStage)]
		rangeP := uint8(basicP)
		for _, wallet := range out.Wallets {
			if wallet.workload != w {
				continue
			}
			for _, d := range wallet.Designs {
				if strings.HasPrefix(d.Selector,
					"all scripts, ranges of 16") {

					rangeP = d.Precision
				}
			}
		}
		result, err := runReplay(
			evalBlocks, sample[0], sample[1], strictP, stagedP,
			16, rangeP, 7,
		)
		if err != nil {
			return nil, err
		}
		out.Replays = append(out.Replays, result)
	}

	// One table per window, sized by its distinct scripts.
	windowScripts := out.Dedup[len(out.Dedup)-1].DistinctAll
	for _, scripts := range []int{41, 201, 1001} {
		out.PeerQueries = append(out.PeerQueries,
			pricePeerQuery(scripts, windowScripts))
	}

	return out, nil
}

// analyze loads the pinned window, verifies it and writes the receipt.
func analyze(source, dir, output string, workers int) error {
	blocks, err := loadWindow(dir, workers)
	if err != nil {
		return err
	}
	result, err := analyzeBlocks(blocks)
	if err != nil {
		return err
	}
	result.Source = source
	result.VerifiedBasicFilters = len(blocks)
	result.VerifiedFlavorFilters = len(blocks) * len(flavors)

	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if output == "" {
		_, err = os.Stdout.Write(encoded)
		return err
	}

	return os.WriteFile(output, encoded, 0o644)
}
