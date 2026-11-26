package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"testing"

	"github.com/roasbeef/fermion/archive"
)

func TestDemonstrator(t *testing.T) {
	var out bytes.Buffer
	if err := demonstrate(&out); err != nil {
		t.Fatal(err)
	}
	var r report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Rows != 36 || r.Directories != 17 || r.ProofDepth != 6 ||
		r.PrivateRowBytes != 704 || r.ReplicaBytes != 25_344 ||
		r.DirectoryRounds != 5 || r.PageRounds != 4 {
		t.Fatalf("unexpected public shape: %+v", r)
	}
	var want []string
	for j := range 14 {
		want = append(want, fmt.Sprintf("%08x%08x", 100+max(0, j-1), 6))
	}
	if len(r.Results) != 3 {
		t.Fatalf("got %d cases", len(r.Results))
	}
	for i, status := range []string{"verified", "absent", "rejected"} {
		got := r.Results[i]
		if got.Status != status {
			t.Fatalf("%s: got %s, want %s", got.Case, got.Status,
				status)
		}
		if i == 0 && !slices.Equal(got.Locators, want) ||
			i != 0 && len(got.Locators) != 0 ||
			(got.Error != "") != (status == "rejected") {
			t.Fatalf("%s: incorrect outcome %+v", got.Case, got)
		}
		checkBudget(t, got.Budget, 9, 704, 36)
	}
	if r.Results[0].Budget.PaddingReads != 2 ||
		r.Results[1].Budget.PaddingReads != 5 ||
		r.Results[2].Budget.PaddingReads != 2 {
		t.Fatalf("unexpected padding: %+v", r.Results)
	}
}

func TestPrivateLookupAcrossDirectory(t *testing.T) {
	manifest, pin, client, _ := prepare(t, demoDirectories)
	for key := uint32(0); key <= 2*demoDirectories+1; key++ {
		lookup := client
		script := fixtureScript(key)
		events, found, err := restore(&lookup, manifest, pin, script,
			demoPageRounds)
		wantFound := key >= 2 && key <= 2*demoDirectories && key%2 == 0
		if err != nil || found != wantFound ||
			(len(events) > 0) != wantFound {

			t.Fatalf("key %d: found %v, %d events, err %v",
				key, found, len(events), err)
		}
		checkBudget(t, lookup.budget, 9, 704, 36)
	}
}

func TestRejectsUnexpectedPin(t *testing.T) {
	manifest, pin, client, present := prepare(t, demoDirectories)
	pin[0] ^= 0x80
	events, found, err := restore(&client, manifest, pin, present,
		demoPageRounds)
	if !errors.Is(err, archive.ErrManifest) || len(events) > 0 || found ||
		client.budget.Reads != 0 {

		t.Fatalf("wrong pin: found %v, events %v, err %v, budget %+v",
			found, events, err, client.budget)
	}
}

func TestCorruptedDirectoryKeepsFixedSchedule(t *testing.T) {
	manifest, pin, client, present := prepare(t, demoDirectories)
	client.peers[0] = flipAnswer(client.peers[0], 0, 0)
	events, found, err := restore(&client, manifest, pin, present,
		demoPageRounds)
	if !errors.Is(err, archive.ErrProof) || len(events) > 0 || found {
		t.Fatalf("corrupt directory: found %v, events %v, err %v",
			found, events, err)
	}
	if client.budget.PaddingReads != 8 {
		t.Fatalf("corrupt directory used %d padded reads",
			client.budget.PaddingReads)
	}
	checkBudget(t, client.budget, 9, 704, 36)
}

func TestInsufficientBudgetReturnsNoPartialHistory(t *testing.T) {
	manifest, pin, client, present := prepare(t, demoDirectories)
	events, found, err := restore(&client, manifest, pin, present, 1)
	if err == nil || len(events) > 0 || found {
		t.Fatalf("limited budget: found %v, events %v, err %v",
			found, events, err)
	}
	checkBudget(t, client.budget, 6, 704, 36)
}

func checkBudget(t *testing.T, b budget, reads, rowBytes, rows uint64) {
	t.Helper()
	queries := 2 * reads
	selector := (rows + 7) / 8
	up, down := frameHeader+selector, frameHeader+rowBytes
	if b.Reads != reads || b.Queries != queries ||
		b.RequestBytes != queries*up ||
		b.ResponseBytes != queries*down ||
		b.HeaderBytes != 2*queries*frameHeader ||
		b.SelectorBytes != queries*selector ||
		b.SelectorPadding != queries*(8*selector-rows) ||
		b.ArchiveBytes != queries*archive.RowSize ||
		b.ProofBytes != queries*(rowBytes-archive.RowSize) ||
		b.PaddingRequest != 2*b.PaddingReads*up ||
		b.PaddingResponse != 2*b.PaddingReads*down {

		t.Fatalf("incorrect byte accounting: %+v", b)
	}
}

func prepare(t testing.TB, directories int) (archive.Manifest, archive.Hash,
	transport, []byte) {

	t.Helper()
	snapshot, present, _, err := fixture(directories)
	if err != nil {
		t.Fatal(err)
	}
	pin := snapshot.Root()
	domain, peers, err := replicaTable(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	client := transport{domain: domain, peers: peers}
	return snapshot.Manifest(), pin, client, present
}

// BenchmarkRestore measures serialization, both in-process replica scans,
// XOR reconstruction and verification. Snapshot and replica setup are outside
// the timed loop.
func BenchmarkRestore(b *testing.B) {
	for _, n := range []int{17, 257} {
		b.Run(fmt.Sprintf("directories_%d", n), func(b *testing.B) {
			manifest, pin, client, present := prepare(b, n)
			b.ReportAllocs()
			var counts budget
			for b.Loop() {
				lookup := client
				events, found, err := restore(&lookup, manifest,
					pin, present, demoPageRounds)
				if err != nil || !found ||
					len(events) != demoEventCount {

					b.Fatalf("events %d, found %v, err %v",
						len(events), found, err)
				}
				counts = lookup.budget
			}
			searchRounds := bits.Len32(manifest.DirectoryCount)
			want := searchRounds + demoPageRounds
			if counts.Reads != uint64(want) {
				b.Fatalf("read count %d", counts.Reads)
			}
			b.ReportMetric(float64(counts.RequestBytes), "req-B/op")
			b.ReportMetric(float64(counts.ResponseBytes),
				"reply-B/op")
			padding := counts.PaddingRequest +
				counts.PaddingResponse
			b.ReportMetric(float64(padding), "pad-B/op")
		})
	}
}
