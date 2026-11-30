package filterproof

import (
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"testing"
)

// TestCyclesReceipt checks the counts with direct SHA-256 calls, and those
// from before them with go-zkvm's package. The two have to hold the same
// journals. The second is a record of an older guest.
func TestCyclesReceipt(t *testing.T) {
	now := checkCycles(t, "cycles.json")
	before := checkCycles(t, "cycles-package.json")
	if !maps.Equal(now, before) {
		t.Error("the two guests gave different journals")
	}
}

// checkCycles recomputes every journal that a file records for the small
// block. For the other blocks, it checks that both builds agree, and that
// sorting and the hint give one filter. It returns the journals.
func checkCycles(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		Runs []struct {
			Build, Block, Filter, Method string
			Elements, Distinct           int
			FilterBytes                  int
			Phases                       map[string]uint64
			Total                        uint64
			Journal                      string
		}
		Rejected map[string][]string
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	if len(receipt.Runs) != 2*3*int(numKinds)*int(numMethods) {
		t.Fatalf("%d runs", len(receipt.Runs))
	}
	block, err := os.ReadFile("testdata/small.block")
	if err != nil {
		t.Fatal(err)
	}
	b, ok := ParseBlock(block)
	if !ok {
		t.Fatal("the small block is not valid")
	}
	kinds, methods := map[string]Kind{}, map[string]Method{}
	for kind := range numKinds {
		kinds[kind.String()] = kind
	}
	for method := range numMethods {
		methods[method.String()] = method
	}

	journals, filters := map[string]string{}, map[string]string{}
	seen := map[string]bool{}
	for _, r := range receipt.Runs {
		name := r.Block + ", " + r.Filter + ", " + r.Method
		if seen[r.Build+name] {
			t.Errorf("%s, %s is there twice", r.Build, name)
		}
		seen[r.Build+name] = true
		var sum uint64
		for _, cycles := range r.Phases {
			sum += cycles
		}
		// Writing the report takes the rest.
		if sum > r.Total || r.Total-sum > 50_000 {
			t.Errorf("%s: the phases take %d of %d cycles", name, sum, r.Total)
		}
		if other, ok := journals[name]; ok && other != r.Journal {
			t.Errorf("%s: the two builds differ", name)
		}
		journals[name] = r.Journal
		method := methods[r.Method]
		if method != FuseTable {
			key := r.Block + ", " + r.Filter
			got := r.Journal[2*42:]
			if other, ok := filters[key]; ok && other != got {
				t.Errorf("%s: the hint changes the filter", key)
			}
			filters[key] = got
		}
		if r.Block != "small" {
			continue
		}
		claim := honestClaim(t, block, kinds[r.Filter], method)
		journal, ok := claim.Check()
		if !ok || hex.EncodeToString(journal[:]) != r.Journal {
			t.Errorf("%s: another journal", name)
		}
		elements := b.Elements(claim.Kind)
		n, _ := GCSHint(&b.Hash, elements)
		size := len(BuildGCS(&b.Hash, elements))
		if method == FuseTable {
			size = len(claim.Fuse.Bytes())
		}
		if len(elements) != r.Elements || n != r.Distinct ||
			size != r.FilterBytes {

			t.Errorf("%s: other sizes", name)
		}
	}

	want := 0
	for method := range numMethods {
		want += len(BadClaims(method))
	}
	for _, build := range []string{"opt-z", "opt-2"} {
		if got := len(receipt.Rejected[build]); got != want {
			t.Errorf("%s refused %d bad claims, not %d", build, got, want)
		}
	}

	return journals
}
