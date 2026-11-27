package main

import (
	"encoding/binary"
	"math"
	"math/bits"
	mrand "math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/roasbeef/fermion/experiments/retrieval/cuckoo"
	"github.com/roasbeef/fermion/experiments/retrieval/dpf"
	"github.com/roasbeef/fermion/experiments/retrieval/twoserver"
)

const (
	// basicP is the BIP158 Golomb-Rice parameter.
	basicP = 19

	// blocksPerYear is the nominal block rate over one year.
	blocksPerYear = 52_560

	// gcsRatio is the ratio of the false-positive parameter M to 2^P
	// that BIP158 uses, 784,931 / 2^19.
	gcsRatio = 784931.0 / (1 << basicP)
)

// precisions is the grid of Golomb-Rice parameters priced per block.
var precisions = []uint8{4, 6, 8, 10, 12, 14, 16, basicP}

// rangeLengths are the aligned union lengths priced as range filters.
var rangeLengths = []int{16, 144}

// dedupLengths are the aligned range lengths of the dedup curve. Each
// divides the 2,016-block window.
var dedupLengths = []int{1, 6, 16, 36, 144, 504, 1008, 2016}

// modulus returns the false-positive parameter M for a precision. An
// absent script matches a filter with probability 1/M.
func modulus(p uint8) uint64 {
	if p == basicP {
		return builder.DefaultM
	}

	return uint64(math.Round(gcsRatio * math.Pow(2, float64(p))))
}

// selector picks the elements a filter flavor contains.
type selector struct {
	Name string

	// CreatedOnly drops scripts that only appear as spent previous
	// outputs.
	CreatedOnly bool

	// Kind restricts the flavor to one script class when Typed is set.
	Typed bool
	Kind  kind
}

var selectors = []selector{
	{Name: "all scripts"},
	{Name: "created outputs only", CreatedOnly: true},
	{Name: "p2wpkh", Typed: true, Kind: kindP2WPKH},
	{Name: "p2wpkh, created only", Typed: true, Kind: kindP2WPKH,
		CreatedOnly: true},
	{Name: "p2tr", Typed: true, Kind: kindP2TR},
	{Name: "p2tr, created only", Typed: true, Kind: kindP2TR,
		CreatedOnly: true},
}

func (s selector) has(e element) bool {
	return (!s.CreatedOnly || e.created) && (!s.Typed || e.kind == s.Kind)
}

// ids returns the selected element identifiers of a block.
func (s selector) ids(b *block) []uint64 {
	out := make([]uint64, 0, len(b.elements))
	for _, e := range b.elements {
		if s.has(e) {
			out = append(out, e.id)
		}
	}

	return out
}

// items encodes identifiers as filter elements.
func items(ids []uint64) [][]byte {
	raw := make([]byte, 8*len(ids))
	out := make([][]byte, len(ids))
	for i, id := range ids {
		binary.BigEndian.PutUint64(raw[8*i:], id)
		out[i] = raw[8*i : 8*i+8]
	}

	return out
}

// buildFilter builds a real Golomb-coded set with btcd's encoder, keyed
// by the block hash as BIP158 does.
func buildFilter(b *block, ids []uint64, p uint8) (*gcs.Filter, error) {
	return gcs.BuildGCSFilter(
		p, modulus(p), builder.DeriveKey(&b.hash), items(ids),
	)
}

// filterBytes returns the serialized size of a filter with its count.
func filterBytes(f *gcs.Filter) (int, error) {
	raw, err := f.NBytes()

	return len(raw), err
}

// parallel runs work for every index in [0, n) across the processors.
func parallel(n int, work func(i int) error) error {
	var (
		wg    sync.WaitGroup
		next  = make(chan int)
		first error
		once  sync.Once
	)
	for range runtime.NumCPU() {
		wg.Go(func() {
			for i := range next {
				if err := work(i); err != nil {
					once.Do(func() { first = err })
				}
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()

	return first
}

// census is the mean composition of a block in the window.
type census struct {
	Blocks            int
	BlockBytes        float64
	Transactions      float64
	Outputs           float64
	Inputs            float64
	Elements          float64
	CreatedElements   float64
	SpentOnlyElements float64

	// ElementsByKind and CreatedByKind are mean distinct elements per
	// block for each script class.
	ElementsByKind map[string]float64
	CreatedByKind  map[string]float64

	// BasicFilterBytes and FlavorFilterBytes are the mean sizes of the
	// source's own filters.
	BasicFilterBytes  float64
	FlavorFilterBytes map[string]float64
}

func takeCensus(blocks []*block) census {
	c := census{
		Blocks:         len(blocks),
		ElementsByKind: map[string]float64{},
		CreatedByKind:  map[string]float64{}, FlavorFilterBytes: map[string]float64{},
	}
	n := float64(len(blocks))
	for _, b := range blocks {
		c.BlockBytes += float64(b.bytes) / n
		c.Transactions += float64(b.txs) / n
		c.Outputs += float64(b.outputs) / n
		c.Inputs += float64(b.inputs) / n
		c.Elements += float64(len(b.elements)) / n
		c.BasicFilterBytes += float64(b.basicBytes) / n
		for i, flavor := range flavors {
			c.FlavorFilterBytes[flavor] += float64(b.flavorBytes[i]) / n
		}
		for _, e := range b.elements {
			c.ElementsByKind[kindNames[e.kind]] += 1 / n
			if e.created {
				c.CreatedElements += 1 / n
				c.CreatedByKind[kindNames[e.kind]] += 1 / n
			} else {
				c.SpentOnlyElements += 1 / n
			}
		}
	}

	return c
}

// dedupRow reports how much a union over aligned ranges of one length
// shrinks against the sum of its per-block element sets.
type dedupRow struct {
	RangeBlocks int

	// AllRatio and CreatedRatio are distinct elements in the unions
	// divided by the sum of per-block distinct elements.
	AllRatio     float64
	CreatedRatio float64

	// DistinctAll and DistinctCreated are mean distinct elements per
	// range.
	DistinctAll     float64
	DistinctCreated float64

	// RatioByKind is AllRatio for each script class.
	RatioByKind map[string]float64
}

// distinct counts distinct values, sorting in place.
func distinct(ids []uint64) int {
	slices.Sort(ids)

	return len(slices.Compact(ids))
}

func dedupCurve(blocks []*block) []dedupRow {
	rows := make([]dedupRow, len(dedupLengths))
	_ = parallel(len(dedupLengths), func(i int) error {
		length := dedupLengths[i]
		var (
			unionAll, unionCreated, sumAll, sumCreated int
			unionKind, sumKind                         [numKinds]int
		)
		for start := 0; start < len(blocks); start += length {
			var all, created [numKinds][]uint64
			for _, b := range blocks[start:min(start+length, len(blocks))] {
				for _, e := range b.elements {
					all[e.kind] = append(all[e.kind], e.id)
					sumKind[e.kind]++
					sumAll++
					if e.created {
						created[e.kind] = append(created[e.kind], e.id)
						sumCreated++
					}
				}
			}
			for k := range all {
				n := distinct(all[k])
				unionKind[k] += n
				unionAll += n
				unionCreated += distinct(created[k])
			}
		}

		ranges := float64((len(blocks) + length - 1) / length)
		row := dedupRow{
			RangeBlocks:     length,
			AllRatio:        float64(unionAll) / float64(sumAll),
			CreatedRatio:    float64(unionCreated) / float64(sumCreated),
			DistinctAll:     float64(unionAll) / ranges,
			DistinctCreated: float64(unionCreated) / ranges,
			RatioByKind:     map[string]float64{},
		}
		for k := range unionKind {
			if sumKind[k] > 0 {
				row.RatioByKind[kindNames[k]] = float64(unionKind[k]) /
					float64(sumKind[k])
			}
		}
		rows[i] = row

		return nil
	})

	return rows
}

// sizeTable holds real per-block filter sizes: bytes[selector][precision]
// is the mean over a set of blocks, and elements[selector] the mean
// element count.
type sizeTable struct {
	bytes    [][]float64
	elements []float64
	block    float64
}

// perBlockSizes builds every selector at every precision for each block
// and returns the per-block sizes, indexed [block][selector][precision].
func perBlockSizes(blocks []*block) ([][][]int, error) {
	out := make([][][]int, len(blocks))
	err := parallel(len(blocks), func(i int) error {
		out[i] = make([][]int, len(selectors))
		for s, sel := range selectors {
			ids := sel.ids(blocks[i])
			out[i][s] = make([]int, len(precisions))
			for p, precision := range precisions {
				filter, err := buildFilter(blocks[i], ids, precision)
				if err != nil {
					return err
				}
				if out[i][s][p], err = filterBytes(filter); err != nil {
					return err
				}
			}
		}

		return nil
	})

	return out, err
}

// summarize averages per-block sizes over a half of the window.
func summarize(blocks []*block, sizes [][][]int) sizeTable {
	t := sizeTable{
		bytes:    make([][]float64, len(selectors)),
		elements: make([]float64, len(selectors)),
	}
	n := float64(len(blocks))
	for s, sel := range selectors {
		t.bytes[s] = make([]float64, len(precisions))
		for i, b := range blocks {
			for p := range precisions {
				t.bytes[s][p] += float64(sizes[i][s][p]) / n
			}
			t.elements[s] += float64(len(sel.ids(b))) / n
		}
	}
	for _, b := range blocks {
		t.block += float64(b.bytes) / n
	}

	return t
}

// unionSizes builds range-union filters over aligned ranges for the
// first two selectors and returns mean bytes per range, indexed
// [selector][precision].
func unionSizes(blocks []*block, length int) ([][]float64, error) {
	ranges := len(blocks) / length
	out := make([][]float64, 2)
	for s := range out {
		out[s] = make([]float64, len(precisions))
	}
	var mu sync.Mutex
	err := parallel(ranges, func(r int) error {
		span := blocks[r*length : (r+1)*length]
		for s := range out {
			var ids []uint64
			for _, b := range span {
				ids = append(ids, selectors[s].ids(b)...)
			}
			ids = ids[:distinct(ids)]
			for p, precision := range precisions {
				// A union is keyed by its last block.
				filter, err := buildFilter(
					span[len(span)-1], ids, precision,
				)
				if err != nil {
					return err
				}
				size, err := filterBytes(filter)
				if err != nil {
					return err
				}
				mu.Lock()
				out[s][p] += float64(size) / float64(ranges)
				mu.Unlock()
			}
		}

		return nil
	})

	return out, err
}

// workload is a wallet: the scripts it watches and the fraction of
// blocks that hold one of its transactions.
type workload struct {
	Scripts int
	HitRate float64
}

// design is one peer-served filter scheme priced for one wallet. Bytes
// are per block scanned and exclude the blocks that truly hold a wallet
// transaction, which every design fetches.
type design struct {
	Name     string
	Selector string

	// Precision is the tuned Golomb-Rice parameter of the first object
	// the wallet downloads for every block or range.
	Precision uint8

	// BytesPerBlock is the held-out mean. BytesPerYear scales it to
	// 52,560 blocks.
	BytesPerBlock float64
	BytesPerYear  float64

	// RequestsPerYear counts requests whose target depends on the
	// wallet, before any block fetch. TrueShare is the fraction of
	// them that name a block or range holding a wallet transaction.
	RequestsPerYear float64
	TrueShare       float64

	// FloorBytesPerBlock is the cost of the same design with an ideal
	// filter of log2(M) bits per element at its best M.
	FloorBytesPerBlock float64
	OverFloor          float64
}

// cost evaluates a design's bytes and wallet-dependent requests per
// block at one precision index. first is the mean size of the object
// downloaded for every block, second the mean size fetched on a match
// and group the number of blocks one match opens.
type cost func(t sizeTable, s, p int, w workload) (bytes, requests float64)

// falseBlocks is the cost of fetching blocks that a full-precision
// filter matched by chance.
func falseBlocks(t sizeTable, w workload, p uint8) float64 {
	return float64(w.Scripts) / float64(modulus(p)) * t.block
}

// strict downloads one filter per block and fetches every matching
// block. No request depends on the wallet before the block fetch.
func strict(t sizeTable, s, p int, w workload) (float64, float64) {
	return t.bytes[s][p] + falseBlocks(t, w, precisions[p]), 0
}

// twoStage downloads a low-precision filter per block and, on a match,
// the same block's full-precision filter.
func twoStage(t sizeTable, s, p int, w workload) (float64, float64) {
	open := float64(w.Scripts)/float64(modulus(precisions[p])) + w.HitRate
	full := t.bytes[s][len(precisions)-1]

	return t.bytes[s][p] + open*full + falseBlocks(t, w, basicP), open
}

// progressive is twoStage where the second fetch carries only the bits
// the first stage withheld.
func progressive(t sizeTable, s, p int, w workload) (float64, float64) {
	open := float64(w.Scripts)/float64(modulus(precisions[p])) + w.HitRate
	rest := t.bytes[s][len(precisions)-1] - t.bytes[s][p]

	return t.bytes[s][p] + open*rest + falseBlocks(t, w, basicP), open
}

// tune returns the precision index that minimizes a design's bytes.
func tune(t sizeTable, s int, w workload, c cost) int {
	best, bestBytes := 0, math.Inf(1)
	for p := range precisions {
		if bytes, _ := c(t, s, p, w); bytes < bestBytes {
			best, bestBytes = p, bytes
		}
	}

	return best
}

// strictFloor is the least a single public filter per block can cost: an
// ideal filter of log2(M) bits per element plus the false blocks it
// causes, at the best real M.
func strictFloor(elements, blockBytes float64, w workload) float64 {
	m := float64(w.Scripts) * blockBytes * 8 * math.Ln2 / elements
	m = max(m, 1)

	return elements*math.Log2(m)/8 + float64(w.Scripts)/m*blockBytes
}

// priceDesigns tunes every design on the first half of the window and
// prices it on the second.
func priceDesigns(tuneHalf, evalHalf sizeTable, tuneUnions,
	evalUnions map[int][][]float64, w workload) []design {

	var out []design
	last := len(precisions) - 1
	finish := func(d design, bytes, requests float64) design {
		d.BytesPerBlock = bytes
		d.BytesPerYear = bytes * blocksPerYear
		d.RequestsPerYear = requests * blocksPerYear
		if requests > 0 {
			d.TrueShare = w.HitRate / requests
		}
		if d.FloorBytesPerBlock > 0 {
			d.OverFloor = bytes / d.FloorBytesPerBlock
		}

		return d
	}

	for s, sel := range selectors {
		// BIP158 as deployed, restricted to the selector.
		bytes, requests := strict(evalHalf, s, last, w)
		floor := strictFloor(evalHalf.elements[s], evalHalf.block, w)
		out = append(out, finish(design{
			Name: "one filter per block at P=19", Selector: sel.Name,
			Precision: basicP, FloorBytesPerBlock: floor,
		}, bytes, requests))

		for _, candidate := range []struct {
			name string
			cost cost
		}{
			{"one tuned filter per block", strict},
			{"tuned filter, then the full filter on a match", twoStage},
			{"tuned filter, then its remaining bits on a match",
				progressive},
		} {
			p := tune(tuneHalf, s, w, candidate.cost)
			bytes, requests := candidate.cost(evalHalf, s, p, w)
			d := design{
				Name: candidate.name, Selector: sel.Name,
				Precision: precisions[p],
			}
			if candidate.name == "one tuned filter per block" {
				d.FloorBytesPerBlock = floor
			}
			out = append(out, finish(d, bytes, requests))
		}
	}

	// A range union first, then every full filter of a matching range.
	for _, length := range rangeLengths {
		for s := range 2 {
			rangeCost := func(t sizeTable, unions [][]float64,
				p int) (float64, float64) {

				open := float64(w.Scripts)/
					float64(modulus(precisions[p])) +
					min(1, w.HitRate*float64(length))

				return unions[s][p]/float64(length) +
					open*t.bytes[s][last] +
					falseBlocks(t, w, basicP), open / float64(length)
			}
			best, bestBytes := 0, math.Inf(1)
			for p := range precisions {
				bytes, _ := rangeCost(tuneHalf, tuneUnions[length], p)
				if bytes < bestBytes {
					best, bestBytes = p, bytes
				}
			}
			bytes, requests := rangeCost(
				evalHalf, evalUnions[length], best,
			)
			d := finish(design{
				Name: "tuned union per range, then its full filters",
				Selector: selectors[s].Name + ", ranges of " +
					itoa(length),
				Precision: precisions[best],
			}, bytes, requests)
			if requests > 0 {
				d.TrueShare = min(1, w.HitRate*float64(length)) /
					float64(length) / requests
			}
			out = append(out, d)
		}
	}

	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for ; n > 0; n /= 10 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
	}

	return string(digits)
}

// replay is the result of running a design on real filters for a
// sampled wallet and comparing it with a scan of the element sets.
type replay struct {
	Scripts       int
	ActiveScripts int
	Blocks        int

	// TrueBlocks hold a wallet script. Each design must reach every one
	// of them: MissedBlocks counts those it did not and must be zero.
	TrueBlocks int
	Results    []replayResult

	// MatchSeconds is the single-core time to test the wallet against
	// every full-precision filter of the replayed blocks.
	MatchSeconds        float64
	MatchSecondsPerYear float64
}

type replayResult struct {
	Design         string
	Precision      uint8
	FilterBytes    int
	SecondFetches  int
	BlocksFetched  int
	FalseBlocks    int
	MissedBlocks   int
	ExpectedFalse  float64
	ExpectedSecond float64
}

// runReplay builds real filters for the held-out blocks and runs the
// strict, two-stage and range designs for one sampled wallet.
func runReplay(blocks []*block, scripts, active int, strictP, stagedP uint8,
	rangeLength int, rangeP uint8, seed uint64) (replay, error) {

	rng := mrand.New(mrand.NewPCG(seed, uint64(scripts)))
	watch := make([]uint64, 0, scripts)
	for len(watch) < active {
		b := blocks[rng.IntN(len(blocks))]
		watch = append(watch, b.elements[rng.IntN(len(b.elements))].id)
	}
	for len(watch) < scripts {
		watch = append(watch, rng.Uint64())
	}
	wanted := make(map[uint64]struct{}, len(watch))
	for _, id := range watch {
		wanted[id] = struct{}{}
	}
	watchItems := items(watch)

	// The oracle scans every element of every block.
	truth := make([]bool, len(blocks))
	out := replay{Scripts: scripts, ActiveScripts: active, Blocks: len(blocks)}
	for i, b := range blocks {
		for _, e := range b.elements {
			if _, ok := wanted[e.id]; ok {
				truth[i] = true
			}
		}
		if truth[i] {
			out.TrueBlocks++
		}
	}

	type built struct {
		full                          *gcs.Filter
		strictBytes, stagedBytes      int
		fullSize                      int
		strictHit, stagedHit, fullHit bool
	}
	per := make([]built, len(blocks))
	err := parallel(len(blocks), func(i int) error {
		b := blocks[i]
		ids := selectors[0].ids(b)
		key := builder.DeriveKey(&b.hash)
		low := func(p uint8) (int, bool, error) {
			filter, err := buildFilter(b, ids, p)
			if err != nil {
				return 0, false, err
			}
			size, err := filterBytes(filter)
			if err != nil {
				return 0, false, err
			}
			hit, err := filter.MatchAny(key, watchItems)

			return size, hit, err
		}

		var err error
		at := &per[i]
		at.strictBytes, at.strictHit, err = low(strictP)
		if err != nil {
			return err
		}
		at.stagedBytes, at.stagedHit, err = low(stagedP)
		if err != nil {
			return err
		}
		if at.full, err = buildFilter(b, ids, basicP); err != nil {
			return err
		}
		if at.fullSize, err = filterBytes(at.full); err != nil {
			return err
		}
		at.fullHit, err = at.full.MatchAny(key, watchItems)

		return err
	})
	if err != nil {
		return replay{}, err
	}

	tally := func(name string, precision uint8,
		fetch func(i int) (filterBytes int, second, block bool)) {

		r := replayResult{Design: name, Precision: precision}
		for i := range blocks {
			size, second, fetched := fetch(i)
			r.FilterBytes += size
			if second {
				r.SecondFetches++
			}
			switch {
			case fetched && !truth[i]:
				r.FalseBlocks++
				r.BlocksFetched++
			case fetched:
				r.BlocksFetched++
			case truth[i]:
				r.MissedBlocks++
			}
		}
		out.Results = append(out.Results, r)
	}

	absent := float64(scripts - active)
	n := float64(len(blocks))
	tally("one filter per block at P=19", basicP,
		func(i int) (int, bool, bool) {
			return per[i].fullSize, false, per[i].fullHit
		})
	out.Results[0].ExpectedFalse = absent / float64(modulus(basicP)) * n

	tally("one tuned filter per block", strictP,
		func(i int) (int, bool, bool) {
			return per[i].strictBytes, false, per[i].strictHit
		})
	out.Results[1].ExpectedFalse = absent / float64(modulus(strictP)) * n

	// Both stages reduce the same hash, so a script that matches the
	// full filter by chance has almost always matched the first.
	tally("tuned filter, then the full filter on a match", stagedP,
		func(i int) (int, bool, bool) {
			if !per[i].stagedHit {
				return per[i].stagedBytes, false, false
			}

			return per[i].stagedBytes + per[i].fullSize, true,
				per[i].fullHit
		})
	out.Results[2].ExpectedFalse = absent / float64(modulus(basicP)) * n
	out.Results[2].ExpectedSecond = absent/float64(modulus(stagedP))*n +
		float64(out.TrueBlocks)

	// A range union keyed by the last block of each aligned range.
	ranges := len(blocks) / rangeLength
	rangeHit := make([]bool, ranges)
	rangeBytes := make([]int, ranges)
	err = parallel(ranges, func(r int) error {
		span := blocks[r*rangeLength : (r+1)*rangeLength]
		var ids []uint64
		for _, b := range span {
			ids = append(ids, selectors[0].ids(b)...)
		}
		ids = ids[:distinct(ids)]
		last := span[len(span)-1]
		filter, err := buildFilter(last, ids, rangeP)
		if err != nil {
			return err
		}
		if rangeBytes[r], err = filterBytes(filter); err != nil {
			return err
		}
		rangeHit[r], err = filter.MatchAny(
			builder.DeriveKey(&last.hash), watchItems,
		)

		return err
	})
	if err != nil {
		return replay{}, err
	}
	tally("tuned union per range, then its full filters", rangeP,
		func(i int) (int, bool, bool) {
			r := i / rangeLength
			if r >= ranges {
				return per[i].fullSize, false, per[i].fullHit
			}
			size := 0
			if i%rangeLength == 0 {
				size = rangeBytes[r]
			}
			if !rangeHit[r] {
				return size, false, false
			}

			return size + per[i].fullSize, i%rangeLength == 0,
				per[i].fullHit
		})

	// Time the full-precision scan on one core.
	start := time.Now()
	for i, b := range blocks {
		if _, err := per[i].full.MatchAny(
			builder.DeriveKey(&b.hash), watchItems,
		); err != nil {
			return replay{}, err
		}
	}
	out.MatchSeconds = time.Since(start).Seconds()
	out.MatchSecondsPerYear = out.MatchSeconds / n * blocksPerYear

	return out, nil
}

// peerQuery prices a wallet restore as batched two-peer DPF reads over a
// table that holds one 64-byte entry per distinct script, sixteen to a
// 1 KiB row at a 0.8 load.
type peerQuery struct {
	Scripts int

	// TableScripts is the number of distinct scripts the table indexes
	// and TableBytes one peer's rows and tree.
	TableScripts float64
	TableBytes   uint64

	// TransferBytes is the client's upload and download for one table.
	// PeerScanBytes is what the two peers read together to answer it.
	TransferBytes uint64
	PeerScanBytes uint64
	TablesPerYear float64
	BytesPerYear  float64
}

func pricePeerQuery(scripts int, tableScripts float64) peerQuery {
	const rowBytes = 1024
	rows := uint64(math.Ceil(tableScripts / 0.8 / 16))
	wanted := uint64(cuckoo.Choices * scripts)
	buckets := wanted + (wanted+1)/2
	bucketRows := uint64(cuckoo.Choices) * ((rows + buckets - 1) / buckets)
	if layout, err := cuckoo.NewBatch(
		cuckoo.Seed{}, uint32(rows), uint32(buckets),
	); err == nil {
		bucketRows = uint64(layout.BucketRows())
	}
	stored := func(n uint64) uint64 {
		leaves := uint64(1) << bits.Len64(n-1)

		return n*rowBytes + (2*leaves-2)*twoserver.HashSize
	}
	depth := uint64(bits.Len64(bucketRows - 1))
	key, _ := dpf.KeySize(uint32(bucketRows))
	transfer := 2*uint64(key)*buckets +
		2*buckets*(rowBytes+depth*twoserver.HashSize) +
		buckets*twoserver.HashSize

	out := peerQuery{
		Scripts: scripts, TableScripts: tableScripts,
		TableBytes:    stored(rows),
		TransferBytes: transfer,
		PeerScanBytes: 2 * buckets * stored(bucketRows),
		TablesPerYear: blocksPerYear / float64(windowBlocks),
	}
	out.BytesPerYear = float64(transfer) * out.TablesPerYear

	return out
}
