package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/roasbeef/fermion/experiments/retrieval/cuckoo"
	"github.com/roasbeef/fermion/experiments/retrieval/twoserver"
)

const (
	// tagBytes is the size of one membership tag.
	tagBytes = 2

	// tagRowBytes is the size of one membership row.
	tagRowBytes = 64

	// tagsPerRow is the number of keyword slots one membership row
	// covers.
	tagsPerRow = tagRowBytes / tagBytes

	// emptyTag marks a slot that holds no script.
	emptyTag = 0
)

// errBound indicates more tag matches than the public second-tier
// budget. A deployment needs a fixed policy for it, because a visible
// retry would reveal that the wallet exceeded the bound.
var errBound = errors.New("tag matches exceed the second-tier bound")

// tagOf derives a script's nonzero membership tag. The reduction to
// 65,535 values has a negligible bias.
func tagOf(key []byte) uint16 {
	sum := sha256.Sum256(append(
		[]byte("fermion/retrieval/tag\x00"), key...,
	))

	return 1 + binary.BigEndian.Uint16(sum[:])%65535
}

// buildMembership derives the first-tier table from the keyword table.
// Row r holds one big-endian tag for each of slots r*tagsPerRow onward,
// or zero for an empty slot. The table is a deterministic function of
// the keyword table, so a manifest would commit to both roots.
func buildMembership(idx *index) (*store, error) {
	rows := (idx.slots + tagsPerRow - 1) / tagsPerRow
	image := make([]byte, int(rows)*tagRowBytes)
	empty := make([]byte, keyBytes)
	for slot := range idx.slots {
		key := idx.image[int(slot)*idx.slotBytes:][:keyBytes]
		if bytes.Equal(key, empty) {
			continue
		}
		binary.BigEndian.PutUint16(image[int(slot)*tagBytes:], tagOf(key))
	}

	table, err := twoserver.NewTable(tagRowBytes, image)
	if err != nil {
		return nil, err
	}

	return &store{
		rows: rows, rowBytes: tagRowBytes, image: image, table: table,
	}, nil
}

// tierStats describes what the first tier told the wallet.
type tierStats struct {
	// TagMatches is the number of candidate slots whose tag equals a
	// watched script's tag. FalsePositives of them held another key.
	TagMatches     int
	FalsePositives int
}

// restoreMembershipFirst looks up every script in two tiers. The first
// tier reads the tag row of each script's three candidate slots. The
// second tier reads exactly bound slots of the keyword table: one for
// each tag match, then dummies. Both schedules depend only on the number
// of scripts and the public bound.
func restoreMembershipFirst(idx *index, tier1, tier2 reader,
	scripts [][]byte, bound int) ([]lookup, tierStats, error) {

	type match struct {
		script int
		slot   uint32
	}

	candidates := make([][cuckoo.Choices]uint32, len(scripts))
	wanted := make([]uint32, 0, cuckoo.Choices*len(scripts))
	for i, script := range scripts {
		candidates[i] = cuckoo.Slots(idx.seed, idx.slots, script)
		for _, slot := range candidates[i] {
			wanted = append(wanted, slot/tagsPerRow)
		}
	}

	rows, err := tier1.read(wanted)
	if err != nil {
		return nil, tierStats{}, fmt.Errorf("first tier: %w", err)
	}
	if len(rows) != len(wanted) {
		return nil, tierStats{}, errIncomplete
	}

	var matches []match
	for i, script := range scripts {
		tag := tagOf(script)
		for c, slot := range candidates[i] {
			// A script's candidates can coincide. Count each
			// slot once.
			if c > 0 && (slot == candidates[i][0] ||
				c > 1 && slot == candidates[i][1]) {

				continue
			}
			row := rows[cuckoo.Choices*i+c]
			if len(row) != tagRowBytes {
				return nil, tierStats{}, errIncomplete
			}
			at := int(slot%tagsPerRow) * tagBytes
			if binary.BigEndian.Uint16(row[at:]) == tag {
				matches = append(matches, match{i, slot})
			}
		}
	}

	stats := tierStats{TagMatches: len(matches)}
	if len(matches) > bound {
		return nil, stats, errBound
	}

	// Read each matched slot once and pad to the bound with distinct
	// dummy slots.
	slots := make([]uint32, 0, bound)
	seen := make(map[uint32]struct{}, bound)
	for _, m := range matches {
		if _, dup := seen[m.slot]; !dup {
			seen[m.slot] = struct{}{}
			slots = append(slots, m.slot)
		}
	}
	for dummy := uint32(0); len(slots) < bound; dummy++ {
		if dummy >= idx.slots {
			return nil, stats, errBound
		}
		if _, used := seen[dummy]; !used {
			seen[dummy] = struct{}{}
			slots = append(slots, dummy)
		}
	}

	records, err := tier2.read(slots)
	if err != nil {
		return nil, stats, fmt.Errorf("second tier: %w", err)
	}
	if len(records) != len(slots) {
		return nil, stats, errIncomplete
	}
	bySlot := make(map[uint32][]byte, len(slots))
	for i, slot := range slots {
		bySlot[slot] = records[i]
	}

	out := make([]lookup, len(scripts))
	for _, m := range matches {
		record := bySlot[m.slot]
		if len(record) != idx.slotBytes {
			return nil, stats, errIncomplete
		}
		if bytes.Equal(record[:keyBytes], scripts[m.script]) {
			out[m.script] = lookup{Found: true, Record: record}
		} else {
			stats.FalsePositives++
		}
	}

	return out, stats, nil
}

// add returns the combined cost of two tiers.
func (t transfer) add(o transfer) transfer {
	t.Reads += o.Reads
	t.UploadBytes += o.UploadBytes
	t.DownloadBytes += o.DownloadBytes
	t.OneTimeDownloadBytes += o.OneTimeDownloadBytes
	t.SetupUploadBytes += o.SetupUploadBytes
	t.ClientStateBytes += o.ClientStateBytes
	t.ServerScanBytes += o.ServerScanBytes
	t.ServerSeconds += o.ServerSeconds
	t.ClientSeconds += o.ClientSeconds
	t.ServerResidentBytes += o.ServerResidentBytes

	return t
}

// cold is everything a client with no state transfers.
func (t transfer) cold() uint64 {
	return t.UploadBytes + t.DownloadBytes + t.OneTimeDownloadBytes +
		t.SetupUploadBytes
}

// tiered compares one retrieval family read directly and membership
// first, on the same table and wallet.
type tiered struct {
	Family string

	// Direct reads three keyword slots per script.
	Direct          transfer
	DirectColdBytes uint64

	// Tier1 reads tag rows. Tier2 reads the bounded keyword slots.
	Tier1               transfer
	Tier2               transfer
	MembershipFirst     transfer
	MembershipColdBytes uint64

	tierStats
	DirectMatchesOracle     bool
	MembershipMatchesOracle bool
}

// membershipReceipt is the machine-readable output of the membership
// experiment.
type membershipReceipt struct {
	GoVersion    string
	GOOS, GOARCH string
	CPUs         int
	CPUModel     string

	LogSlots       int
	SlotBytes      int
	PresentScripts uint64
	WalletScripts  int
	ActiveScripts  int
	Bound          int
	TableRootHex   string

	TagBytes           int
	TagRowBytes        int
	MembershipRows     uint32
	MembershipBytes    uint64
	MembershipRootHex  string
	KeywordTableBytes  uint64
	BuildSeconds       float64
	MembershipBuildSec float64

	Families     []tiered
	Rates        rates
	ModelCheck   []tieredProjection
	Projected    []tieredProjection
	SingleServer []publishedTiered
}

// lweTier returns a reader that shares another reader's server and
// hint and starts with fresh online counters. A cold client still
// downloads the hint once.
func (r *lweReader) lweTier() *lweReader {
	fresh := &lweReader{
		st: r.st, server: r.server, client: r.client, params: r.params,
	}
	fresh.cost.OneTimeDownloadBytes = r.cost.OneTimeDownloadBytes
	fresh.cost.ClientStateBytes = r.cost.ClientStateBytes
	fresh.cost.ServerResidentBytes = r.cost.ServerResidentBytes

	return fresh
}

// runMembership measures each family read directly and membership
// first.
func runMembership(logSlots, slotBytes, scripts, active, bound int,
	families []string) (*membershipReceipt, error) {

	out := &membershipReceipt{
		GoVersion: runtime.Version(), GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH, CPUs: runtime.NumCPU(),
		CPUModel: cpuModel(), LogSlots: logSlots, SlotBytes: slotBytes,
		WalletScripts: scripts, ActiveScripts: active, Bound: bound,
		TagBytes: tagBytes, TagRowBytes: tagRowBytes,
	}

	start := time.Now()
	idx, err := buildIndex(logSlots, slotBytes)
	if err != nil {
		return nil, err
	}
	out.BuildSeconds = time.Since(start).Seconds()
	start = time.Now()
	tags, err := buildMembership(idx)
	if err != nil {
		return nil, err
	}
	out.MembershipBuildSec = time.Since(start).Seconds()

	keyword := idx.store()
	out.PresentScripts = idx.present
	out.TableRootHex = fmt.Sprintf("%x", idx.table.Root())
	out.MembershipRootHex = fmt.Sprintf("%x", tags.table.Root())
	out.MembershipRows = tags.rows
	out.MembershipBytes = tags.table.ScanBytes()
	out.KeywordTableBytes = idx.table.ScanBytes()

	watch := wallet(idx, scripts, active)
	want := oracle(idx, watch)
	reads := uint64(cuckoo.Choices * scripts)

	var measured []measurement
	for _, family := range families {
		var (
			direct, tier1, tier2 reader
			costs                [3]*transfer
		)
		switch family {
		case "dpf":
			d := &selectorReader{st: keyword, compressed: true}
			a := &selectorReader{st: tags, compressed: true}
			b := &selectorReader{st: keyword, compressed: true}
			direct, tier1, tier2 = d, a, b
			costs = [3]*transfer{&d.cost, &a.cost, &b.cost}
		case "batch":
			d, err := newBatchReader(keyword, batchBuckets(reads))
			if err != nil {
				return nil, err
			}
			a, err := newBatchReader(tags, batchBuckets(reads))
			if err != nil {
				return nil, err
			}
			b, err := newBatchReader(
				keyword, batchBuckets(uint64(bound)),
			)
			if err != nil {
				return nil, err
			}
			direct, tier1, tier2 = d, a, b
			costs = [3]*transfer{&d.cost, &a.cost, &b.cost}
		case "lwe":
			d, err := newLWEReader(keyword)
			if err != nil {
				return nil, err
			}
			a, err := newLWEReader(tags)
			if err != nil {
				return nil, err
			}
			b := d.lweTier()
			direct, tier1, tier2 = d, a, b
			costs = [3]*transfer{&d.cost, &a.cost, &b.cost}
		default:
			return nil, fmt.Errorf("unknown family %q", family)
		}

		got, err := restore(idx, direct, watch)
		if err != nil {
			return nil, fmt.Errorf("%s direct: %w", family, err)
		}
		tieredGot, stats, err := restoreMembershipFirst(
			idx, tier1, tier2, watch, bound,
		)
		if err != nil {
			return nil, fmt.Errorf("%s tiers: %w", family, err)
		}

		combined := costs[1].add(*costs[2])
		out.Families = append(out.Families, tiered{
			Family: family, Direct: *costs[0],
			DirectColdBytes: costs[0].cold(),
			Tier1:           *costs[1], Tier2: *costs[2],
			MembershipFirst:         combined,
			MembershipColdBytes:     combined.cold(),
			tierStats:               stats,
			DirectMatchesOracle:     matches(got, want),
			MembershipMatchesOracle: matches(tieredGot, want),
		})
		if family == "lwe" {
			measured = append(measured, measurement{
				Backend: "lwe", transfer: *costs[0],
			})
		}

		direct, tier1, tier2 = nil, nil, nil
		runtime.GC()
	}

	out.Rates = measuredRates(measured, idx)
	out.ModelCheck = projectMembership(
		shape{logSlots, slotBytes, scripts}, 1, bound, out.Rates,
	)

	// A 1 KiB slot holds sixteen 64-byte directory entries.
	for _, s := range []shape{
		{24, 1024, 41}, {27, 1024, 41}, {27, 1024, 201},
		{27, 1024, 1001},
	} {
		out.Projected = append(out.Projected, projectMembership(
			s, 16, 16, out.Rates,
		)...)
	}
	for _, w := range []int{41, 201, 1001} {
		out.SingleServer = append(
			out.SingleServer, publishedMembership(w, 16),
		)
	}

	return out, nil
}
