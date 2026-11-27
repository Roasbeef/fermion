package main

import (
	"math"
	"math/bits"

	"github.com/roasbeef/fermion/experiments/retrieval/cuckoo"
	"github.com/roasbeef/fermion/experiments/retrieval/dpf"
	"github.com/roasbeef/fermion/experiments/retrieval/lwe"
	"github.com/roasbeef/fermion/experiments/retrieval/pathoram"
	"github.com/roasbeef/fermion/experiments/retrieval/twoserver"
)

const (
	// filterBytes and blockBytes are the modern mainnet means the
	// wallet-scale study calibrated: 50,000 basic filters ending at
	// height 939,326 and 150 sampled blocks.
	filterBytes = 20_387.4
	blockBytes  = 1_536_050

	// blocksPerDay is the nominal block rate.
	blocksPerDay = 144

	// filterHeaderBytes is one filter header per block.
	filterHeaderBytes = 32
)

// rates are the per-core speeds one run measured on its host.
type rates struct {
	// ScanBytesPerSecond is the two-server row and tree storage one
	// core reads per second while answering.
	ScanBytesPerSecond float64

	// ExpandSecondsPerRow is the DPF key expansion time per table row.
	ExpandSecondsPerRow float64

	// LWEBytesPerSecond is the single-server matrix storage one core
	// reads per second. It is zero when the backend did not run.
	LWEBytesPerSecond float64

	// ORAMSecondsPerByte is the time one Path ORAM access takes per
	// byte of path it reads and rewrites, with client and server in
	// one process. It is zero when the backend did not run.
	ORAMSecondsPerByte float64
}

// shape is an archive keyword table and a wallet restoring against it.
type shape struct {
	LogSlots  int
	SlotBytes int
	Scripts   int
}

func (s shape) slots() uint64 { return 1 << s.LogSlots }

// reads is the fixed number of slot reads for the wallet.
func (s shape) reads() uint64 { return cuckoo.Choices * uint64(s.Scripts) }

// proofBytes is the Merkle path for one slot.
func (s shape) proofBytes() uint64 {
	return uint64(s.LogSlots) * twoserver.HashSize
}

// tableBytes is one replica's rows plus hash tree below the root.
func (s shape) tableBytes() uint64 {
	return storedBytes(s.slots(), s.SlotBytes)
}

// storedBytes is the row and tree storage of a committed table. The tree
// rounds its leaves up to a power of two.
func storedBytes(rows uint64, rowBytes int) uint64 {
	leaves := uint64(1) << bits.Len64(rows-1)

	return rows*uint64(rowBytes) + (2*leaves-2)*twoserver.HashSize
}

// projection is the modeled cost of one restore. Byte fields follow
// transfer. Fields that do not apply are zero.
type projection struct {
	Backend              string
	Reads                uint64
	UploadBytes          uint64
	DownloadBytes        uint64
	OneTimeDownloadBytes uint64
	SetupUploadBytes     uint64
	ClientStateBytes     uint64
	ServerScanBytes      uint64
	ServerCoreSeconds    float64
	ServerResidentBytes  uint64
	Discloses            string

	// ColdClientBytes is everything a client with no state transfers
	// for its first restore against a snapshot.
	ColdClientBytes uint64
}

// batchBuckets is the fixed batch size for a wallet: one and a half
// buckets per wanted slot, as in the batch-code construction.
func batchBuckets(reads uint64) uint32 {
	return uint32(reads + (reads+1)/2)
}

// seconds converts scanned bytes and expanded selector rows to one-core
// server time.
func (r rates) seconds(scanned, expandedRows uint64) float64 {
	return float64(scanned)/r.ScanBytesPerSecond +
		float64(expandedRows)*r.ExpandSecondsPerRow
}

// dpfRead prices unbatched two-replica reads of a committed table. Each
// read sends one key to each replica and scans both tables.
func dpfRead(rows uint64, rowBytes int, reads uint64, r rates) projection {
	depth := uint64(bits.Len64(rows - 1))
	key, _ := dpf.KeySize(uint32(min(rows, dpf.MaxRows)))
	scan := 2 * storedBytes(rows, rowBytes)

	return projection{
		Backend: "dpf", Reads: reads,
		UploadBytes: 2 * uint64(key) * reads,
		DownloadBytes: 2 * reads *
			(uint64(rowBytes) + depth*twoserver.HashSize),
		ServerScanBytes:     scan * reads,
		ServerCoreSeconds:   r.seconds(scan*reads, 2*rows*reads),
		ServerResidentBytes: scan,
		Discloses:           "read count, unless both operators collude",
	}
}

// batchRead prices one batch that wants the given number of rows. The
// batch code stores three copies of the table across buckets and answers
// one read per bucket, so the scan does not depend on the batch size.
func batchRead(rows uint64, rowBytes int, wanted uint64,
	r rates) projection {

	buckets := uint64(batchBuckets(wanted))
	bucketRows := cuckoo.Choices * ((rows + buckets - 1) / buckets)
	if layout, err := cuckoo.NewBatch(
		cuckoo.Seed{}, uint32(min(rows, math.MaxUint32)),
		uint32(buckets),
	); err == nil {
		// The layout rounds the row count up to a prime.
		bucketRows = uint64(layout.BucketRows())
	}
	depth := uint64(bits.Len64(bucketRows - 1))
	key, _ := dpf.KeySize(uint32(min(bucketRows, dpf.MaxRows)))
	scan := 2 * buckets * storedBytes(bucketRows, rowBytes)

	return projection{
		Backend: "dpf batch", Reads: buckets,
		UploadBytes: 2 * uint64(key) * buckets,
		DownloadBytes: 2 * buckets *
			(uint64(rowBytes) + depth*twoserver.HashSize),
		OneTimeDownloadBytes: buckets * twoserver.HashSize,
		ServerScanBytes:      scan,
		ServerCoreSeconds:    r.seconds(scan, 2*buckets*bucketRows),
		ServerResidentBytes:  scan,
		Discloses:            "batch size, unless both operators collude",
	}
}

// project prices every backend for one shape with the measured rates.
func project(s shape, r rates) []projection {
	slots, reads := s.slots(), s.reads()
	share := uint64(s.SlotBytes) + s.proofBytes()
	scan := 2 * s.tableBytes()

	out := []projection{{
		Backend: "clear index", Reads: reads,
		UploadBytes: 4 * reads, DownloadBytes: share * reads,
		ServerResidentBytes: s.tableBytes(),
		Discloses:           "every slot to one server",
	}, {
		Backend: "xor selector", Reads: reads,
		UploadBytes:         2 * ((slots + 7) / 8) * reads,
		DownloadBytes:       2 * share * reads,
		ServerScanBytes:     scan * reads,
		ServerCoreSeconds:   r.seconds(scan*reads, 0),
		ServerResidentBytes: scan,
		Discloses:           "read count, unless both operators collude",
	},
		dpfRead(slots, s.SlotBytes, reads, r),
		batchRead(slots, s.SlotBytes, reads, r),
	}

	// The hint-based single-server read carries the path in the record.
	if params, err := lwe.NewParams(
		uint32(min(slots, math.MaxUint32)), int(share), [32]byte{},
	); err == nil && r.LWEBytesPerSecond > 0 {
		matrix := 2 * uint64(params.Rows) * uint64(params.Columns)
		out = append(out, projection{
			Backend: "lwe hint", Reads: reads,
			UploadBytes:          uint64(params.QueryBytes()) * reads,
			DownloadBytes:        uint64(params.AnswerBytes()) * reads,
			OneTimeDownloadBytes: params.HintBytes(),
			ClientStateBytes:     params.HintBytes(),
			ServerScanBytes:      matrix * reads,
			ServerCoreSeconds: float64(matrix*reads) /
				r.LWEBytesPerSecond,
			ServerResidentBytes: matrix + params.HintBytes(),
			Discloses:           "read count",
		})
	}

	// A wallet that runs its own ORAM first downloads the table, then
	// uploads a private tree.
	cfg := pathoram.Config{
		Blocks: int(slots), BlockSize: s.SlotBytes,
	}
	down, up := pathoram.AccessBytes(cfg)
	out = append(out, projection{
		Backend: "path oram, wallet as client", Reads: reads,
		UploadBytes:          uint64(up) * reads,
		DownloadBytes:        uint64(down) * reads,
		OneTimeDownloadBytes: slots * uint64(s.SlotBytes),
		SetupUploadBytes:     pathoram.TreeBytes(cfg),
		ClientStateBytes:     pathoram.ClientStateBytes(cfg),
		ServerScanBytes:      uint64(up+down) * reads,
		ServerResidentBytes:  pathoram.TreeBytes(cfg),
		Discloses:            "read count, one private tree per wallet",
	}, projection{
		// An enclave that holds the ORAM state serves any client.
		// The client sends a slot number and receives the slot and
		// its path over the attested channel.
		Backend: "path oram, enclave as client", Reads: reads,
		UploadBytes:     4 * reads,
		DownloadBytes:   share * reads,
		ServerScanBytes: uint64(up+down) * reads,
		ServerCoreSeconds: float64(uint64(up+down)*reads) *
			r.ORAMSecondsPerByte,
		ServerResidentBytes: pathoram.TreeBytes(cfg),
		Discloses: "read count, and every slot to whoever " +
			"breaks the enclave",
	})

	for i := range out {
		out[i].ColdClientBytes = out[i].UploadBytes +
			out[i].DownloadBytes + out[i].OneTimeDownloadBytes +
			out[i].SetupUploadBytes
	}

	return out
}

// bip157Cold returns the bytes a cold client downloads to scan the given
// number of days with basic filters and fetch its matching blocks. It
// counts filter payloads, filter headers and whole blocks, without
// message framing or false positives.
func bip157Cold(days float64, matchedBlocks int) float64 {
	blocks := days * blocksPerDay

	return blocks*(filterBytes+filterHeaderBytes) +
		float64(matchedBlocks)*blockBytes
}

// published is a single-server read whose sizes come from a paper or a
// project page instead of a local run. The sizes hold only at the stated
// database size.
type published struct {
	Source        string
	Scheme        string
	DatabaseBytes uint64
	RecordBytes   int
	UploadBytes   uint64
	DownloadBytes uint64

	// SetupUploadBytes is per-client key material a cold client sends
	// before its first read.
	SetupUploadBytes uint64

	// ServerSeconds is the published single-read server time.
	ServerSeconds float64
	Note          string
}

// publishedReads lists positional single-server reads from the source
// catalog. KB and MB follow each paper's binary units.
var publishedReads = []published{{
	Source: "YPIR", Scheme: "YPIR, 1-bit records",
	DatabaseBytes: 32 << 30, RecordBytes: 0,
	UploadBytes: 2560 << 10, DownloadBytes: 12 << 10,
	ServerSeconds: 32.0 / 12.1,
	Note:          "Table 1, 12.1 GB/s on one AVX-512 core",
}, {
	Source: "RESP", Scheme: "YPIR, 256-byte records",
	DatabaseBytes: 1 << 30, RecordBytes: 256,
	UploadBytes: 686 << 10, DownloadBytes: 120 << 10,
	Note: "Respire Table 1",
}, {
	Source: "RESP", Scheme: "Respire",
	DatabaseBytes: 1 << 30, RecordBytes: 256,
	UploadBytes: 7885, DownloadBytes: 2 << 10,
	SetupUploadBytes: 3994 << 10, ServerSeconds: 3.48,
	Note: "Table 1, keys stored at the server per client",
}, {
	Source: "ETH", Scheme: "InsPIRe on a GPU",
	DatabaseBytes: 16 << 30, RecordBytes: 120,
	UploadBytes: 371 << 10, DownloadBytes: 12 << 10,
	ServerSeconds: 1.0 / 57,
	Note: "per bucket read, about 57 reads per second on one " +
		"RTX 5090, excluding the per-block update broadcast",
}, {
	Source: "PIRO", Scheme: "Pirouette",
	DatabaseBytes: 8 << 30, RecordBytes: 256,
	UploadBytes: 36, DownloadBytes: 2 << 10,
	SetupUploadBytes: 1200 << 20, ServerSeconds: 60,
	Note: "Table 7 at 2^25 records, 1.2 GB client key upload",
}}

// walletBytes prices a wallet's fixed read schedule with a published
// positional read.
func (p published) walletBytes(scripts int) uint64 {
	reads := cuckoo.Choices * uint64(scripts)

	return p.SetupUploadBytes + reads*(p.UploadBytes+p.DownloadBytes)
}

// tieredProjection is the modeled cost of one family read directly and
// membership first.
type tieredProjection struct {
	Family string
	shape

	// EntriesPerSlot is the number of directory entries, and so of
	// tags, that one keyword slot holds. Bound is the public number of
	// second-tier reads.
	EntriesPerSlot int
	Bound          int

	// TagTableBytes is one replica's first-tier rows and tree.
	TagTableBytes uint64

	Direct          projection
	Tier1           projection
	Tier2           projection
	MembershipFirst projection

	// ExpectedFalseMatches is the expected number of tag matches from
	// scripts with no history, each of which uses one second-tier
	// read.
	ExpectedFalseMatches float64
}

// combine sums two tiers into one restore.
func combine(a, b projection) projection {
	a.Backend = "membership first"
	a.Reads += b.Reads
	a.UploadBytes += b.UploadBytes
	a.DownloadBytes += b.DownloadBytes
	a.OneTimeDownloadBytes += b.OneTimeDownloadBytes
	a.ServerScanBytes += b.ServerScanBytes
	a.ServerCoreSeconds += b.ServerCoreSeconds
	a.ServerResidentBytes += b.ServerResidentBytes
	a.ColdClientBytes = a.UploadBytes + a.DownloadBytes +
		a.OneTimeDownloadBytes

	return a
}

// withCold fills the cold transfer of one tier.
func withCold(p projection) projection {
	p.ColdClientBytes = p.UploadBytes + p.DownloadBytes +
		p.OneTimeDownloadBytes

	return p
}

// projectMembership prices the two-replica families for one keyword
// table read directly and membership first. The first tier holds one tag
// per directory entry in rows of tagRowBytes.
func projectMembership(s shape, entriesPerSlot, bound int,
	r rates) []tieredProjection {

	slots, reads := s.slots(), s.reads()
	tagRows := (slots*uint64(entriesPerSlot)*tagBytes + tagRowBytes - 1) /
		tagRowBytes

	// Every tag in a candidate slot is compared, and an occupied one
	// matches an unrelated script with probability 1/65,535.
	falseMatches := float64(reads) * float64(entriesPerSlot) *
		loadFactor / 65535

	base := tieredProjection{
		shape: s, EntriesPerSlot: entriesPerSlot, Bound: bound,
		TagTableBytes:        storedBytes(tagRows, tagRowBytes),
		ExpectedFalseMatches: falseMatches,
	}

	unbatched := base
	unbatched.Family = "dpf"
	unbatched.Direct = withCold(dpfRead(slots, s.SlotBytes, reads, r))
	unbatched.Tier1 = withCold(dpfRead(tagRows, tagRowBytes, reads, r))
	unbatched.Tier2 = withCold(
		dpfRead(slots, s.SlotBytes, uint64(bound), r),
	)
	unbatched.MembershipFirst = combine(unbatched.Tier1, unbatched.Tier2)

	batched := base
	batched.Family = "batch"
	batched.Direct = withCold(batchRead(slots, s.SlotBytes, reads, r))
	batched.Tier1 = withCold(batchRead(tagRows, tagRowBytes, reads, r))
	batched.Tier2 = withCold(
		batchRead(slots, s.SlotBytes, uint64(bound), r),
	)
	batched.MembershipFirst = combine(batched.Tier1, batched.Tier2)

	return []tieredProjection{unbatched, batched}
}

// publishedTiered prices a stateless single-server restore read directly
// and membership first, from published positional read sizes.
type publishedTiered struct {
	Source  string
	Scheme  string
	Scripts int
	Bound   int

	// Tier1DatabaseBytes and Tier2DatabaseBytes are the sizes the
	// published reads were measured at.
	Tier1DatabaseBytes uint64
	Tier2DatabaseBytes uint64

	DirectBytes          uint64
	DirectServerSeconds  float64
	MembershipBytes      uint64
	MembershipServerSecs float64
}

// publishedMembership uses YPIR Table 1, whose one-bit-record sizes
// depend on the database size alone: 846 KB up and 12 KB down at 1 GB
// and 7.8 GB/s, 2.5 MB up and 12 KB down at 32 GB and 12.1 GB/s. A
// two-byte tag per 64-byte entry makes the first tier one thirty-second
// of the second, which is that pair of sizes. Records that carry a
// Merkle path need a larger response than these.
func publishedMembership(scripts, bound int) publishedTiered {
	const (
		smallRead = (846 + 12) << 10
		largeRead = 2560<<10 + 12<<10
		smallSecs = 1 / 7.8
		largeSecs = 32 / 12.1
	)
	reads := cuckoo.Choices * uint64(scripts)

	return publishedTiered{
		Source: "YPIR", Scheme: "YPIR, 1-bit records",
		Scripts: scripts, Bound: bound,
		Tier1DatabaseBytes: 1 << 30, Tier2DatabaseBytes: 32 << 30,
		DirectBytes:         reads * largeRead,
		DirectServerSeconds: float64(reads) * largeSecs,
		MembershipBytes:     reads*smallRead + uint64(bound)*largeRead,
		MembershipServerSecs: float64(reads)*smallSecs +
			float64(bound)*largeSecs,
	}
}
