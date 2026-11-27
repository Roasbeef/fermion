// The host runs each guest build in the RISC Zero executor without proving,
// checks the journal against the native statement and records the cycles.
package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/roasbeef/fermion/chainproof"
)

type run struct {
	Build         string
	GuestBytes    int
	ReadCycles    uint64
	HeaderCycles  uint64
	RootCycles    uint64
	TotalCycles   uint64
	CyclesPerHead float64
	CyclesPerNode float64
}

type receipt struct {
	Statement   string
	FirstHeight int
	LastHeight  int
	Headers     int
	Journal     string
	Executor    string
	GoZKVM      string
	TinyGo      string
	Proved      bool
	Runs        []run
}

var line = regexp.MustCompile(
	`read=(\d+) headers=(\d+) root=(\d+) total=(\d+) journal=([0-9a-f]+)`)

func main() {
	r0vm := flag.String("r0vm", "r0vm", "RISC Zero executor binary")
	fixture := flag.String("fixture", "testdata/epoch-484-headers.bin", "epoch headers")
	out := flag.String("out", "", "receipt path")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	flag.Parse()

	headers, err := os.ReadFile(*fixture)
	check(err)
	native, ok := chainproof.CheckRun(headers)
	if !ok {
		log.Fatal("the native statement rejects the fixture")
	}
	version, err := exec.Command(*r0vm, "--version").Output()
	check(err)

	result := receipt{
		Statement:   "linked headers at one compact target, with a Merkle root",
		FirstHeight: 975_744,
		LastHeight:  977_759,
		Headers:     len(headers) / chainproof.HeaderSize,
		Journal:     hex.EncodeToString(native[:]),
		Executor:    strings.TrimSpace(string(version)),
		GoZKVM:      *zkvm,
		TinyGo:      *tinygo,
	}
	for _, arg := range flag.Args() {
		build, path, found := strings.Cut(arg, "=")
		if !found {
			log.Fatalf("want BUILD=GUEST, got %q", arg)
		}
		guest, err := os.ReadFile(path)
		check(err)
		cmd := exec.Command(*r0vm, "--elf", path, "--initial-input", *fixture)
		cmd.Env = append(os.Environ(), "RISC0_DEV_MODE=1")
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		check(cmd.Run())
		m := line.FindStringSubmatch(stdout.String())
		if m == nil {
			log.Fatalf("%s: no cycle line in %q", build, stdout.String())
		}
		if m[5] != result.Journal {
			log.Fatalf("%s: guest journal %s differs from native", build, m[5])
		}
		r := run{Build: build, GuestBytes: len(guest)}
		for i, field := range []*uint64{
			&r.ReadCycles, &r.HeaderCycles, &r.RootCycles, &r.TotalCycles,
		} {
			*field, err = strconv.ParseUint(m[i+1], 10, 64)
			check(err)
		}
		r.CyclesPerHead = float64(r.HeaderCycles) / float64(result.Headers)
		r.CyclesPerNode = float64(r.RootCycles) / float64(result.Headers-1)
		result.Runs = append(result.Runs, r)
		fmt.Printf("%s: headers %d (%.0f each), root %d (%.0f per node), total %d\n",
			build, r.HeaderCycles, r.CyclesPerHead, r.RootCycles,
			r.CyclesPerNode, r.TotalCycles)
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	if *out != "" {
		check(os.WriteFile(*out, append(encoded, '\n'), 0o644))
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
