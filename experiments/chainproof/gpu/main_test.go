package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSummary checks that the checked-in summary is what the logs give, and
// that the full chain in it is the one the native run pinned.
func TestSummary(t *testing.T) {
	got, err := summarize("runs")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("summary.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("summary.json does not match the logs: run go run ./gpu > gpu/summary.json")
	}

	var pinned struct {
		TipHeight uint32 `json:"tip_height"`
	}
	if err := readJSON("../chain.json", &pinned); err != nil {
		t.Fatal(err)
	}
	var all []summary
	if err := json.Unmarshal(got, &all); err != nil {
		t.Fatal(err)
	}
	chains := 0
	for _, s := range all {
		if s.FullChain == nil {
			continue
		}
		chains++
		if got := sha(t, "receipts/full-chain.receipt"); got != s.FullChain.FinalSHA256 {
			t.Errorf("the full-chain receipt has hash %s, not %s", got, s.FullChain.FinalSHA256)
		}
		if s.FullChain.LastHeight != pinned.TipHeight {
			t.Errorf("%s ends at %d, not %d", s.Name, s.FullChain.LastHeight, pinned.TipHeight)
		}
	}
	if chains == 0 {
		t.Error("no full chain in the summary")
	}
}

// TestTreeReceipt checks that the tree receipt is the root in its log. The
// provechain command verifies the receipt itself, which needs a host library.
func TestTreeReceipt(t *testing.T) {
	var root struct {
		Level, Index            int
		FirstHeight, LastHeight uint32
		ReceiptSHA256           string
	}
	err := readLines("runs/4090/tree/run1-w1/worker-0.jsonl", func(line []byte) error {
		return json.Unmarshal(line, &root)
	})
	if err != nil {
		t.Fatal(err)
	}
	if root.Level != 3 || root.FirstHeight != 476*2016 || root.LastHeight != 484*2016-1 {
		t.Fatalf("the last node is not the root: %+v", root)
	}
	if got := sha(t, "receipts/tree-476-483.receipt"); got != root.ReceiptSHA256 {
		t.Fatalf("the tree receipt has hash %s, not %s", got, root.ReceiptSHA256)
	}
}

func sha(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := write(path, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func TestFullChainLog(t *testing.T) {
	const sample = "2026/11/30 02:54:21.978, 50, 1000, 20.5\n"
	step := func(n, first, last string) string {
		return `{"Step":` + n + `,"FirstHeight":` + first + `,"LastHeight":` + last +
			`,"UserCycles":10,"StepSeconds":2,"Finished":"2026-11-30T00:00:0` + n + `Z"}` + "\n"
	}
	for name, tc := range map[string]struct {
		log string
		ok  bool
	}{
		"two steps":      {step("0", "1", "5") + step("1", "6", "9"), true},
		"gap in heights": {step("0", "1", "5") + step("1", "7", "9"), false},
		"missing step":   {step("0", "1", "5") + step("2", "6", "9"), false},
		"repeated step":  {step("0", "1", "5") + step("0", "1", "5"), false},
		"late start":     {step("0", "2", "5"), false},
		"torn last line": {step("0", "1", "5") + `{"Step":1,`, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, filepath.Join(dir, "steps.jsonl"), tc.log)
			put(t, filepath.Join(dir, "full-gpu.csv"), sample)
			c, err := full(dir)
			if (err == nil) != tc.ok {
				t.Fatalf("got error %v", err)
			}
			if tc.ok && (c.Steps != 2 || c.UserCycles != 20 || c.LastHeight != 9 || c.WallSeconds != 3) {
				t.Fatalf("wrong totals: %+v", c)
			}
		})
	}
	if c, err := full(t.TempDir()); c != nil || err != nil {
		t.Fatalf("a GPU without a full chain gave %v, %v", c, err)
	}
}

func TestTreeLog(t *testing.T) {
	node := func(level, index int) string {
		return fmt.Sprintf(`{"Level":%d,"Index":%d,"ProveSeconds":2}`, level, index) + "\n"
	}
	var all string
	for level, nodes := range []int{8, 4, 2, 1} {
		for index := range nodes {
			all += node(level, index)
		}
	}
	for name, tc := range map[string]struct {
		log, failed string
		ok          bool
	}{
		"complete":            {all, "0", true},
		"missing the root":    {strings.TrimSuffix(all, node(3, 0)), "0", false},
		"failed run may stop": {"", "1", true},
		"node proved twice":   {all + node(0, 0), "0", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, filepath.Join(dir, "summary.csv"), "run,workers,seconds,failed\n1,1,9.5,"+tc.failed+"\n")
			put(t, filepath.Join(dir, "run1-w1/worker-0.jsonl"), tc.log)
			put(t, filepath.Join(dir, "run1-w1/gpu.csv"), "t, 50, 1000, 20.5\n")
			runs, err := tree(dir)
			if (err == nil) != tc.ok {
				t.Fatalf("got error %v", err)
			}
			if tc.ok && tc.failed == "0" && (runs[0].Leaves != 8 || runs[0].Joins != 7 || runs[0].MeanLeafSeconds != 2) {
				t.Fatalf("wrong totals: %+v", runs[0])
			}
		})
	}
	if runs, err := tree(t.TempDir()); runs != nil || err != nil {
		t.Fatalf("a GPU without a tree gave %v, %v", runs, err)
	}
}

// TestUsage checks that a sample the GPU could not report is an error. An
// idle GPU and a missing reading must not look the same.
func TestUsage(t *testing.T) {
	for name, tc := range map[string]struct {
		csv string
		ok  bool
	}{
		"two samples":    {"t, 40, 1000, 20\nt, 60, 900, 30\n", true},
		"not available":  {"t, [N/A], 1000, 20\n", false},
		"missing column": {"t, 40, 1000\n", false},
		"no samples":     {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gpu.csv")
			put(t, path, tc.csv)
			u, err := readUsage(path)
			if (err == nil) != tc.ok {
				t.Fatalf("got error %v", err)
			}
			if want := (usage{2, 50, 1000, 25}); tc.ok && u != want {
				t.Fatalf("got %+v", u)
			}
		})
	}
}

// TestImport checks that the import copies only the logs the summary needs.
// The raw results also hold receipts and the pod's own logs.
func TestImport(t *testing.T) {
	raw, runs := t.TempDir(), t.TempDir()
	put(t, filepath.Join(raw, "pods.json"), `{
		"old": {"name": "fermion-cuda-x", "gpu": "GPU", "created": "1", "costPerHr": 9},
		"new": {"name": "fermion-cuda-x", "gpu": "GPU", "created": "2", "costPerHr": 2}}`)
	d := filepath.Join(raw, "results-x")
	put(t, filepath.Join(d, "machine.txt"),
		"Model name:   Some CPU\nCuda compilation tools, release 12.4, V12.4.131\n")
	put(t, filepath.Join(d, "setup.log"),
		"building with 32 jobs\nbuilding with 13 jobs\n\nreal\t5m26.270s\n")
	for _, f := range []string{"run1/gpu.csv", "run1/step-484.receipt", "run1/prove.log",
		"tree/run1-w1/worker-0.jsonl", "tree/run1-w1/node-3-000.receipt",
		"full/steps.jsonl", "full/full.log", "salvage/pod.tgz", "build.log"} {
		put(t, filepath.Join(d, f), "x\n")
	}
	if err := importAll(raw, runs); err != nil {
		t.Fatal(err)
	}
	var got []string
	err := filepath.Walk(runs, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(runs, path)
			got = append(got, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "x/full/steps.jsonl x/machine.json x/run1/gpu.csv x/tree/run1-w1/worker-0.jsonl"
	if strings.Join(got, " ") != want {
		t.Fatalf("imported %v", got)
	}
	var m machine
	if err := readJSON(filepath.Join(runs, "x/machine.json"), &m); err != nil {
		t.Fatal(err)
	}
	if m != (machine{"GPU", 2, "Some CPU", 13, "12.4.131", 326.27}) {
		t.Fatalf("got %+v", m)
	}
}
