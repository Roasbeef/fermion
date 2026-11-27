package privatecompare

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"slices"
	"testing"
)

// receipt mirrors comparison.json. The embedded Comparison holds every
// field the Go port computes. The remaining fields come from the Python
// wallet simulation, the body fixture and the P2P control study.
type receipt struct {
	Comparison

	PeakScriptEvents int              `json:"peak_script_events"`
	PeakEpochBodies  int              `json:"peak_epoch_bodies"`
	Controls         map[string]int64 `json:"controls"`
}

// loadReceipt decodes the checked-in comparison, once into the Go types and
// once into a generic tree. It rejects any JSON field that the Go types do
// not model, so no recorded number goes unchecked.
func loadReceipt(t *testing.T) (receipt, any) {
	t.Helper()

	raw, err := os.ReadFile("comparison.json")
	if err != nil {
		t.Fatal(err)
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	var want receipt
	if err := decoder.Decode(&want); err != nil {
		t.Fatalf("decode comparison.json: %v", err)
	}

	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("decode comparison.json: %v", err)
	}

	return want, tree
}

// requireKeys reports every object key of got that want lacks. A field that
// the port computes as zero therefore cannot pass by being absent from the
// checked-in comparison.
func requireKeys(t *testing.T, path string, got, want any) {
	t.Helper()

	switch got := got.(type) {
	case map[string]any:
		want, _ := want.(map[string]any)
		for key, value := range got {
			name := path + "." + key
			if _, ok := want[key]; !ok {
				t.Errorf("%s: missing from comparison.json",
					name)

				continue
			}
			requireKeys(t, name, value, want[key])
		}

	case []any:
		// The typed comparison reports a length mismatch.
		want, _ := want.([]any)
		for i, value := range got[:min(len(got), len(want))] {
			name := fmt.Sprintf("%s[%d]", path, i)
			requireKeys(t, name, value, want[i])
		}
	}
}

// diff reports every leaf at which got differs from want and returns the
// number of leaves it compared. Floats must match bit for bit.
func diff(t *testing.T, path string, got, want reflect.Value) int {
	t.Helper()

	var leaves int
	switch got.Kind() {
	case reflect.Struct:
		for i := range got.NumField() {
			name := path + "." + got.Type().Field(i).Name
			leaves += diff(t, name, got.Field(i), want.Field(i))
		}

	case reflect.Slice:
		if got.Len() != want.Len() {
			t.Errorf("%s: got %d entries, want %d", path,
				got.Len(), want.Len())

			return 0
		}
		for i := range got.Len() {
			name := fmt.Sprintf("%s[%d]", path, i)
			leaves += diff(t, name, got.Index(i), want.Index(i))
		}

	case reflect.Map:
		if got.Len() != want.Len() {
			t.Errorf("%s: got %d keys, want %d", path, got.Len(),
				want.Len())
		}
		for iter := got.MapRange(); iter.Next(); {
			name := fmt.Sprintf("%s[%q]", path, iter.Key())
			value := want.MapIndex(iter.Key())
			if !value.IsValid() {
				t.Errorf("%s: missing from comparison.json",
					name)

				continue
			}
			leaves += diff(t, name, iter.Value(), value)
		}

	default:
		if !got.Equal(want) {
			t.Errorf("%s: got %v, want %v", path, got, want)
		}

		return 1
	}

	return leaves
}

// TestReproducesCheckedInComparison checks every field that the Go port
// computes against the numbers the Python model wrote to comparison.json.
func TestReproducesCheckedInComparison(t *testing.T) {
	want, wantTree := loadReceipt(t)
	if want.Geometry != PinnedGeometry() {
		t.Fatalf("pinned geometry: got %+v, want %+v",
			PinnedGeometry(), want.Geometry)
	}

	got, err := Compare(PinnedGeometry())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Cases) != 4 {
		t.Fatalf("got %d cases, want 4", len(got.Cases))
	}

	leaves := diff(
		t, "comparison", reflect.ValueOf(got),
		reflect.ValueOf(want.Comparison),
	)
	if !reflect.DeepEqual(got, want.Comparison) {
		t.Error("comparison differs from comparison.json")
	}
	t.Logf("compared %d fields", leaves)

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotTree any
	if err := json.Unmarshal(encoded, &gotTree); err != nil {
		t.Fatal(err)
	}
	requireKeys(t, "comparison", gotTree, wantTree)

	// The Python model refuses a schedule smaller than the peaks of the
	// wallet trace. One page holds six events.
	for _, c := range want.Cases {
		if want.PeakScriptEvents > 6*c.PageSlots ||
			want.PeakEpochBodies > want.BodySlots {

			t.Errorf("%s/%d: declared schedule is too small",
				c.Directory, c.PageSlots)
		}
	}
}

// TestCasesCoverBothSearchesAndTiers pins the order of the reported cases.
func TestCasesCoverBothSearchesAndTiers(t *testing.T) {
	got, err := Compare(PinnedGeometry())
	if err != nil {
		t.Fatal(err)
	}

	var order []string
	for _, c := range got.Cases {
		order = append(order, fmt.Sprintf("%s/%d", c.Directory,
			c.PageSlots))
	}
	want := []string{"full/2", "full/11", "boundaries/2", "boundaries/11"}
	if !slices.Equal(order, want) {
		t.Fatalf("got cases %v, want %v", order, want)
	}
}

// TestPaperPayloadsMatchRoundedTotals checks the reconstructed payloads
// against the four totals the paper prints in kilobytes.
func TestPaperPayloadsMatchRoundedTotals(t *testing.T) {
	measuredKB := [4]float64{365.6, 853.5, 370.2, 911.4}
	for i, shape := range PaperShapes() {
		got := roundTenth(float64(shape.Up+shape.Down) / 1000)
		if got != measuredKB[i] {
			t.Errorf("shape %d: got %v KB, want %v KB", i, got,
				measuredKB[i])
		}
	}
}

// TestStripesCoverAllRowsAndReadEveryColumn checks that every layout stores
// each column once, addresses distinct cells inside its published database
// and schedules enough batch slots for its targets.
func TestStripesCoverAllRowsAndReadEveryColumn(t *testing.T) {
	result, err := Compare(PinnedGeometry())
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range result.Cases {
		model, err := Tables(
			5037, 1601, c.PageSlots, c.Directory == "boundaries",
			16,
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(model) != len(c.Skrrt.TablePlans) {
			t.Errorf("%s/%d: got %d layouts for %d tables",
				c.Directory, c.PageSlots,
				len(c.Skrrt.TablePlans), len(model))
		}

		for _, table := range model {
			checkStripes(t, table, c.Skrrt.TablePlans[table.Label])
		}
	}
}

// checkStripes checks one table's layout as described above.
func checkStripes(t *testing.T, table Table, stripes []Stripe) {
	t.Helper()

	var columns int64
	for _, stripe := range stripes {
		columns += stripe.Columns

		for _, row := range []int64{0, table.Rows - 1} {
			cells, err := PhysicalIndices(
				row, table.Rows, stripe.Columns,
			)
			if err != nil {
				t.Fatal(err)
			}

			distinct := slices.Compact(slices.Sorted(
				slices.Values(cells),
			))
			if int64(len(distinct)) != stripe.Columns {
				t.Errorf("%s: row %d reads %d distinct cells "+
					"of %d", table.Label, row,
					len(distinct), stripe.Columns)
			}
			for _, cell := range cells {
				if cell%table.Rows != row {
					t.Errorf("%s: cell %d is not in row "+
						"%d", table.Label, cell, row)
				}
			}
			if slices.Max(cells) >= stripe.PaperRows {
				t.Errorf("%s: cell %d is outside %d rows",
					table.Label, slices.Max(cells),
					stripe.PaperRows)
			}
		}

		for _, stage := range stripe.Stages {
			slots := stage.Batches32*32 + stage.Batches256*256
			if slots < stage.Targets {
				t.Errorf("%s/%s: %d batch slots for %d "+
					"targets", table.Label, stage.Stage,
					slots, stage.Targets)
			}
		}
	}
	if want := ceilDiv(table.RecordBytes, cellBytes); columns != want {
		t.Errorf("%s: stripes hold %d columns, want %d", table.Label,
			columns, want)
	}
}

// TestBatchPlan checks the cheapest batch mix around the points where the
// preferred batch size changes.
func TestBatchPlan(t *testing.T) {
	tests := []struct {
		targets  int64
		capacity int64
		small    int64
		large    int64
	}{
		{targets: 0, capacity: 1 << 24},
		{targets: 32, capacity: 1 << 24, small: 1},
		{targets: 64, capacity: 1 << 24, small: 2},
		{targets: 65, capacity: 1 << 24, large: 1},
		{targets: 288, capacity: 1 << 24, small: 1, large: 1},
		{targets: 64, capacity: 1 << 27, small: 2},
		{targets: 65, capacity: 1 << 27, large: 1},
		{targets: 1804, capacity: 1 << 27, small: 1, large: 7},
	}
	for _, test := range tests {
		plan, err := batchPlan(test.targets, test.capacity)
		if err != nil {
			t.Fatal(err)
		}
		if plan.small != test.small || plan.large != test.large {
			t.Errorf("%d targets in %d rows: got %d small and %d "+
				"large batches, want %d and %d", test.targets,
				test.capacity, plan.small, plan.large,
				test.small, test.large)
		}
	}

	if _, err := batchPlan(1, 1<<20); !errors.Is(err, ErrNoPublishedShape) {
		t.Errorf("unpublished capacity: got %v", err)
	}
	if _, err := batchPlan(-1, 1<<24); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("negative targets: got %v", err)
	}
}

// TestRoundTenth pins the rounding of answer times to values computed with
// Python's round(x, 1).
func TestRoundTenth(t *testing.T) {
	tests := []struct{ in, want float64 }{
		{0.25, 0.2},
		{0.35, 0.3},
		{0.75, 0.8},
		{2.675, 2.7},
		{1425.6000000000001, 1425.6},
		{63083.200000000004, 63083.2},
		{153095.80000000002, 153095.8},
		{-0.25, -0.2},
	}
	for _, test := range tests {
		if got := roundTenth(test.in); got != test.want {
			t.Errorf("roundTenth(%v): got %v, want %v", test.in,
				got, test.want)
		}
	}
}

// TestPhysicalIndices checks the cell addresses of a row and the rejected
// coordinates.
func TestPhysicalIndices(t *testing.T) {
	cells, err := PhysicalIndices(3, 10, 4)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{3, 13, 23, 33}; !slices.Equal(cells, want) {
		t.Errorf("got cells %v, want %v", cells, want)
	}

	last, err := PhysicalIndices(9, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{9}; !slices.Equal(last, want) {
		t.Errorf("got cells %v, want %v", last, want)
	}

	invalid := []struct {
		name                 string
		index, rows, columns int64
	}{
		{name: "negative index", index: -1, rows: 10, columns: 1},
		{name: "index past the end", index: 10, rows: 10, columns: 1},
		{name: "empty table", index: 0, rows: 0, columns: 1},
		{name: "no columns", index: 0, rows: 10, columns: 0},
		{name: "negative columns", index: 0, rows: 10, columns: -1},
	}
	for _, test := range invalid {
		cells, err := PhysicalIndices(
			test.index, test.rows, test.columns,
		)
		if !errors.Is(err, ErrInvalidInput) || cells != nil {
			t.Errorf("%s: got %v, %v", test.name, cells, err)
		}
	}
}

// TestDuetEvictionAccountingAndCapacity checks a small tree by hand.
func TestDuetEvictionAccountingAndCapacity(t *testing.T) {
	tree := Tree{Height: 4, EvictionInterval: 10, BucketRows: 40}
	if tree.Capacity() != 79 {
		t.Fatalf("got capacity %d, want 79", tree.Capacity())
	}
	table := Table{
		Label: "sample", Rows: 79, RecordBytes: 120,
		Stages: []Stage{{"read", 10, 1}},
	}

	plan, err := tableCost(table, tree, 2)
	if err != nil {
		t.Fatal(err)
	}
	if plan.BlockBytesWithID != 128 {
		t.Errorf("got %d block bytes, want 128", plan.BlockBytesWithID)
	}
	if plan.EvictionsCleanStart != 2 {
		t.Errorf("got %d clean evictions, want 2",
			plan.EvictionsCleanStart)
	}
	if plan.EvictionsAmortized != "2" {
		t.Errorf("got %q amortized evictions, want an integral 2",
			plan.EvictionsAmortized)
	}
	want := int64(32 * (240*240 + 1))
	if plan.SplitOfflineClientBytesPerEviction != want {
		t.Errorf("got %d offline bytes per eviction, want %d",
			plan.SplitOfflineClientBytesPerEviction, want)
	}

	// Seven accesses per epoch never fill an eviction interval from
	// pristine counters, yet amortize to a fraction in lowest terms.
	table.Stages = []Stage{{"read", 7, 1}}
	plan, err = tableCost(table, tree, 4)
	if err != nil {
		t.Fatal(err)
	}
	if plan.EvictionsCleanStart != 0 || plan.EvictionsAmortized != "14/5" {
		t.Errorf("got %d clean and %q amortized evictions, want 0 "+
			"and 14/5", plan.EvictionsCleanStart,
			plan.EvictionsAmortized)
	}

	table.Rows = 80
	_, err = tableCost(table, tree, 2)
	if !errors.Is(err, ErrCapacityExceeded) {
		t.Errorf("oversized table: got %v", err)
	}
}

// TestRoundHalfEven checks banker's rounding of exact rationals.
func TestRoundHalfEven(t *testing.T) {
	tests := []struct{ num, den, want int64 }{
		{0, 1, 0},
		{1, 2, 0},
		{3, 2, 2},
		{5, 2, 2},
		{7, 2, 4},
		{7, 3, 2},
		{8, 3, 3},
		{-1, 2, 0},
		{-3, 2, -2},
		{-5, 2, -2},
		{-7, 3, -2},
		{-8, 3, -3},
	}
	for _, test := range tests {
		got := roundHalfEven(big.NewRat(test.num, test.den))
		if got.Cmp(big.NewInt(test.want)) != 0 {
			t.Errorf("round(%d/%d): got %v, want %d", test.num,
				test.den, got, test.want)
		}
	}
}

// TestRejectInvalidInputs checks that input errors are returned.
func TestRejectInvalidInputs(t *testing.T) {
	stages := []Stage{{"read", 1, 1}}
	table := func(label string, rows int64) Table {
		return Table{
			Label: label, Rows: rows, RecordBytes: 64,
			Stages: stages,
		}
	}
	both := func(tables []Table, epochs int64) error {
		_, skrrtErr := PriceSkrrt(tables, epochs)
		_, duetErr := PriceDuet(tables, epochs)
		if (skrrtErr == nil) != (duetErr == nil) {
			t.Errorf("pricers disagree: %v, %v", skrrtErr, duetErr)
		}

		return errors.Join(skrrtErr, duetErr)
	}

	valid := []Table{table("a", 1), table("b", 1<<22)}
	if err := both(valid, 1); err != nil {
		t.Fatalf("valid model: %v", err)
	}

	invalid := map[string]error{
		"no epochs":       both(valid, 0),
		"duplicate label": both([]Table{valid[0], valid[0]}, 1),
		"no rows":         both([]Table{table("a", 0)}, 1),
		"negative stage": both([]Table{{
			Label: "a", Rows: 1, RecordBytes: 64,
			Stages: []Stage{{"read", -1, 1}},
		}}, 1),
	}
	_, invalid["no record bytes"] = PriceSkrrt([]Table{{
		Label: "a", Rows: 1, Stages: stages,
	}}, 1)
	_, invalid["wide record"] = PriceDuet([]Table{{
		Label: "a", Rows: 1, RecordBytes: maxRecordBytes + 1,
		Stages: stages,
	}}, 1)
	_, invalid["zero tree"] = tableCost(valid[0], Tree{}, 1)
	_, invalid["tall tree"] = tableCost(valid[0], Tree{
		Height: maxTreeHeight + 1, EvictionInterval: 1, BucketRows: 1,
	}, 1)
	_, invalid["no shards"] = Tables(0, 1601, 2, false, 16)
	_, invalid["no page slots"] = Tables(5037, 1601, 0, true, 16)
	_, invalid["zero geometry"] = Compare(Geometry{})
	for name, err := range invalid {
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	if got := (Tree{}).Capacity(); got != 0 {
		t.Errorf("zero tree holds %d rows", got)
	}

	// The largest published shape holds 2^27 cells.
	_, err := PriceSkrrt([]Table{table("a", 1<<27+1)}, 1)
	if !errors.Is(err, ErrNoPublishedShape) {
		t.Errorf("oversized Skrrt table: got %v", err)
	}

	// The narrow tree is selected up to ten million rows but holds
	// fewer, as in the Python model.
	_, err = PriceDuet([]Table{table("a", 9_000_000)}, 1)
	if !errors.Is(err, ErrCapacityExceeded) {
		t.Errorf("oversized Duet table: got %v", err)
	}
}
