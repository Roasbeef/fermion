package filterproof

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The image IDs of the two guests that were proved. The package guest is
// from commit 4c3bd5d, with go-zkvm's SHA-256 package. The direct guest
// calls the accelerator through directsha.
var provedImages = map[string]string{
	"package": "91500b678aa767101604502d83b0d433474e48432d34bde88bf2cced033a9302",
	"direct":  "802ac98b1689fe76506dba611f6e89b8a0afad38eacbc3acc5245e081e69dd7b",
}

type proofRecord struct {
	Guest, ImageID, Filter, Method string
	Proofs                         []struct {
		Block, Journal, ReceiptSHA256 string
		UserCycles                    uint64
		Segments                      uint32
		ProveSeconds                  float64
		ReceiptBytes                  int
	}
}

func readProofs(t *testing.T, path string) proofRecord {
	t.Helper()
	var r proofRecord
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if provedImages[r.Guest] == "" || r.ImageID != provedImages[r.Guest] ||
		r.Filter != "A" || r.Method != "sort hint" {

		t.Fatalf("%s is for %s, %s, %s", path, r.Guest, r.ImageID, r.Method)
	}

	return r
}

// TestProofs checks the stored records of the proofs. It does not verify a
// proof. The prove command does that, with a host library. Each run's
// journals have to be the ones that the executor gave, and for the small
// block the one that the native code gives. Each proof has to be in the log
// of its check on the local machine.
func TestProofs(t *testing.T) {
	var cycles struct {
		Runs []struct{ Build, Block, Filter, Method, Journal string }
	}
	raw, err := os.ReadFile("cycles.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cycles); err != nil {
		t.Fatal(err)
	}
	journals := map[string]string{}
	for _, r := range cycles.Runs {
		if r.Build == "opt-2" && r.Filter == "A" && r.Method == "sort hint" {
			journals[r.Block] = r.Journal
		}
	}
	block, err := os.ReadFile("testdata/small.block")
	if err != nil {
		t.Fatal(err)
	}
	claim := honestClaim(t, block, Outpoints, SortHint)
	journal, ok := claim.Check()
	if !ok || hex.EncodeToString(journal[:]) != journals["small"] {
		t.Fatal("another journal for the small block")
	}

	paths, err := filepath.Glob("proofs/4090/*/proofs.json")
	if err != nil {
		t.Fatal(err)
	}
	stored := 0
	counts := map[string]uint64{}
	runs := map[string]int{}
	for _, path := range append(paths, "proofs/m4max/proofs.json") {
		r := readProofs(t, path)
		rented := strings.HasPrefix(path, "proofs/4090/")
		if rented {
			runs[r.Guest]++
			if len(r.Proofs) != 3 {
				t.Errorf("%s has %d proofs", path, len(r.Proofs))
			}
		}
		for _, p := range r.Proofs {
			name := r.Guest + ", " + p.Block
			if p.Journal != journals[p.Block] || p.ProveSeconds <= 0 ||
				p.Segments == 0 || p.ReceiptBytes == 0 {

				t.Errorf("%s: bad record for %s", path, name)
			}
			if other, ok := counts[name]; ok && other != p.UserCycles {
				t.Errorf("%s: %s takes other cycles", path, name)
			}
			counts[name] = p.UserCycles
			if !rented {
				continue
			}
			log, err := os.ReadFile(filepath.Join(filepath.Dir(path), "local-verify.log"))
			if err != nil {
				t.Fatal(err)
			}
			want := "verified " + name + ": image=" + r.ImageID
			found := false
			for _, line := range strings.Split(string(log), "\n") {
				found = found || strings.HasPrefix(line, want) &&
					strings.HasSuffix(line, "8 forgeries rejected")
			}
			if !found {
				t.Errorf("%s: %s was not verified locally", path, name)
			}

			// Only run 2's receipts are stored. Each one is beside its
			// record.
			raw, err := os.ReadFile(
				filepath.Join(filepath.Dir(path), p.Block+".receipt"),
			)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			stored++
			sum := sha256.Sum256(raw)
			if hex.EncodeToString(sum[:]) != p.ReceiptSHA256 {
				t.Errorf("%s: the %s receipt is another one", path, p.Block)
			}
		}
	}
	if runs["package"] != 3 || runs["direct"] != 3 {
		t.Errorf("the runs are %v, not three of each", runs)
	}
	if stored != 3 {
		t.Errorf("%d stored receipts, not three", stored)
	}
}
