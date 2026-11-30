// The gpu command summarizes the proofs made on rented GPUs. Everything it
// prints is computed from the logs under runs, so the summary can be
// rebuilt and checked without a GPU.
//
// With -import it first copies those logs from a directory of raw results.
// Each GPU's files are in results-NAME there, and pods.json gives the
// prices. It leaves out pod IDs, addresses and receipts.
package main

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// machine describes the rented machine. The import reads it from the pod's
// own logs and the price that RunPod reported for it.
type machine struct {
	GPU string
	// HourlyUSD is the price of the GPU. Storage costs more.
	HourlyUSD float64
	CPU       string
	// BuildJobs is the container's CPU limit, rounded down.
	BuildJobs    int
	CUDA         string
	BuildSeconds float64
}

// usage summarizes the one-second or five-second samples of one run.
type usage struct {
	Samples           int
	MeanGPUPercent    float64
	PeakGPUMemoryMiB  float64
	MeanGPUPowerWatts float64
}

// threeProofs is one run of compose-cuda.sh. The proofs are epoch 483,
// epoch 484 on its own, and epoch 484 joined to epoch 483.
type threeProofs struct {
	ProveSeconds []float64
	GPU          usage
}

// treeRun is one tree of eight epochs, shared by some workers on one GPU.
type treeRun struct {
	Run, Workers, FailedWorkers int
	WallSeconds                 float64
	Leaves, Joins               int
	MeanLeafSeconds             float64
	MeanJoinSeconds             float64
	GPU                         usage
}

// fullChain is the proof of every header, one step at a time.
type fullChain struct {
	Steps             int
	LastHeight        uint32
	UserCycles        uint64
	WallSeconds       float64
	StepSeconds       float64
	MeanStepSeconds   float64
	CyclesPerSecond   float64
	FinalReceiptBytes int
	FinalSHA256       string
	GPU               usage
}

type summary struct {
	Name    string
	Machine machine
	// MeanJoinedSeconds is the mean of the joined proofs, the last proof
	// of each run.
	MeanJoinedSeconds float64
	ThreeProofs       []threeProofs
	Tree              []treeRun  `json:",omitempty"`
	FullChain         *fullChain `json:",omitempty"`
}

func main() {
	raw := flag.String("import", "", "directory of raw results to import first")
	runs := flag.String("runs", "runs", "directory of imported logs")
	flag.Parse()
	if *raw != "" {
		check(importAll(*raw, *runs))
	}
	out, err := summarize(*runs)
	check(err)
	_, err = os.Stdout.Write(out)
	check(err)
}

// summarize returns the summary of every directory under runs.
func summarize(runs string) ([]byte, error) {
	entries, err := os.ReadDir(runs)
	if err != nil {
		return nil, err
	}
	var all []summary
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		s, err := one(filepath.Join(runs, e.Name()), e.Name())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		all = append(all, s)
	}
	out, err := json.MarshalIndent(all, "", "  ")
	return append(out, '\n'), err
}

func one(dir, name string) (summary, error) {
	s := summary{Name: name}
	if err := readJSON(filepath.Join(dir, "machine.json"), &s.Machine); err != nil {
		return s, err
	}
	for n := 1; n <= 3; n++ {
		var m struct {
			Proofs []struct{ ProveSeconds float64 }
		}
		run := filepath.Join(dir, fmt.Sprintf("run%d", n))
		if err := readJSON(filepath.Join(run, "compose.json"), &m); err != nil {
			return s, err
		}
		if len(m.Proofs) != 3 {
			return s, fmt.Errorf("run %d has %d proofs", n, len(m.Proofs))
		}
		p := threeProofs{}
		for _, proof := range m.Proofs {
			p.ProveSeconds = append(p.ProveSeconds, round(proof.ProveSeconds))
		}
		s.MeanJoinedSeconds += m.Proofs[2].ProveSeconds / 3
		var err error
		if p.GPU, err = readUsage(filepath.Join(run, "gpu.csv")); err != nil {
			return s, err
		}
		s.ThreeProofs = append(s.ThreeProofs, p)
	}
	s.MeanJoinedSeconds = round(s.MeanJoinedSeconds)
	var err error
	if s.Tree, err = tree(filepath.Join(dir, "tree")); err != nil {
		return s, err
	}
	s.FullChain, err = full(filepath.Join(dir, "full"))
	return s, err
}

// tree reads the tree runs, or returns nothing if the GPU had none.
func tree(dir string) ([]treeRun, error) {
	f, err := os.Open(filepath.Join(dir, "summary.csv"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	var out []treeRun
	for _, row := range rows[1:] {
		var r treeRun
		for i, v := range []*int{&r.Run, &r.Workers, nil, &r.FailedWorkers} {
			if v == nil {
				r.WallSeconds, err = strconv.ParseFloat(row[i], 64)
			} else {
				*v, err = strconv.Atoi(row[i])
			}
			if err != nil {
				return nil, err
			}
		}
		run := filepath.Join(dir, fmt.Sprintf("run%d-w%d", r.Run, r.Workers))
		seen := map[[2]int]bool{}
		for w := range r.Workers {
			err := readLines(filepath.Join(run, fmt.Sprintf("worker-%d.jsonl", w)),
				func(line []byte) error {
					var n struct {
						Level, Index int
						ProveSeconds float64
					}
					if err := json.Unmarshal(line, &n); err != nil {
						return err
					}
					if seen[[2]int{n.Level, n.Index}] {
						return errors.New("a node was proved twice")
					}
					seen[[2]int{n.Level, n.Index}] = true
					if n.Level == 0 {
						r.Leaves++
						r.MeanLeafSeconds += n.ProveSeconds
					} else {
						r.Joins++
						r.MeanJoinSeconds += n.ProveSeconds
					}
					return nil
				})
			if err != nil {
				return nil, err
			}
		}
		if r.FailedWorkers == 0 && (r.Leaves != 8 || r.Joins != 7) {
			return nil, fmt.Errorf("run %d proved %d leaves and %d joins", r.Run, r.Leaves, r.Joins)
		}
		if r.Leaves > 0 {
			r.MeanLeafSeconds = round(r.MeanLeafSeconds / float64(r.Leaves))
		}
		if r.Joins > 0 {
			r.MeanJoinSeconds = round(r.MeanJoinSeconds / float64(r.Joins))
		}
		if r.GPU, err = readUsage(filepath.Join(run, "gpu.csv")); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// full reads the full chain's log, or returns nil if the GPU had none. The
// steps have to cover every height once, in order.
func full(dir string) (*fullChain, error) {
	path := filepath.Join(dir, "steps.jsonl")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var c fullChain
	next := uint32(1)
	var start, last time.Time
	err := readLines(path, func(line []byte) error {
		var s struct {
			Step                      int
			FirstHeight, LastHeight   uint32
			UserCycles                uint64
			ProveSeconds, StepSeconds float64
			ReceiptBytes              int
			ReceiptSHA256             string
			Finished                  time.Time
		}
		if err := json.Unmarshal(line, &s); err != nil {
			return err
		}
		if s.Step != c.Steps || s.FirstHeight != next || s.LastHeight < s.FirstHeight {
			return fmt.Errorf("step %d does not follow the one before it", s.Step)
		}
		if c.Steps == 0 {
			start = s.Finished.Add(-time.Duration(s.StepSeconds * float64(time.Second)))
		}
		c.Steps++
		next, last = s.LastHeight+1, s.Finished
		c.LastHeight = s.LastHeight
		c.UserCycles += s.UserCycles
		c.StepSeconds += s.StepSeconds
		c.FinalReceiptBytes, c.FinalSHA256 = s.ReceiptBytes, s.ReceiptSHA256
		return nil
	})
	if err != nil {
		return nil, err
	}
	c.WallSeconds = round(last.Sub(start).Seconds())
	c.MeanStepSeconds = round(c.StepSeconds / float64(c.Steps))
	c.CyclesPerSecond = round(float64(c.UserCycles) / c.StepSeconds)
	c.StepSeconds = round(c.StepSeconds)
	c.GPU, err = readUsage(filepath.Join(dir, "full-gpu.csv"))
	return &c, err
}

// readUsage reads nvidia-smi samples: time, GPU percent, memory and power.
func readUsage(path string) (usage, error) {
	var u usage
	err := readLines(path, func(line []byte) error {
		row := strings.Split(string(line), ",")
		if len(row) != 4 {
			return fmt.Errorf("%s: unexpected sample %q", path, line)
		}
		var v [3]float64
		for i := range v {
			var err error
			v[i], err = strconv.ParseFloat(strings.TrimSpace(row[i+1]), 64)
			if err != nil {
				return err
			}
		}
		u.Samples++
		u.MeanGPUPercent += v[0]
		u.PeakGPUMemoryMiB = max(u.PeakGPUMemoryMiB, v[1])
		u.MeanGPUPowerWatts += v[2]
		return nil
	})
	if err != nil || u.Samples == 0 {
		return u, errors.Join(err, fmt.Errorf("%s: %d samples", path, u.Samples))
	}
	u.MeanGPUPercent = round(u.MeanGPUPercent / float64(u.Samples))
	u.MeanGPUPowerWatts = round(u.MeanGPUPowerWatts / float64(u.Samples))
	return u, nil
}

// wanted matches the logs that the import copies.
var wanted = regexp.MustCompile(`^(run[123]/(compose\.json|gpu\.csv|local-verify\.log)` +
	`|tree/(summary\.csv|run\d+-w\d+/(worker-\d+\.(jsonl|log)|gpu\.csv|local-verify\.log))` +
	`|full/(steps\.jsonl|full-gpu\.csv|local-verify\.log))$`)

func importAll(raw, runs string) error {
	dirs, err := filepath.Glob(filepath.Join(raw, "results-*"))
	if err != nil || len(dirs) == 0 {
		return errors.Join(err, errors.New("no results to import"))
	}
	for _, dir := range dirs {
		name := strings.TrimPrefix(filepath.Base(dir), "results-")
		out := filepath.Join(runs, name)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil || !wanted.MatchString(filepath.ToSlash(rel)) {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return write(filepath.Join(out, rel), b)
		})
		if err != nil {
			return err
		}
		m, err := readMachine(raw, dir, name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		if err := write(filepath.Join(out, "machine.json"), append(b, '\n')); err != nil {
			return err
		}
	}
	return nil
}

var (
	cpuModel  = regexp.MustCompile(`(?m)^Model name:\s+(.+)$`)
	cudaBuild = regexp.MustCompile(`(?m)^Cuda compilation tools, .* V([0-9.]+)$`)
	buildJobs = regexp.MustCompile(`(?m)^building with (\d+) jobs$`)
	buildTime = regexp.MustCompile(`(?m)^real\s+(\d+)m([0-9.]+)s$`)
)

// readMachine uses the last build in the log, because one pod's first build
// was stopped and started again.
func readMachine(raw, dir, name string) (machine, error) {
	var m machine
	var pods map[string]struct {
		Name, GPU, Created string
		CostPerHr          float64
	}
	if err := readJSON(filepath.Join(raw, "pods.json"), &pods); err != nil {
		return m, err
	}
	created := ""
	for _, p := range pods {
		if p.Name == "fermion-cuda-"+name && p.Created > created {
			created, m.GPU, m.HourlyUSD = p.Created, p.GPU, p.CostPerHr
		}
	}
	info, err := os.ReadFile(filepath.Join(dir, "machine.txt"))
	if err != nil {
		return m, err
	}
	setup, err := os.ReadFile(filepath.Join(dir, "setup.log"))
	if err != nil {
		return m, err
	}
	cpu, cuda := cpuModel.FindSubmatch(info), cudaBuild.FindSubmatch(info)
	jobs := buildJobs.FindAllSubmatch(setup, -1)
	took := buildTime.FindAllSubmatch(setup, -1)
	if created == "" || cpu == nil || cuda == nil || jobs == nil || took == nil {
		return m, errors.New("the logs do not describe the machine")
	}
	m.CPU = strings.TrimSpace(string(cpu[1]))
	m.CUDA = string(cuda[1])
	if m.BuildJobs, err = strconv.Atoi(string(jobs[len(jobs)-1][1])); err != nil {
		return m, err
	}
	last := took[len(took)-1]
	minutes, err := strconv.Atoi(string(last[1]))
	if err != nil {
		return m, err
	}
	seconds, err := strconv.ParseFloat(string(last[2]), 64)
	m.BuildSeconds = round(float64(60*minutes) + seconds)
	return m, err
}

func write(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// readLines calls f with each line that is not empty.
func readLines(path string, f func([]byte) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	r := bufio.NewReader(file)
	for {
		line, err := r.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if err := f(line); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// round keeps three decimals, which is finer than the runs repeat to.
func round(x float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 3, 64), 64)
	return v
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
