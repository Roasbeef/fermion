package hashbench

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/roasbeef/fermion/filterproof"
	"github.com/roasbeef/fermion/filterproof/directsha"
)

// TestReceipt recomputes the small block's sums in hashes.json. Both builds
// have to give the same sums for every block, and the two lists have to
// have every method.
func TestReceipt(t *testing.T) {
	raw, err := os.ReadFile("hashes.json")
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		Runs []struct {
			Build, Block, List, Method, Sum string
			Elements                        int
		}
		Merkle []struct {
			Build, Block        string
			Transactions, Nodes int
		}
		SelfTest string
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	// The guests gave this value when the file was written. If the self
	// test changes, they have to run it again.
	test := []directsha.Node{directsha.SelfTest()}
	if got := directsha.Views(test)[0]; hex.EncodeToString(got[:]) != receipt.SelfTest {
		t.Error("the guests ran another self test: run hashes.sh")
	}
	block, err := os.ReadFile("../testdata/small.block")
	if err != nil {
		t.Fatal(err)
	}
	b, ok := filterproof.ParseBlock(block)
	if !ok {
		t.Fatal("the small block is not valid")
	}
	keys := NewKeys(&b.Hash)
	lists := map[string][][]byte{"scripts": b.Created, "outpoints": b.Spent}
	methods := map[string]Method{}
	for m := range NumMethods {
		methods[m.String()] = m
	}
	if len(receipt.Runs) != 2*3*len(lists)*int(NumMethods) ||
		len(receipt.Merkle) != 2*3 {

		t.Fatalf("%d runs and %d trees", len(receipt.Runs), len(receipt.Merkle))
	}
	sums := map[string]string{}
	seen := map[string]bool{}
	for _, r := range receipt.Runs {
		name := r.Block + ", " + r.List + ", " + r.Method
		if seen[r.Build+name] {
			t.Errorf("%s, %s is there twice", r.Build, name)
		}
		seen[r.Build+name] = true
		if other, ok := sums[name]; ok && other != r.Sum {
			t.Errorf("%s: the two builds differ", name)
		}
		sums[name] = r.Sum
		m, known := methods[r.Method]
		elements, listed := lists[r.List]
		if !known || !listed {
			t.Fatalf("unknown row %s", name)
		}
		if r.Block != "small" {
			continue
		}
		if len(elements) != r.Elements ||
			strconv.FormatUint(keys.Sum(m, elements), 16) != r.Sum {

			t.Errorf("%s: another sum", name)
		}
	}
	for _, m := range receipt.Merkle {
		if m.Block == "small" && m.Transactions != len(b.Txids) {
			t.Errorf("%s: %d transactions", m.Build, m.Transactions)
		}
	}
}
