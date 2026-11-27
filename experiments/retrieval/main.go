package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/roasbeef/fermion/experiments/retrieval/tokenleak"
)

// measurement is one backend's result on the local table.
type measurement struct {
	Backend string
	transfer

	// PrepareSeconds is one-time work before the first read: batch
	// layout, hint computation or ORAM tree construction.
	PrepareSeconds float64

	// MatchesOracle reports that every lookup equals the clear answer.
	MatchesOracle bool
}

// leak summarizes the token experiment.
type leak struct {
	// UsedRecovered of UsedQueried scripts with history are inverted
	// from their deterministic tokens by a server-side dictionary.
	UsedQueried   int
	UsedRecovered int

	// LaterRecovered of UnusedQueried lookahead scripts are linked once
	// LaterUsed of them appear on chain.
	UnusedQueried  int
	LaterUsed      int
	LaterRecovered int

	// Buckets rows give the expected number of unrelated clusters that
	// match a wallet's bucket fingerprint by chance.
	Buckets []bucketLeak
}

type bucketLeak struct {
	PrefixBits       int
	ScriptsPerBucket float64
	BucketBytes      float64
	ClusterSize      int
	FalseClusters    float64
}

// receipt is the experiment's machine-readable output.
type receipt struct {
	GoVersion    string
	GOOS, GOARCH string
	CPUs         int
	CPUModel     string

	LogSlots       int
	SlotBytes      int
	PresentScripts uint64
	WalletScripts  int
	ActiveScripts  int
	TableRootHex   string
	BuildSeconds   float64

	Measured []measurement
	Rates    rates
	Leak     leak

	// Projected holds the model at archive scale. ModelCheck repeats
	// the model at the measured shape so its byte counts can be
	// compared with Measured.
	ModelCheck []projection
	Projected  []projectedShape
	Published  []publishedRow
	BIP157     []baseline
}

type projectedShape struct {
	shape
	TableBytes uint64
	Backends   []projection
}

type publishedRow struct {
	published
	WalletBytes map[string]uint64
}

type baseline struct {
	Days          float64
	MatchedBlocks int
	Bytes         float64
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

// matches compares a backend's lookups with the clear answers.
func matches(got, want []lookup) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].Found != want[i].Found ||
			!bytes.Equal(got[i].Record, want[i].Record) {

			return false
		}
	}

	return true
}

// run executes the workload against every requested backend.
func run(logSlots, slotBytes, scripts, active int, backends []string) (
	*receipt, error) {

	out := &receipt{
		GoVersion: runtime.Version(), GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH, CPUs: runtime.NumCPU(),
		CPUModel: cpuModel(), LogSlots: logSlots, SlotBytes: slotBytes,
		WalletScripts: scripts, ActiveScripts: active,
	}

	start := time.Now()
	idx, err := buildIndex(logSlots, slotBytes)
	if err != nil {
		return nil, err
	}
	out.BuildSeconds = time.Since(start).Seconds()
	out.PresentScripts = idx.present
	out.TableRootHex = fmt.Sprintf("%x", idx.table.Root())

	watch := wallet(idx, scripts, active)
	want := oracle(idx, watch)

	for _, name := range backends {
		var (
			r       reader
			cost    *transfer
			prepare float64
		)
		switch name {
		case "clear":
			b := &clearReader{st: idx.store()}
			r, cost = b, &b.cost
		case "xor":
			b := &selectorReader{st: idx.store()}
			r, cost = b, &b.cost
		case "dpf":
			b := &selectorReader{st: idx.store(), compressed: true}
			r, cost = b, &b.cost
		case "batch":
			var b *batchReader
			timed(&prepare, func() {
				b, err = newBatchReader(idx.store(), batchBuckets(
					uint64(3*scripts),
				))
			})
			if err != nil {
				return nil, fmt.Errorf("batch: %w", err)
			}
			r, cost = b, &b.cost
		case "lwe":
			b, err := newLWEReader(idx.store())
			if err != nil {
				return nil, fmt.Errorf("lwe: %w", err)
			}
			r, cost, prepare = b, &b.cost, b.PrepareSeconds
		case "oram":
			b, err := newORAMReader(idx.store())
			if err != nil {
				return nil, fmt.Errorf("oram: %w", err)
			}
			r, cost, prepare = b, &b.cost, b.SetupSeconds
		default:
			return nil, fmt.Errorf("unknown backend %q", name)
		}

		got, err := restore(idx, r, watch)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out.Measured = append(out.Measured, measurement{
			Backend: name, transfer: *cost, PrepareSeconds: prepare,
			MatchesOracle: matches(got, want),
		})

		// Release the backend's tables before building the next.
		r, cost = nil, nil
		runtime.GC()
	}

	out.Rates = measuredRates(out.Measured, idx)
	out.Leak = measureLeak(scripts, active)
	out.ModelCheck = project(shape{logSlots, slotBytes, scripts}, out.Rates)
	// A 1 KiB row holds sixteen 64-byte directory entries. 2^24 rows
	// are 16 GiB and 2^27 rows are 128 GiB, about the all-time script
	// set at that entry size. The last shape commits each 256-byte
	// entry as its own leaf.
	for _, s := range []shape{
		{24, 1024, 41}, {27, 1024, 41}, {27, 1024, 201},
		{27, 1024, 1001}, {28, 256, 41},
	} {
		out.Projected = append(out.Projected, projectedShape{
			shape: s, TableBytes: s.tableBytes(),
			Backends: project(s, out.Rates),
		})
	}
	for _, p := range publishedReads {
		row := publishedRow{published: p, WalletBytes: map[string]uint64{}}
		for _, w := range []int{41, 201, 1001} {
			row.WalletBytes[fmt.Sprint(w)] = p.walletBytes(w)
		}
		out.Published = append(out.Published, row)
	}
	for _, days := range []float64{30, 365, 1825} {
		out.BIP157 = append(out.BIP157, baseline{
			Days: days, MatchedBlocks: 53,
			Bytes: bip157Cold(days, 53),
		})
	}

	return out, nil
}

// measuredRates derives per-core speeds from the measured backends. The
// two-server scan rate comes from the full-selector run, whose server
// time has no key expansion in it. Key expansion is timed separately.
func measuredRates(measured []measurement, idx *index) rates {
	var r rates
	for _, m := range measured {
		if m.ServerSeconds == 0 {
			continue
		}

		switch m.Backend {
		case "xor":
			r.ScanBytesPerSecond = float64(m.ServerScanBytes) /
				m.ServerSeconds
		case "lwe":
			r.LWEBytesPerSecond = float64(m.ServerScanBytes) /
				m.ServerSeconds
		}
	}
	for _, m := range measured {
		// The in-process ORAM client time covers the server's
		// bucket reads and writes as well.
		if m.Backend == "oram" && m.ServerScanBytes > 0 {
			r.ORAMSecondsPerByte = m.ClientSeconds /
				float64(m.ServerScanBytes)
		}
	}

	// Time key expansion alone on the measured table.
	r.ExpandSecondsPerRow = expandSecondsPerRow(idx.slots)
	if r.ScanBytesPerSecond == 0 {
		r.ScanBytesPerSecond = scanBytesPerSecond(idx)
	}

	return r
}

// measureLeak runs the token experiment for the same wallet shape
// against a population the size of the all-time script set.
func measureLeak(scripts, active int) leak {
	key := []byte("public token key")
	public := make([][]byte, 20_000)
	for i := range public {
		public[i] = scriptKey(uint64(i))
	}
	dictionary := tokenleak.NewDictionary(key, public)

	var observed []tokenleak.Token
	for i := range active {
		observed = append(observed, tokenleak.TokenFor(key, public[i*7]))
	}
	unused := make([][]byte, scripts-active)
	for i := range unused {
		unused[i] = scriptKey(uint64(1)<<40 + uint64(i))
		observed = append(observed, tokenleak.TokenFor(key, unused[i]))
	}

	out := leak{UsedQueried: active, UnusedQueried: len(unused)}
	out.UsedRecovered = dictionary.Recover(observed)
	out.LaterUsed = min(5, len(unused))
	dictionary.Extend(key, unused[:out.LaterUsed])
	out.LaterRecovered = dictionary.Recover(observed) - out.UsedRecovered

	// Price prefix buckets over 1.4 billion scripts with 16-byte
	// entries, against an observer who knows 100 million clusters.
	const (
		population = 1.4e9
		clusters   = 1e8
		entryBytes = 16
	)
	for _, bits := range []int{16, 20, 24} {
		for _, size := range []int{2, 3} {
			perBucket := population / float64(uint64(1)<<bits)
			out.Buckets = append(out.Buckets, bucketLeak{
				PrefixBits: bits, ScriptsPerBucket: perBucket,
				BucketBytes: perBucket * entryBytes,
				ClusterSize: size,
				FalseClusters: tokenleak.ExpectedFalseClusters(
					clusters, size, scripts, bits,
				),
			})
		}
	}

	return out
}

func main() {
	logSlots := flag.Int("log-slots", 20, "log2 of the table's slot count")
	slotBytes := flag.Int("slot-bytes", 256, "bytes per slot")
	scripts := flag.Int("scripts", 41, "watched scripts")
	active := flag.Int("active", 3, "watched scripts that have history")
	backends := flag.String("backends", "clear,xor,dpf,batch,lwe,oram",
		"comma-separated backends to run")
	output := flag.String("out", "", "write the receipt to this file")
	membership := flag.Bool("membership", false,
		"compare direct and membership-first reads")
	bound := flag.Int("bound", 8,
		"second-tier reads in the membership experiment")
	flag.Parse()

	if *scripts < 1 || *active < 0 || *active > *scripts {
		fmt.Fprintln(os.Stderr, "invalid wallet")
		os.Exit(2)
	}
	var (
		result any
		err    error
	)
	if *membership {
		// Only the two-replica and hint-based families have a
		// membership-first form here.
		families := []string{"dpf", "batch"}
		if strings.Contains(*backends, "lwe") {
			families = append(families, "lwe")
		}
		result, err = runMembership(*logSlots, *slotBytes, *scripts,
			*active, *bound, families)
	} else {
		result, err = run(*logSlots, *slotBytes, *scripts, *active,
			strings.Split(*backends, ","))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	encoded = append(encoded, '\n')
	if *output == "" {
		os.Stdout.Write(encoded)
		return
	}
	if err := os.WriteFile(*output, encoded, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
