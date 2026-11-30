// The host runs each guest build in the RISC Zero executor, without
// proving. It counts cycles for every filter, method and block, and checks
// each journal against the native one. It also checks that the guest
// refuses each bad claim.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/roasbeef/fermion/filterproof"
)

// run holds the cycle counts for one claim. Phases add up to less than
// Total, because writing the report takes cycles that belong to no phase.
// The last phase, hash, covers the filter's hash and the journal.
type run struct {
	Build, Block, Filter, Method string
	Elements, Distinct           int
	FilterBytes                  int
	Phases                       map[string]uint64
	Total                        uint64
	Journal                      string
}

type blockInfo struct {
	Name          string
	Hash          string
	StrippedBytes int
	Transactions  int
	Created       int
	Spent         int
}

type receipt struct {
	Statement string
	Executor  string
	GoZKVM    string
	TinyGo    string
	Proved    bool
	Blocks    []blockInfo
	Runs      []run

	// Rejected lists the bad claims that each build refused, by halting
	// without a journal. Each one ran for every filter that its method
	// can use, on the first block.
	Rejected map[string][]string
}

var (
	kinds = []filterproof.Kind{
		filterproof.CreatedOnly, filterproof.Outpoints,
		filterproof.Txids, filterproof.OutsideTxids,
	}
	methods = []filterproof.Method{
		filterproof.Sort, filterproof.SortHint, filterproof.FuseTable,
	}
)

func main() {
	r0vm := flag.String("r0vm", "r0vm", "RISC Zero executor binary")
	dir := flag.String("blocks", "", "directory of NAME.block files without witnesses")
	names := flag.String("names", "small,median,large", "blocks to use, in order")
	out := flag.String("out", "", "receipt path")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	workers := flag.Int("workers", 4, "executors to run at once")
	flag.Parse()
	if *dir == "" || flag.NArg() == 0 {
		log.Fatal("usage: host -blocks DIR [flags] BUILD=GUEST...")
	}
	version, err := exec.Command(*r0vm, "--version").Output()
	check(err)
	result := receipt{
		Statement: "a block's filter: parse, txids, Merkle root, elements " +
			"and a sorted, hinted or fuse filter",
		Executor: strings.TrimSpace(string(version)), GoZKVM: *zkvm,
		TinyGo: *tinygo, Rejected: map[string][]string{},
	}
	tmp, err := os.MkdirTemp("", "filterproof")
	check(err)
	defer os.RemoveAll(tmp)

	type block struct {
		name string
		raw  []byte
	}
	var blocks []block
	for _, name := range strings.Split(*names, ",") {
		raw, err := os.ReadFile(filepath.Join(*dir, name+".block"))
		check(err)
		b, ok := filterproof.ParseBlock(raw)
		if !ok {
			log.Fatalf("%s is not a valid block", name)
		}
		blocks = append(blocks, block{name, raw})
		hash := b.Hash
		slices.Reverse(hash[:])
		result.Blocks = append(result.Blocks, blockInfo{
			Name: name, Hash: hex.EncodeToString(hash[:]),
			StrippedBytes: len(raw), Transactions: len(b.Txids),
			Created: len(b.Created), Spent: len(b.Spent),
		})
	}

	// Every job has its own place in the results, so the order in which
	// they finish does not change the receipt.
	var jobs []func() error
	for _, arg := range flag.Args() {
		build, guest, found := strings.Cut(arg, "=")
		if !found {
			log.Fatalf("want BUILD=GUEST, got %q", arg)
		}
		for _, b := range blocks {
			for _, kind := range kinds {
				for _, method := range methods {
					at := len(result.Runs)
					result.Runs = append(result.Runs, run{})
					jobs = append(jobs, func() error {
						r, err := count(*r0vm, guest, tmp, b.raw, kind, method)
						r.Build, r.Block = build, b.name
						result.Runs[at] = r
						return err
					})
				}
			}
		}
		for _, method := range methods {
			for name := range filterproof.BadClaims(method) {
				result.Rejected[build] = append(
					result.Rejected[build], method.String()+": "+name,
				)
			}
		}
		slices.Sort(result.Rejected[build])
		for _, kind := range kinds {
			for _, method := range methods {
				for name, change := range filterproof.BadClaims(method) {
					jobs = append(jobs, func() error {
						return refuse(
							*r0vm, guest, tmp, blocks[0].raw, kind, method,
							name, change,
						)
					})
				}
			}
		}
	}
	check(runAll(jobs, *workers))
	for _, r := range result.Runs {
		fmt.Printf("%s %s %s, %s: %d cycles\n",
			r.Build, r.Block, r.Filter, r.Method, r.Total)
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	if *out != "" {
		check(os.WriteFile(*out, append(encoded, '\n'), 0o644))
	}
}

// runAll runs the jobs, a few at a time, and returns the first error.
func runAll(jobs []func() error, workers int) error {
	queue := make(chan func() error)
	failures := make(chan error, len(jobs))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range queue {
				failures <- job()
			}
		}()
	}
	for _, job := range jobs {
		queue <- job
	}
	close(queue)
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			return err
		}
	}

	return nil
}

// count runs a valid claim.
func count(
	r0vm, guest, tmp string, raw []byte, kind filterproof.Kind,
	method filterproof.Method,
) (run, error) {

	r := run{
		Filter: kind.String(), Method: method.String(),
		Phases: map[string]uint64{},
	}
	claim, ok := filterproof.NewClaim(raw, kind, method)
	if !ok {
		return r, fmt.Errorf("no claim for %v, %v", kind, method)
	}
	native, ok := claim.Check()
	if !ok {
		return r, fmt.Errorf("the native check rejects %v, %v", kind, method)
	}
	b, _ := filterproof.ParseBlock(raw)
	elements := b.Elements(kind)
	r.Elements = len(elements)
	r.Distinct, _ = filterproof.GCSHint(&b.Hash, elements)
	if method == filterproof.FuseTable {
		r.FilterBytes = len(claim.Fuse.Bytes())
	} else {
		r.FilterBytes = len(filterproof.BuildGCS(&b.Hash, elements))
	}

	stdout, err := execute(r0vm, guest, tmp, &claim)
	if err != nil {
		return r, err
	}
	r.Journal = hex.EncodeToString(native[:])
	fields := strings.Fields(stdout)
	for _, field := range fields {
		name, value, _ := strings.Cut(field, "=")
		if name == "journal" {
			if value != r.Journal {
				return r, fmt.Errorf("%v, %v: the guest's journal is %s, not %s",
					kind, method, value, r.Journal)
			}
			continue
		}
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return r, fmt.Errorf("unexpected guest output %q", stdout)
		}
		if _, twice := r.Phases[name]; twice {
			return r, fmt.Errorf("the guest reports %s twice", name)
		}
		if name == "total" {
			r.Total = n
		} else {
			r.Phases[name] = n
		}
	}
	if r.Total == 0 || !strings.HasPrefix(fields[len(fields)-1], "journal=") {
		return r, fmt.Errorf("unexpected guest output %q", stdout)
	}

	return r, nil
}

// refuse runs a bad claim. The executor exits cleanly when a guest halts
// with status 1. A guest that refuses a claim prints nothing. One that
// accepts it prints its journal, and one that panics prints the panic.
func refuse(
	r0vm, guest, tmp string, raw []byte, kind filterproof.Kind,
	method filterproof.Method, name string, change func(*filterproof.Claim),
) error {

	claim, ok := filterproof.NewClaim(raw, kind, method)
	if !ok {
		return fmt.Errorf("no claim for %v, %v", kind, method)
	}
	change(&claim)
	if _, ok := claim.Check(); ok {
		return fmt.Errorf("the native check accepts %s", name)
	}
	stdout, err := execute(r0vm, guest, tmp, &claim)
	if err != nil {
		return err
	}
	if stdout != "" {
		return fmt.Errorf("%v, %v: %s did not halt quietly: %q",
			kind, method, name, stdout)
	}

	return nil
}

// execute runs the guest on a claim and returns what it prints.
func execute(
	r0vm, guest, tmp string, c *filterproof.Claim,
) (string, error) {

	var input []byte
	for _, v := range []int{
		int(c.Kind), int(c.Method), len(c.Block), len(c.Fuse.Positions),
		len(c.Fuse.Table), c.Fuse.N, int(c.Fuse.Counter),
	} {
		input = binary.LittleEndian.AppendUint32(input, uint32(v))
	}
	input = append(input, c.Block...)
	for _, at := range c.Fuse.Positions {
		input = binary.LittleEndian.AppendUint32(input, at)
	}
	input = append(input, c.Fuse.Table...)
	f, err := os.CreateTemp(tmp, "input")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(input)
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return "", err
	}
	cmd := exec.Command(r0vm, "--elf", guest, "--initial-input", f.Name())
	cmd.Env = append(os.Environ(), "RISC0_DEV_MODE=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("executor: %w: %.500s", err, stderr.String())
	}

	return stdout.String(), nil
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
