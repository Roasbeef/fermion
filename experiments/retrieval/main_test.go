package main

import (
	"encoding/csv"
	"errors"
	"math"
	"os"
	"strconv"
	"testing"

	"github.com/roasbeef/fermion/experiments/retrieval/twoserver"
)

var allBackends = []string{"clear", "xor", "dpf", "batch", "lwe", "oram"}

// TestBackendsMatchOracle runs the same wallet through every backend on a
// small table and compares each result with the clear lookup.
func TestBackendsMatchOracle(t *testing.T) {
	for _, wallet := range [][2]int{{1, 1}, {7, 0}, {41, 3}} {
		got, err := run(11, 96, wallet[0], wallet[1], allBackends)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Measured) != len(allBackends) {
			t.Fatalf("ran %d backends", len(got.Measured))
		}
		for _, m := range got.Measured {
			if !m.MatchesOracle {
				t.Fatalf("%v: %s differs from the oracle",
					wallet, m.Backend)
			}
		}
	}
}

// TestOracleFindsActiveScripts checks the workload itself: active scripts
// have history and lookahead scripts do not.
func TestOracleFindsActiveScripts(t *testing.T) {
	idx, err := buildIndex(10, 64)
	if err != nil {
		t.Fatal(err)
	}
	watch := wallet(idx, 20, 4)
	for i, result := range oracle(idx, watch) {
		if result.Found != (i < 4) {
			t.Fatalf("script %d: found=%v", i, result.Found)
		}
		if result.Found && string(result.Record) != string(
			slotRecord(watch[i], 64),
		) {
			t.Fatalf("script %d: wrong record", i)
		}
	}
}

// TestModelMatchesMeasuredTraffic requires the closed-form byte counts to
// equal what the backends actually sent at the measured shape.
func TestModelMatchesMeasuredTraffic(t *testing.T) {
	got, err := run(12, 128, 41, 3, allBackends)
	if err != nil {
		t.Fatal(err)
	}
	model := map[string]projection{}
	for _, p := range got.ModelCheck {
		model[p.Backend] = p
	}
	for name, modeled := range map[string]string{
		"clear": "clear index", "xor": "xor selector", "dpf": "dpf",
		"batch": "dpf batch", "lwe": "lwe hint",
		"oram": "path oram, wallet as client",
	} {
		var m measurement
		for _, candidate := range got.Measured {
			if candidate.Backend == name {
				m = candidate
			}
		}
		p, ok := model[modeled]
		if !ok {
			t.Fatalf("no projection for %s", name)
		}
		if uint64(m.Reads) != p.Reads ||
			m.UploadBytes != p.UploadBytes ||
			m.DownloadBytes != p.DownloadBytes ||
			m.OneTimeDownloadBytes != p.OneTimeDownloadBytes ||
			m.SetupUploadBytes != p.SetupUploadBytes {

			t.Fatalf("%s: measured %+v, modeled %+v",
				name, m.transfer, p)
		}
		if m.ServerScanBytes != p.ServerScanBytes {
			t.Fatalf("%s: scanned %d bytes, modeled %d",
				name, m.ServerScanBytes, p.ServerScanBytes)
		}
	}
}

// TestReadersRejectCorruptRows changes one committed slot after the tree
// is built. Every authenticated reader must refuse it.
func TestReadersRejectCorruptRows(t *testing.T) {
	idx, err := buildIndex(10, 64)
	if err != nil {
		t.Fatal(err)
	}
	watch := wallet(idx, 5, 2)
	lwe, err := newLWEReader(idx)
	if err != nil {
		t.Fatal(err)
	}

	// Corrupt the slot that holds the first active script. The
	// single-server reader encoded its rows before the change, so
	// corrupt its copy by reading the slot at a different index.
	for slot := range idx.slots {
		row := idx.image[int(slot)*idx.slotBytes:][:idx.slotBytes]
		if string(row[:keyBytes]) == string(watch[0]) {
			row[keyBytes] ^= 1
		}
	}
	for name, r := range map[string]reader{
		"clear": &clearReader{idx: idx},
		"xor":   &selectorReader{idx: idx},
		"dpf":   &selectorReader{idx: idx, compressed: true},
	} {
		if _, err := restore(idx, r, watch); !errors.Is(
			err, twoserver.ErrProof,
		) {
			t.Fatalf("%s accepted a corrupt slot: %v", name, err)
		}
	}

	// A path for one slot must not authenticate another.
	rows, err := lwe.read([]uint32{3})
	if err != nil {
		t.Fatal(err)
	}
	path, err := idx.table.Path(3)
	if err != nil {
		t.Fatal(err)
	}
	if err := twoserver.Verify(
		idx.table.Root(), 4, rows[0], path,
	); !errors.Is(err, twoserver.ErrProof) {
		t.Fatal("a slot verified at the wrong index")
	}
}

// TestUnknownBackend reports configuration errors.
func TestUnknownBackend(t *testing.T) {
	if _, err := run(10, 64, 3, 1, []string{"nope"}); err == nil {
		t.Fatal("accepted an unknown backend")
	}
	if _, err := buildIndex(2, 64); err == nil {
		t.Fatal("accepted a tiny table")
	}
}

// TestBIP157BaselineTracksWalletScaleStudy compares the simplified filter
// baseline with the Python study's one-script, one-year, 53-block row.
// The study adds message framing and expected false positives, so the two
// agree to within one percent.
func TestBIP157BaselineTracksWalletScaleStudy(t *testing.T) {
	file, err := os.Open(
		"../../simulations/walletscale/results/chart.csv",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	records, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	column := map[string]int{}
	for i, name := range records[0] {
		column[name] = i
	}
	checked := false
	for _, row := range records[1:] {
		if row[column["age_days"]] != "365.0" ||
			row[column["query_scripts"]] != "1" ||
			row[column["hit_blocks"]] != "53" {

			continue
		}
		want, err := strconv.ParseFloat(row[column["bip157_bytes"]], 64)
		if err != nil {
			t.Fatal(err)
		}
		got := bip157Cold(365, 53)
		if math.Abs(got-want)/want > 0.01 {
			t.Fatalf("baseline %.0f, study %.0f", got, want)
		}
		checked = true
	}
	if !checked {
		t.Fatal("the study row is missing")
	}
}

// TestPublishedWalletBytes pins the arithmetic on cited sizes.
func TestPublishedWalletBytes(t *testing.T) {
	inspire := publishedReads[3]
	if inspire.Source != "ETH" {
		t.Fatal("published rows were reordered")
	}

	// 123 bucket reads of 371 KiB up and 12 KiB down.
	if got := inspire.walletBytes(41); got != 123*(383<<10) {
		t.Fatalf("41 scripts cost %d bytes", got)
	}
	if batchBuckets(123) != 185 || batchBuckets(3) != 5 {
		t.Fatal("batch size changed")
	}
}
