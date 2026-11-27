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
	lwe, err := newLWEReader(idx.store())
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
		"clear": &clearReader{st: idx.store()},
		"xor":   &selectorReader{st: idx.store()},
		"dpf":   &selectorReader{st: idx.store(), compressed: true},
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

// TestMembershipFirstMatchesOracle runs each family directly and
// membership first on a small table and compares both with the clear
// lookup.
func TestMembershipFirstMatchesOracle(t *testing.T) {
	for _, wallet := range [][2]int{{1, 1}, {7, 0}, {41, 3}} {
		got, err := runMembership(
			11, 96, wallet[0], wallet[1], 8,
			[]string{"dpf", "batch", "lwe"},
		)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range got.Families {
			if !f.DirectMatchesOracle || !f.MembershipMatchesOracle {
				t.Fatalf("%v: %s differs from the oracle",
					wallet, f.Family)
			}
			if f.TagMatches-f.FalsePositives != wallet[1] {
				t.Fatalf("%v: %s found %d of %d scripts",
					wallet, f.Family,
					f.TagMatches-f.FalsePositives, wallet[1])
			}
		}
	}
}

// TestMembershipScheduleIsFixed checks that both tiers send the same
// traffic whether the wallet has history or not.
func TestMembershipScheduleIsFixed(t *testing.T) {
	var traffic [2][]uint64
	for i, active := range []int{0, 5} {
		got, err := runMembership(
			11, 96, 20, active, 8, []string{"dpf", "batch"},
		)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range got.Families {
			for _, tier := range []transfer{f.Tier1, f.Tier2} {
				traffic[i] = append(traffic[i],
					uint64(tier.Reads), tier.UploadBytes,
					tier.DownloadBytes, tier.ServerScanBytes)
			}
		}
	}
	if len(traffic[0]) == 0 {
		t.Fatal("no traffic recorded")
	}
	for j := range traffic[0] {
		if traffic[0][j] != traffic[1][j] {
			t.Fatalf("traffic differs with history: %v, %v",
				traffic[0], traffic[1])
		}
	}
}

// TestMembershipBound rejects a wallet with more hits than the public
// second-tier budget.
func TestMembershipBound(t *testing.T) {
	if _, err := runMembership(
		11, 96, 20, 9, 8, []string{"dpf"},
	); !errors.Is(err, errBound) {
		t.Fatalf("exceeded the bound: %v", err)
	}
}

// TestMembershipTableTracksKeywordTable checks every tag against its
// slot and that a corrupted tag row is rejected.
func TestMembershipTableTracksKeywordTable(t *testing.T) {
	idx, err := buildIndex(10, 64)
	if err != nil {
		t.Fatal(err)
	}
	tags, err := buildMembership(idx)
	if err != nil {
		t.Fatal(err)
	}
	occupied := uint64(0)
	for slot := range idx.slots {
		tag := uint16(tags.image[2*slot])<<8 | uint16(tags.image[2*slot+1])
		key := idx.image[int(slot)*idx.slotBytes:][:keyBytes]
		if tag == emptyTag {
			if string(key) != string(make([]byte, keyBytes)) {
				t.Fatalf("slot %d: occupied without a tag", slot)
			}
			continue
		}
		occupied++
		if tag != tagOf(key) {
			t.Fatalf("slot %d: wrong tag", slot)
		}
	}
	if occupied != idx.present {
		t.Fatalf("%d tags for %d scripts", occupied, idx.present)
	}

	// Clear the tag of an active script after the tree is built.
	watch := wallet(idx, 5, 2)
	for slot := range idx.slots {
		key := idx.image[int(slot)*idx.slotBytes:][:keyBytes]
		if string(key) == string(watch[0]) {
			tags.image[2*slot] ^= 0xff
		}
	}
	tier1 := &selectorReader{st: tags, compressed: true}
	tier2 := &selectorReader{st: idx.store(), compressed: true}
	if _, _, err := restoreMembershipFirst(
		idx, tier1, tier2, watch, 8,
	); !errors.Is(err, twoserver.ErrProof) {
		t.Fatalf("accepted a corrupt tag row: %v", err)
	}
}

// TestMembershipModelMatchesMeasuredTraffic requires the two-replica
// tier formulas to equal what the tiers sent.
func TestMembershipModelMatchesMeasuredTraffic(t *testing.T) {
	got, err := runMembership(
		12, 128, 41, 3, 8, []string{"dpf", "batch"},
	)
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range got.Families {
		p := got.ModelCheck[i]
		if p.Family != f.Family {
			t.Fatalf("model order differs: %s, %s", p.Family, f.Family)
		}
		for name, pair := range map[string]struct {
			measured transfer
			modeled  projection
		}{
			"direct": {f.Direct, p.Direct},
			"tier 1": {f.Tier1, p.Tier1},
			"tier 2": {f.Tier2, p.Tier2},
			"tiers":  {f.MembershipFirst, p.MembershipFirst},
		} {
			m, want := pair.measured, pair.modeled
			if uint64(m.Reads) != want.Reads ||
				m.UploadBytes != want.UploadBytes ||
				m.DownloadBytes != want.DownloadBytes ||
				m.OneTimeDownloadBytes != want.OneTimeDownloadBytes ||
				m.ServerScanBytes != want.ServerScanBytes ||
				m.cold() != want.ColdClientBytes {

				t.Fatalf("%s %s: measured %+v, modeled %+v",
					f.Family, name, m, want)
			}
		}
	}
}

// TestPublishedMembership pins the single-server arithmetic.
func TestPublishedMembership(t *testing.T) {
	got := publishedMembership(41, 16)
	if got.DirectBytes != 123*(2572<<10) ||
		got.MembershipBytes != 123*(858<<10)+16*(2572<<10) {

		t.Fatalf("unexpected totals: %+v", got)
	}
}
