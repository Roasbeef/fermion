// The run command counts each hash in the RISC Zero executor, without
// proving, and stops if a guest and the native code disagree.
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

	"github.com/roasbeef/fermion/filterproof"
	"github.com/roasbeef/fermion/filterproof/directsha"
	"github.com/roasbeef/fermion/filterproof/hashbench"
)

// run is what one method takes for every element of one list, with
// repeats. Net leaves out the empty loop.
type run struct {
	Build, Block, List, Method string
	Elements, Bytes            int
	Cycles                     uint64
	CyclesPerElement           float64
	NetCyclesPerElement        float64
	Sum                        string
}

// merkle is what the block's whole Merkle tree takes in two ways. Both
// roots have to equal the header's.
type merkle struct {
	Build, Block                  string
	Transactions, Nodes           int
	PackageCycles, DirectCycles   uint64
	PackagePerNode, DirectPerNode float64
}

type receipt struct {
	Executor, GoZKVM, TinyGo string
	Proved                   bool
	Blocks                   map[string]string
	Runs                     []run
	Merkle                   []merkle

	// SelfTest is directsha's self test, which gave the same hash in every
	// guest. The run stops if one differs.
	SelfTest string
}

func main() {
	r0vm := flag.String("r0vm", "r0vm", "RISC Zero executor binary")
	dir := flag.String("blocks", "", "directory of NAME.block files without witnesses")
	out := flag.String("out", "", "receipt path")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	flag.Parse()
	if *dir == "" || flag.NArg() == 0 {
		log.Fatal("usage: run -blocks DIR [flags] BUILD=GUEST...")
	}
	version, err := exec.Command(*r0vm, "--version").Output()
	check(err)
	result := receipt{
		Executor: strings.TrimSpace(string(version)), GoZKVM: *zkvm,
		TinyGo: *tinygo, Blocks: map[string]string{},
	}
	tmp, err := os.MkdirTemp("", "hashbench")
	check(err)
	defer os.RemoveAll(tmp)
	for _, arg := range flag.Args() {
		build, guest, found := strings.Cut(arg, "=")
		if !found {
			log.Fatalf("want BUILD=GUEST, got %q", arg)
		}
		for _, name := range []string{"small", "median", "large"} {
			raw, err := os.ReadFile(filepath.Join(*dir, name+".block"))
			check(err)
			b, ok := filterproof.ParseBlock(raw)
			if !ok {
				log.Fatalf("%s is not a valid block", name)
			}
			hash := b.Hash
			slices.Reverse(hash[:])
			result.Blocks[name] = hex.EncodeToString(hash[:])
			var empty []run
			for m := hashbench.Nothing; m < hashbench.NumMethods; m++ {
				runs, tree := count(*r0vm, guest, tmp, raw, b, m)
				if m == hashbench.Nothing {
					empty = runs
					tree.Build, tree.Block = build, name
					result.Merkle = append(result.Merkle, *tree)
					fmt.Printf("%s %-6s merkle: package %.1f, direct %.1f cycles per node\n",
						build, name, tree.PackagePerNode, tree.DirectPerNode)
				}
				for i, r := range runs {
					r.Build, r.Block = build, name
					r.NetCyclesPerElement = float64(r.Cycles-empty[i].Cycles) /
						float64(r.Elements)
					result.Runs = append(result.Runs, r)
					fmt.Printf("%s %-6s %-9s %-20s %7.1f cycles each, %7.1f net\n",
						build, name, r.List, r.Method, r.CyclesPerElement,
						r.NetCyclesPerElement)
				}
			}
		}
	}
	test := []directsha.Node{directsha.SelfTest()}
	result.SelfTest = hex.EncodeToString(directsha.Views(test)[0][:])
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	if *out != "" {
		check(os.WriteFile(*out, append(encoded, '\n'), 0o644))
	}
}

// count runs one method in the guest and compares its sums with the native
// ones.
func count(
	r0vm, guest, tmp string, raw []byte, b *filterproof.Block,
	m hashbench.Method,
) ([]run, *merkle) {

	input := binary.LittleEndian.AppendUint32(nil, uint32(m))
	input = binary.LittleEndian.AppendUint32(input, uint32(len(raw)))
	path := filepath.Join(tmp, "input")
	check(os.WriteFile(path, append(input, raw...), 0o600))
	cmd := exec.Command(r0vm, "--elf", guest, "--initial-input", path)
	cmd.Env = append(os.Environ(), "RISC0_DEV_MODE=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("%v: executor: %v: %.500s", m, err, stderr.String())
	}

	keys := hashbench.NewKeys(&b.Hash)
	fields := strings.Fields(stdout.String())
	lists := []struct {
		name     string
		elements [][]byte
	}{{"scripts", b.Created}, {"outpoints", b.Spent}}
	want := len(lists)
	if m == hashbench.Nothing {
		want += 2
	}
	if len(fields) != want {
		log.Fatalf("%v: unexpected guest output %q", m, stdout.String())
	}
	var out []run
	for i, list := range lists {
		values, found := strings.CutPrefix(fields[i], list.name+"=")
		parts := strings.Split(values, ",")
		if !found || len(parts) != 3 {
			log.Fatalf("%v: unexpected guest output %q", m, stdout.String())
		}
		cycles, err := strconv.ParseUint(parts[0], 10, 64)
		check(err)
		sum := strconv.FormatUint(keys.Sum(m, list.elements), 16)
		first := strconv.FormatUint(keys.Sum(m, list.elements[:1]), 16)
		if parts[1] != sum || parts[2] != first {
			log.Fatalf("%v, %s: the guest gives %v, not %s and %s",
				m, list.name, parts[1:], sum, first)
		}
		r := run{
			List: list.name, Method: m.String(),
			Elements: len(list.elements), Cycles: cycles, Sum: sum,
			CyclesPerElement: float64(cycles) / float64(len(list.elements)),
		}
		for _, e := range list.elements {
			r.Bytes += len(e)
		}
		out = append(out, r)
	}
	if m != hashbench.Nothing {
		return out, nil
	}

	values, found := strings.CutPrefix(fields[len(lists)], "merkle=")
	parts := strings.Split(values, ",")
	root := hex.EncodeToString(raw[36:68])
	if !found || len(parts) != 4 || parts[2] != root || parts[3] != root {
		log.Fatalf("the guest's Merkle roots are %q, not %s", values, root)
	}
	test := []directsha.Node{directsha.SelfTest()}
	native := hex.EncodeToString(directsha.Views(test)[0][:])
	if got := fields[len(lists)+1]; got != "selftest="+native {
		log.Fatalf("directsha's self test gives %s, not %s", got, native)
	}
	tree := &merkle{Transactions: len(b.Txids)}
	for n := len(b.Txids); n > 1; {
		n = (n + 1) / 2
		tree.Nodes += n
	}
	var err error
	tree.PackageCycles, err = strconv.ParseUint(parts[0], 10, 64)
	check(err)
	tree.DirectCycles, err = strconv.ParseUint(parts[1], 10, 64)
	check(err)
	tree.PackagePerNode = float64(tree.PackageCycles) / float64(tree.Nodes)
	tree.DirectPerNode = float64(tree.DirectCycles) / float64(tree.Nodes)

	return out, tree
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
