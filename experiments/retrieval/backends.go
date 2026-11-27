package main

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	mrand "math/rand/v2"
	"time"

	"github.com/roasbeef/fermion/experiments/retrieval/cuckoo"
	"github.com/roasbeef/fermion/experiments/retrieval/dpf"
	"github.com/roasbeef/fermion/experiments/retrieval/lwe"
	"github.com/roasbeef/fermion/experiments/retrieval/pathoram"
	"github.com/roasbeef/fermion/experiments/retrieval/twoserver"
)

// transfer is what one restore cost through one backend. Byte counts are
// application payloads without transport framing.
type transfer struct {
	// Reads is the number of private row reads, including dummies.
	Reads int

	// UploadBytes and DownloadBytes are per-restore online traffic
	// summed over all servers.
	UploadBytes   uint64
	DownloadBytes uint64

	// OneTimeDownloadBytes is public data a cold client fetches before
	// its first query against a snapshot.
	OneTimeDownloadBytes uint64

	// SetupUploadBytes is per-client state the client must install at
	// the server before its first query.
	SetupUploadBytes uint64

	// ClientStateBytes is what the client must retain between reads.
	ClientStateBytes uint64

	// ServerScanBytes is the table and tree storage the servers read.
	ServerScanBytes uint64

	// ServerSeconds is single-threaded server time summed over
	// servers. ClientSeconds covers query generation and decoding.
	ServerSeconds float64
	ClientSeconds float64

	// ServerResidentBytes is what all servers hold in memory.
	ServerResidentBytes uint64
}

// timed adds the duration of work to a counter.
func timed(counter *float64, work func()) {
	start := time.Now()
	work()
	*counter += time.Since(start).Seconds()
}

// selectorReader reads through two replicas of the committed table. With
// compressed set it sends DPF keys. Otherwise it sends the full-length
// selectors of the pir/xor reference.
type selectorReader struct {
	idx        *index
	compressed bool
	cost       transfer
}

func (r *selectorReader) read(slots []uint32) ([][]byte, error) {
	table, root := r.idx.table, r.idx.table.Root()
	r.cost.ServerResidentBytes = 2 * (table.ScanBytes() + twoserver.HashSize)
	out := make([][]byte, len(slots))
	for i, slot := range slots {
		row, err := readTable(
			table, root, slot, r.compressed, &r.cost,
		)
		if err != nil {
			return nil, fmt.Errorf("slot %d: %w", slot, err)
		}
		out[i] = row
	}

	return out, nil
}

// readTable performs one authenticated two-replica read and accounts for
// its traffic and work.
func readTable(table *twoserver.Table, root twoserver.Hash, row uint32,
	compressed bool, cost *transfer) ([]byte, error) {

	var (
		selectors [2][]byte
		err       error
	)
	if compressed {
		var wire [2][]byte
		timed(&cost.ClientSeconds, func() {
			var keys [2]dpf.Key
			keys, err = dpf.Gen(rand.Reader, table.Rows(), row)
			if err != nil {
				return
			}
			for i := range keys {
				wire[i], err = keys[i].MarshalBinary()
				if err != nil {
					return
				}
			}
		})
		if err != nil {
			return nil, err
		}
		for i := range wire {
			cost.UploadBytes += uint64(len(wire[i]))
			timed(&cost.ServerSeconds, func() {
				var key dpf.Key
				if err = key.UnmarshalBinary(wire[i]); err != nil {
					return
				}
				selectors[i], err = key.Selector()
			})
			if err != nil {
				return nil, err
			}
		}
	} else {
		timed(&cost.ClientSeconds, func() {
			size := (uint64(table.Rows()) + 7) / 8
			selectors[0] = make([]byte, size)
			if _, err = rand.Read(selectors[0]); err != nil {
				return
			}
			if used := table.Rows() % 8; used != 0 {
				selectors[0][size-1] &= 1<<used - 1
			}
			selectors[1] = append([]byte(nil), selectors[0]...)
			selectors[1][row/8] ^= 1 << (row % 8)
		})
		if err != nil {
			return nil, err
		}
		cost.UploadBytes += uint64(len(selectors[0]) + len(selectors[1]))
	}

	var shares [2]twoserver.Share
	for i := range shares {
		timed(&cost.ServerSeconds, func() {
			shares[i], err = table.Answer(selectors[i])
		})
		if err != nil {
			return nil, err
		}
		cost.DownloadBytes += uint64(shares[i].Size())
		cost.ServerScanBytes += table.ScanBytes()
	}
	cost.Reads++

	var out []byte
	timed(&cost.ClientSeconds, func() {
		out, err = twoserver.Open(root, row, shares[0], shares[1])
	})

	return out, err
}

// batchReader serves a restore from a probabilistic batch code. Each
// replica holds every bucket as its own committed table and the client
// sends one DPF read per bucket.
type batchReader struct {
	idx     *index
	layout  *cuckoo.Batch
	buckets []*twoserver.Table
	roots   []twoserver.Hash
	pin     [sha256.Size]byte
	cost    transfer
}

// batchPin commits to the ordered bucket roots. A manifest would carry
// one such value per supported batch size.
func batchPin(roots []twoserver.Hash) [sha256.Size]byte {
	h := sha256.New()
	h.Write([]byte("fermion/retrieval/batch-roots/v1\x00"))
	for _, root := range roots {
		h.Write(root[:])
	}

	return [sha256.Size]byte(h.Sum(nil))
}

// newBatchReader lays the table out for a fixed number of buckets.
func newBatchReader(idx *index, buckets uint32) (*batchReader, error) {
	layout, err := cuckoo.NewBatch(
		cuckoo.Seed{'b', 'a', 't', 'c', 'h'}, idx.slots, buckets,
	)
	if err != nil {
		return nil, err
	}

	r := &batchReader{idx: idx, layout: layout}
	rows, size := int(layout.BucketRows()), idx.slotBytes
	for bucket := range buckets {
		image := make([]byte, rows*size)
		for position := range rows {
			source, ok := layout.Source(bucket, uint32(position))
			if ok {
				copy(image[position*size:],
					idx.image[int(source)*size:][:size])
			}
		}
		table, err := twoserver.NewTable(size, image)
		if err != nil {
			return nil, err
		}
		r.buckets = append(r.buckets, table)
		r.roots = append(r.roots, table.Root())
		r.cost.ServerResidentBytes += 2 * table.ScanBytes()
	}
	r.pin = batchPin(r.roots)

	return r, nil
}

func (r *batchReader) read(slots []uint32) ([][]byte, error) {
	// Fetch and check the public bucket roots once per snapshot.
	r.cost.OneTimeDownloadBytes = uint64(len(r.roots)) * twoserver.HashSize
	if batchPin(r.roots) != r.pin {
		return nil, twoserver.ErrProof
	}

	// Candidate slots can repeat across scripts. Query each one once.
	distinct := make([]uint32, 0, len(slots))
	seen := make(map[uint32]struct{}, len(slots))
	for _, slot := range slots {
		if _, dup := seen[slot]; !dup {
			seen[slot] = struct{}{}
			distinct = append(distinct, slot)
		}
	}

	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	var (
		assigned map[uint32]cuckoo.Assignment
		err      error
	)
	timed(&r.cost.ClientSeconds, func() {
		assigned, err = r.layout.Assign(
			distinct, mrand.New(mrand.NewChaCha8(seed)),
		)
	})
	if err != nil {
		return nil, err
	}

	// Every bucket receives exactly one read. Unassigned buckets get a
	// dummy read of position zero.
	found := make(map[uint32][]byte, len(distinct))
	for bucket, table := range r.buckets {
		a, real := assigned[uint32(bucket)]
		row, err := readTable(
			table, r.roots[bucket], a.Position, true, &r.cost,
		)
		if err != nil {
			return nil, fmt.Errorf("bucket %d: %w", bucket, err)
		}
		if real {
			found[a.Row] = row
		}
	}

	out := make([][]byte, len(slots))
	for i, slot := range slots {
		out[i] = found[slot]
	}

	return out, nil
}

// lweReader reads through one server. Each record is a slot followed by
// its Merkle path, as the YPIR experiment lays out its rows.
type lweReader struct {
	idx    *index
	server *lwe.Server
	client *lwe.Client
	params lwe.Params
	cost   transfer

	// PrepareSeconds is the server's one-time hint computation.
	PrepareSeconds float64
}

func newLWEReader(idx *index) (*lweReader, error) {
	depth := idx.table.Depth()
	width := idx.slotBytes + depth*twoserver.HashSize
	image := make([]byte, 0, int(idx.slots)*width)
	for slot := range idx.slots {
		image = append(image,
			idx.image[int(slot)*idx.slotBytes:][:idx.slotBytes]...)
		path, err := idx.table.Path(slot)
		if err != nil {
			return nil, err
		}
		for _, sibling := range path {
			image = append(image, sibling[:]...)
		}
	}

	params, err := lwe.NewParams(
		idx.slots, width, sha256.Sum256([]byte("retrieval lwe")),
	)
	if err != nil {
		return nil, err
	}
	r := &lweReader{idx: idx, params: params}
	timed(&r.PrepareSeconds, func() {
		r.server, err = lwe.NewServer(params, image)
	})
	if err != nil {
		return nil, err
	}

	// A cold client downloads the hint before its first query.
	hint := r.server.Hint()
	r.cost.OneTimeDownloadBytes = uint64(len(hint))
	r.cost.ClientStateBytes = uint64(len(hint))
	r.cost.ServerResidentBytes = r.server.ScanBytes() + uint64(len(hint))
	r.client, err = lwe.NewClient(params, hint)

	return r, err
}

func (r *lweReader) read(slots []uint32) ([][]byte, error) {
	root, depth := r.idx.table.Root(), r.idx.table.Depth()
	out := make([][]byte, len(slots))
	for i, slot := range slots {
		var (
			query, answer, record []byte
			pending               lwe.Pending
			err                   error
		)
		timed(&r.cost.ClientSeconds, func() {
			query, pending, err = r.client.Query(slot)
		})
		if err != nil {
			return nil, err
		}
		timed(&r.cost.ServerSeconds, func() {
			answer, err = r.server.Answer(query)
		})
		if err != nil {
			return nil, err
		}
		r.cost.UploadBytes += uint64(len(query))
		r.cost.DownloadBytes += uint64(len(answer))
		r.cost.ServerScanBytes += r.server.ScanBytes()
		r.cost.Reads++

		timed(&r.cost.ClientSeconds, func() {
			record, err = r.client.Recover(pending, answer)
			if err != nil {
				return
			}
			path := make([]twoserver.Hash, depth)
			for d := range path {
				at := r.idx.slotBytes + d*twoserver.HashSize
				path[d] = twoserver.Hash(record[at:])
			}
			out[i] = record[:r.idx.slotBytes]
			err = twoserver.Verify(root, slot, out[i], path)
		})
		if err != nil {
			return nil, fmt.Errorf("slot %d: %w", slot, err)
		}
	}

	return out, nil
}

// oramReader makes the wallet its own Path ORAM client. The wallet first
// downloads and authenticates the whole public table, then uploads it as
// a private encrypted tree, because an ORAM server stores state that only
// its one client can read and that every access rewrites.
type oramReader struct {
	idx    *index
	client *pathoram.Client
	cost   transfer

	// SetupSeconds is the client's time to build the tree.
	SetupSeconds float64
}

func newORAMReader(idx *index) (*oramReader, error) {
	r := &oramReader{idx: idx}
	cfg := pathoram.Config{
		Blocks: int(idx.slots), BlockSize: idx.slotBytes,
	}
	var err error
	timed(&r.SetupSeconds, func() {
		r.client, _, err = pathoram.Setup(cfg, func(i int) []byte {
			return idx.image[i*idx.slotBytes:][:idx.slotBytes]
		}, rand.Reader)
	})
	if err != nil {
		return nil, err
	}

	stats := r.client.Stats()
	r.cost.OneTimeDownloadBytes = uint64(len(idx.image))
	r.cost.SetupUploadBytes = stats.SetupUploadBytes
	r.cost.ServerResidentBytes = stats.TreeBytes

	return r, nil
}

func (r *oramReader) read(slots []uint32) ([][]byte, error) {
	before := r.client.Stats()
	out := make([][]byte, len(slots))
	for i, slot := range slots {
		var err error
		timed(&r.cost.ClientSeconds, func() {
			out[i], err = r.client.Read(int(slot))
		})
		if err != nil {
			return nil, err
		}
	}

	after := r.client.Stats()
	r.cost.Reads += len(slots)
	r.cost.UploadBytes += after.UploadBytes - before.UploadBytes
	r.cost.DownloadBytes += after.DownloadBytes - before.DownloadBytes
	r.cost.ServerScanBytes += after.UploadBytes - before.UploadBytes +
		after.DownloadBytes - before.DownloadBytes
	r.cost.ClientStateBytes = uint64(r.client.StateBytes())

	return out, nil
}

// clearReader is the address-index baseline: the client names each slot
// and the server returns it with its path. The server learns every slot.
type clearReader struct {
	idx  *index
	cost transfer
}

func (r *clearReader) read(slots []uint32) ([][]byte, error) {
	root := r.idx.table.Root()
	out := make([][]byte, len(slots))
	for i, slot := range slots {
		path, err := r.idx.table.Path(slot)
		if err != nil {
			return nil, err
		}
		row := r.idx.image[int(slot)*r.idx.slotBytes:][:r.idx.slotBytes]
		if err := twoserver.Verify(root, slot, row, path); err != nil {
			return nil, err
		}
		out[i] = row
		r.cost.Reads++
		r.cost.UploadBytes += 4
		r.cost.DownloadBytes += uint64(
			len(row) + len(path)*twoserver.HashSize,
		)
	}
	r.cost.ServerResidentBytes = r.idx.table.ScanBytes()

	return out, nil
}
