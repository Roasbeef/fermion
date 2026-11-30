// The host runs each guest build in the RISC Zero executor without proving,
// checks the journal against the native statement and records the cycles.
// With -step it counts the full header step in place of the reduced run.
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

// stepRun and stepReceipt record the full header step.
type stepRun struct {
	Build                string
	GuestBytes           int
	ReadCycles           uint64
	StepCycles           uint64
	VerifyCycles         uint64
	TotalCycles          uint64
	CyclesPerHeader      float64
	HaltedWithoutJournal []string
}

type stepReceipt struct {
	Statement    string
	AnchorHeight uint32
	LastHeight   uint32
	Headers      int
	StartDigest  string
	Journal      string
	Executor     string
	GoZKVM       string
	TinyGo       string
	Proved       bool
	Runs         []stepRun
}

var stepLine = regexp.MustCompile(
	`read=(\d+) step=(\d+) verify=(\d+) total=(\d+) journal=([0-9a-f]+)`)

func main() {
	r0vm := flag.String("r0vm", "r0vm", "RISC Zero executor binary")
	fixture := flag.String("fixture", "testdata/epoch-484-headers.bin", "epoch headers")
	out := flag.String("out", "", "receipt path")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	step := flag.Bool("step", false, "count the full header step")
	context := flag.String("context", "testdata/epoch-484-context.bin", "anchor context headers")
	chain := flag.String("chain", "chain.json", "receipt holding the anchor's chainwork")
	flag.Parse()

	headers, err := os.ReadFile(*fixture)
	check(err)
	if *step {
		countStep(*r0vm, *context, *chain, *out, *zkvm, *tinygo, headers)
		return
	}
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

// countStep runs the step guest as a first step on epoch 484 from the anchor
// before it, then on inputs the statement rejects. A step with a predecessor
// needs a receipt, so the prove command counts that one. The image ID here is
// a placeholder: a first step only copies it.
func countStep(r0vm, context, chain, out, zkvm, tinygo string, headers []byte) {
	raw, err := os.ReadFile(chain)
	check(err)
	var pinned struct {
		Anchor struct {
			Height    uint32 `json:"height"`
			Work      string `json:"chainwork"`
			EpochTime uint32 `json:"epoch_first_timestamp"`
		} `json:"epoch_484_anchor"`
	}
	check(json.Unmarshal(raw, &pinned))
	work, err := hex.DecodeString(pinned.Anchor.Work)
	check(err)
	contextHeaders, err := os.ReadFile(context)
	check(err)
	anchor, ok := chainproof.Anchor(
		contextHeaders, pinned.Anchor.Height, pinned.Anchor.EpochTime,
		[32]byte(work),
	)
	if !ok {
		log.Fatal("the context headers do not link")
	}
	start := anchor.Encode(nil)
	image := [32]byte{1}
	native, ok := chainproof.CheckFirst(image, start, headers)
	if !ok {
		log.Fatal("the native statement rejects the fixture")
	}
	version, err := exec.Command(r0vm, "--version").Output()
	check(err)
	dir, err := os.MkdirTemp("", "chainproof-step")
	check(err)
	defer os.RemoveAll(dir)

	// Each rejected input changes the starting state or one header.
	type change func(s *chainproof.State, h []byte)
	rejected := []struct {
		name   string
		change change
	}{
		{"another tip", func(s *chainproof.State, h []byte) { s.Tip[0] ^= 1 }},
		{"epoch start ten minutes late", func(s *chainproof.State, h []byte) {
			s.EpochTime += 600
		}},
		{"median equal to the timestamp", func(s *chainproof.State, h []byte) {
			first := binary.LittleEndian.Uint32(h[68:72])
			for i := range s.Times {
				if uint32(i) != s.Height%chainproof.MedianSpan {
					s.Times[i] = first
				}
			}
		}},
		{"chainwork overflow", func(s *chainproof.State, h []byte) {
			for i := range s.Work {
				s.Work[i] = 0xff
			}
		}},
		{"invalid proof of work", func(s *chainproof.State, h []byte) {
			copy(h[76:80], []byte{0, 0, 0, 0})
		}},
		{"retarget substitution", func(s *chainproof.State, h []byte) {
			copy(h[72:74], []byte{0xff, 0xff})
		}},
		{"timestamp of one", func(s *chainproof.State, h []byte) {
			copy(h[68:72], []byte{1, 0, 0, 0})
		}},
	}

	digest := anchor.Digest()
	result := stepReceipt{
		Statement: "first header step: link, version, retarget, median " +
			"time past, proof of work, chainwork and header commitment",
		AnchorHeight: anchor.Height,
		LastHeight:   anchor.Height + uint32(len(headers)/chainproof.HeaderSize),
		Headers:      len(headers) / chainproof.HeaderSize,
		StartDigest:  hex.EncodeToString(digest[:]),
		Journal:      hex.EncodeToString(native),
		Executor:     strings.TrimSpace(string(version)),
		GoZKVM:       zkvm,
		TinyGo:       tinygo,
	}
	input := func(name string, state []byte, run []byte) string {
		data := binary.LittleEndian.AppendUint32(nil, 0)
		data = binary.LittleEndian.AppendUint32(data, uint32(len(state)))
		data = binary.LittleEndian.AppendUint32(
			data, uint32(len(run)/chainproof.HeaderSize),
		)
		data = append(append(append(data, image[:]...), state...), run...)
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, data, 0o600))
		return path
	}
	execute := func(guest, path string) (string, error) {
		cmd := exec.Command(r0vm, "--elf", guest, "--initial-input", path)
		cmd.Env = append(os.Environ(), "RISC0_DEV_MODE=1")
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		err := cmd.Run()
		return stdout.String(), err
	}
	for _, arg := range flag.Args() {
		build, path, found := strings.Cut(arg, "=")
		if !found {
			log.Fatalf("want BUILD=GUEST, got %q", arg)
		}
		guest, err := os.ReadFile(path)
		check(err)
		stdout, err := execute(path, input("valid", start, headers))
		check(err)
		m := stepLine.FindStringSubmatch(stdout)
		if m == nil {
			log.Fatalf("%s: no cycle line in %q", build, stdout)
		}
		if m[5] != result.Journal {
			log.Fatalf("%s: guest journal %s differs from native", build, m[5])
		}
		r := stepRun{Build: build, GuestBytes: len(guest)}
		for i, field := range []*uint64{
			&r.ReadCycles, &r.StepCycles, &r.VerifyCycles,
			&r.TotalCycles,
		} {
			*field, err = strconv.ParseUint(m[i+1], 10, 64)
			check(err)
		}
		r.CyclesPerHeader = float64(r.StepCycles) / float64(result.Headers)
		for _, c := range rejected {
			state, run := anchor, bytes.Clone(headers)
			c.change(&state, run)
			encoded := state.Encode(nil)
			if _, ok := chainproof.CheckFirst(image, encoded, run); ok {
				log.Fatalf("the native statement accepts %s", c.name)
			}
			// The executor exits cleanly when a guest halts with
			// status 1. A rejecting guest prints nothing: an
			// accepting one prints its journal and a panicking
			// one prints the panic.
			stdout, err := execute(path, input("invalid", encoded, run))
			check(err)
			if stdout != "" {
				log.Fatalf("%s: %s did not halt quietly: %q",
					build, c.name, stdout)
			}
			r.HaltedWithoutJournal = append(r.HaltedWithoutJournal, c.name)
		}
		result.Runs = append(result.Runs, r)
		fmt.Printf("%s: step %d (%.0f per header), total %d, rejected %d inputs\n",
			build, r.StepCycles, r.CyclesPerHeader, r.TotalCycles,
			len(r.HaltedWithoutJournal))
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	if out != "" {
		check(os.WriteFile(out, append(encoded, '\n'), 0o644))
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
