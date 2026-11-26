//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/pir/xor"
)

type workloadPlan struct {
	PageRounds uint32
	Cases      []struct {
		Name    string
		Scripts []string
		Events  [][]archive.Event
	}
}

type sample struct {
	Upload, Download, QueryUS, ServerUS, ServerCPUUS, DecodeUS uint64
}

type measuredRound struct {
	Padding bool
	sample
}

type workloadResult struct {
	Name                                                         string
	Scripts, Events, DirectoryRounds, PageRounds, Reads, Padding int
	EndpointQueries                                              int
	UploadBytes, DownloadBytes, HeaderBytes                      uint64
	PaddingUploadBytes, PaddingDownloadBytes, ServerScanBytes    uint64
	QueryUS, ServerUS, ServerCPUUS, DecodeUS, WallUS             uint64
	ServerP50US, ServerP95US, ServerMaxUS                        uint64
	OnlineRounds                                                 []measuredRound
	HistoriesSHA256                                              string
}

type ypirSetup struct {
	Rows, RowBytes, ResidentCoefficientBytes         int
	LoadUS, LoadCPUUS, PrecomputeUS, PrecomputeCPUUS uint64
}

type ypirProcess struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   *bufio.Reader
	setup ypirSetup
}

func startYPIR(t *testing.T, rows, width int) *ypirProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Getenv("FERMION_YPIR_DRIVER"), "--is-simplepir",
		strconv.Itoa(rows), strconv.Itoa(width*8), "1", "0")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child := &ypirProcess{cmd: cmd, in: in, out: bufio.NewReader(out)}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	line, err := child.out.ReadString('\n')
	if err != nil {
		t.Fatalf("reading YPIR setup: %v", err)
	}
	s := &child.setup
	_, err = fmt.Sscanf(line, "ready %d %d %d %d %d %d %d",
		&s.Rows, &s.RowBytes, &s.ResidentCoefficientBytes,
		&s.LoadUS, &s.LoadCPUUS, &s.PrecomputeUS, &s.PrecomputeCPUUS)
	if err != nil || s.Rows != rows || s.RowBytes < width {
		t.Fatalf("malformed YPIR setup %q: %v", line, err)
	}
	return child
}

func (child *ypirProcess) read(index uint32) ([]byte, sample, error) {
	var s sample
	if _, err := fmt.Fprintln(child.in, index); err != nil {
		return nil, s, err
	}
	line, err := child.out.ReadString('\n')
	if err != nil {
		return nil, s, err
	}
	var returned uint32
	_, err = fmt.Sscanf(line, "row %d %d %d %d %d %d %d",
		&returned, &s.Upload, &s.Download, &s.QueryUS, &s.ServerUS, &s.ServerCPUUS, &s.DecodeUS)
	if err != nil || returned != index {
		return nil, s, fmt.Errorf("unexpected YPIR header %q: %v", line, err)
	}
	data := make([]byte, child.setup.RowBytes)
	_, err = io.ReadFull(child.out, data)
	return data, s, err
}

func (child *ypirProcess) finish(t *testing.T) any {
	t.Helper()
	if err := child.in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	state := child.cmd.ProcessState
	return map[string]int64{
		"UserUS": state.UserTime().Microseconds(), "SystemUS": state.SystemTime().Microseconds(),
		"PeakRSSKiB": int64(state.SysUsage().(*syscall.Rusage).Maxrss),
	}
}

func experimentFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func experimentJSON(t *testing.T, path string, value any) {
	t.Helper()
	if err := json.Unmarshal(experimentFile(t, path), value); err != nil {
		t.Fatal(err)
	}
}

func unpackProven(index uint32, data []byte) archive.ProvenRow {
	depth := (len(data) - archive.RowSize) / sha256.Size
	proof := archive.Proof{Index: index, Siblings: make([]archive.Hash, depth)}
	for i := range proof.Siblings {
		start := archive.RowSize + i*sha256.Size
		copy(proof.Siblings[i][:], data[start:start+sha256.Size])
	}
	return archive.ProvenRow{Data: data[:archive.RowSize], Proof: proof}
}

func (r *workloadResult) count(s sample, padding bool) {
	r.Reads++
	r.OnlineRounds = append(r.OnlineRounds, measuredRound{Padding: padding, sample: s})
	r.UploadBytes += s.Upload
	r.DownloadBytes += s.Download
	r.QueryUS += s.QueryUS
	r.ServerUS += s.ServerUS
	r.ServerCPUUS += s.ServerCPUUS
	r.DecodeUS += s.DecodeUS
	if padding {
		r.Padding++
		r.PaddingUploadBytes += s.Upload
		r.PaddingDownloadBytes += s.Download
	}
}

func TestRunPIRWalletWorkloads(t *testing.T) {
	fixture := os.Getenv("FERMION_YPIR_WORKLOAD_FIXTURE")
	if fixture == "" {
		t.Skip("run via experiments/ypir/run_workloads.py")
	}
	var manifest archive.Manifest
	experimentJSON(t, filepath.Join(fixture, "manifest.json"), &manifest)
	var plan workloadPlan
	experimentJSON(t, filepath.Join(fixture, "workloads.json"), &plan)
	rawPin, err := hex.DecodeString(strings.TrimSpace(string(experimentFile(t, filepath.Join(fixture, "pin.txt")))))
	if err != nil || len(rawPin) != sha256.Size {
		t.Fatal("invalid fixture pin")
	}
	var pin archive.Hash
	copy(pin[:], rawPin)
	if err := archive.VerifyManifest(manifest, pin); err != nil {
		t.Fatal(err)
	}
	rowWidth := archive.RowSize + sha256.Size*manifest.ProofDepth()
	image := experimentFile(t, filepath.Join(fixture, "rows.bin"))
	if len(image) != int(manifest.RowCount)*rowWidth {
		t.Fatal("image does not match manifest dimensions")
	}
	domain := xor.Domain{
		SnapshotID: pin, TableID: sha256.Sum256([]byte("fermion-pir/rows-and-proofs/v1")),
		Shape: xor.Shape{RowCount: manifest.RowCount, RowSize: uint32(rowWidth)},
	}
	result := map[string]any{
		"LogicalRows": manifest.RowCount, "LogicalRowBytes": rowWidth,
		"DirectoryCount": manifest.DirectoryCount, "PageRounds": plan.PageRounds,
		"Pin": hex.EncodeToString(pin[:]), "ImageSHA256": fmt.Sprintf("%x", sha256.Sum256(image)),
		"LogicalImageBytes": len(image), "OfflineClientUploadBytes": 0, "OfflineClientDownloadBytes": 0,
	}
	var makeReader func(*workloadResult, *[]uint64) rowReader
	var child *ypirProcess
	switch os.Getenv("FERMION_PIR_WORKLOAD_BACKEND") {
	case "ypir":
		physicalRows, err := strconv.Atoi(os.Getenv("FERMION_YPIR_PHYSICAL_ROWS"))
		if err != nil || physicalRows < int(manifest.RowCount) {
			t.Fatalf("invalid physical rows: %d", physicalRows)
		}
		child = startYPIR(t, physicalRows, rowWidth)
		result["Setup"] = child.setup
		result["EncodedDatabaseBytes"] = child.setup.Rows * child.setup.RowBytes
		result["EncodedPaddingBytes"] = child.setup.Rows*child.setup.RowBytes - len(image)
		zeroPadding := make([]byte, child.setup.RowBytes-rowWidth)
		makeReader = func(r *workloadResult, server *[]uint64) rowReader {
			return func(index uint32, padding bool) (archive.ProvenRow, error) {
				data, s, err := child.read(index)
				if err != nil {
					return archive.ProvenRow{}, err
				}
				r.count(s, padding)
				*server = append(*server, s.ServerUS)
				r.EndpointQueries++
				r.ServerScanBytes += uint64(child.setup.ResidentCoefficientBytes)
				offset := int(index) * rowWidth
				if !bytes.Equal(data[:rowWidth], image[offset:offset+rowWidth]) ||
					!bytes.Equal(data[rowWidth:], zeroPadding) {
					return archive.ProvenRow{}, fmt.Errorf("wrong decrypted row %d", index)
				}
				return unpackProven(index, data[:rowWidth]), nil
			}
		}
	case "xor":
		selectorSize, err := domain.Shape.SelectorSize()
		if err != nil {
			t.Fatal(err)
		}
		setup := time.Now()
		var peers [2]handler
		for i := range peers {
			db, err := xor.NewDatabase(domain, image)
			if err != nil {
				t.Fatal(err)
			}
			peers[i] = serve(db, selectorSize)
		}
		result["SetupUS"] = time.Since(setup).Microseconds()
		result["ResidentReplicaImageBytes"] = 2 * len(image)
		makeReader = func(r *workloadResult, server *[]uint64) rowReader {
			transport := transport{domain: domain}
			var serverNS int64
			for i, peer := range peers {
				transport.peers[i] = func(packet []byte) ([]byte, error) {
					start := time.Now()
					data, err := peer(packet)
					serverNS += time.Since(start).Nanoseconds()
					return data, err
				}
			}
			return func(index uint32, padding bool) (archive.ProvenRow, error) {
				before := transport.budget
				serverNS = 0
				row, err := transport.read(index, padding)
				after := transport.budget
				s := sample{
					Upload:   after.RequestBytes - before.RequestBytes,
					Download: after.ResponseBytes - before.ResponseBytes,
					ServerUS: uint64(serverNS / 1000),
				}
				r.count(s, padding)
				*server = append(*server, s.ServerUS)
				r.EndpointQueries += int(after.Queries - before.Queries)
				r.HeaderBytes += after.HeaderBytes - before.HeaderBytes
				r.ServerScanBytes += 2 * uint64(len(image))
				return row, err
			}
		}
	default:
		t.Fatal("unknown workload backend")
	}
	// Check a known-answer row and reject a damaged proof before timing.
	// This warmup is excluded from workload totals.
	scratch := workloadResult{}
	var scratchServer []uint64
	firstDirectory := manifest.DirectoryCount / 2
	proved, err := makeReader(&scratch, &scratchServer)(firstDirectory, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archive.VerifyDirectoryRow(manifest, pin, proved); err != nil {
		t.Fatal(err)
	}
	proved.Proof.Siblings[0][0] ^= 1
	if _, err := archive.VerifyDirectoryRow(manifest, pin, proved); !errors.Is(err, archive.ErrProof) {
		t.Fatalf("tampered directory proof: %v", err)
	}
	result["TamperedProofRejected"] = true
	var results []workloadResult
	for _, c := range plan.Cases {
		if len(c.Scripts) == 0 || len(c.Scripts) != len(c.Events) {
			t.Fatalf("bad workload %s", c.Name)
		}
		r := workloadResult{Name: c.Name, Scripts: len(c.Scripts)}
		var server []uint64
		read := makeReader(&r, &server)
		histories := make([][]archive.Event, len(c.Scripts))
		begin := time.Now()
		for i, scriptHex := range c.Scripts {
			script, err := hex.DecodeString(scriptHex)
			if err != nil {
				t.Fatal(err)
			}
			events, found, err := restoreRows(read, manifest, pin, script, plan.PageRounds, nil)
			if err != nil {
				t.Fatalf("%s script %d: %v", c.Name, i, err)
			}
			want := c.Events[i]
			if found != (len(want) > 0) || !slices.Equal(events, want) {
				t.Fatalf("%s script %d: events disagree with fixture oracle", c.Name, i)
			}
			r.Events += len(events)
			histories[i] = events
		}
		r.WallUS = uint64(time.Since(begin).Microseconds())
		r.PageRounds = len(c.Scripts) * int(plan.PageRounds)
		r.DirectoryRounds = r.Reads - r.PageRounds
		slices.Sort(server)
		r.ServerP50US = server[(len(server)*50+99)/100-1]
		r.ServerP95US = server[(len(server)*95+99)/100-1]
		r.ServerMaxUS = server[len(server)-1]
		history, err := json.Marshal(histories)
		if err != nil {
			t.Fatal(err)
		}
		r.HistoriesSHA256 = fmt.Sprintf("%x", sha256.Sum256(history))
		results = append(results, r)
	}

	result["Workloads"] = results
	if child != nil {
		result["ChildProcess"] = child.finish(t)
	} else {
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
			t.Fatal(err)
		}
		result["TestProcess"] = map[string]int64{
			"UserUS":     int64(usage.Utime.Sec)*1_000_000 + int64(usage.Utime.Usec),
			"SystemUS":   int64(usage.Stime.Sec)*1_000_000 + int64(usage.Stime.Usec),
			"PeakRSSKiB": int64(usage.Maxrss),
		}
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("FERMION_PIR_WORKLOAD_RESULT"), append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}
