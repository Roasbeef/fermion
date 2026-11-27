package pathoram

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	mrand "math/rand/v2"
	"slices"
	"testing"
	"time"
)

// testRNG returns a deterministic ChaCha8 stream, so every run of a test
// builds the same tree and takes the same paths.
func testRNG(seed uint64) *mrand.ChaCha8 {
	var key [32]byte
	binary.BigEndian.PutUint64(key[:], seed)

	return mrand.NewChaCha8(key)
}

// rowBytes returns the deterministic payload of block i at the given version.
func rowBytes(i int, version uint64, size int) []byte {
	x := uint64(i)*0x9e3779b97f4a7c15 ^ version*0xbf58476d1ce4e5b9 ^
		0x94d049bb133111eb
	out := make([]byte, size)
	for k := range out {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		out[k] = byte(x >> 32)
	}

	return out
}

// mustSetup builds an ORAM whose block i holds rowBytes(i, 0, BlockSize).
func mustSetup(t testing.TB, cfg Config, seed uint64) (*Client, *Server) {
	t.Helper()

	c, s, err := Setup(cfg, func(i int) []byte {
		return rowBytes(i, 0, cfg.BlockSize)
	}, testRNG(seed))
	if err != nil {
		t.Fatalf("setup %+v: %v", cfg, err)
	}

	return c, s
}

// traceEvent is one bucket operation as the server sees it.
type traceEvent struct {
	write bool
	index int
}

// record makes the server append every operation to the returned slice.
func record(s *Server) *[]traceEvent {
	events := new([]traceEvent)
	s.trace = func(write bool, index int) {
		*events = append(*events, traceEvent{write, index})
	}

	return events
}

// wantTrace returns the operations one access to a block on the given leaf
// must produce: the path read root first, then written leaf first.
func wantTrace(g *geometry, leaf uint32) []traceEvent {
	var want []traceEvent
	for level := 0; level <= g.depth; level++ {
		want = append(want, traceEvent{
			false, g.bucketIndex(level, leaf),
		})
	}
	for level := g.depth; level >= 0; level-- {
		want = append(want, traceEvent{
			true, g.bucketIndex(level, leaf),
		})
	}

	return want
}

// TestClosedForms checks the cost formulas against values worked by hand.
func TestClosedForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		cfg    Config
		levels int
		bucket int
		tree   uint64
		state  uint64
	}{{
		// One bucket: 12 + 4*(8+16) + 16 bytes.
		cfg:    Config{Blocks: 1, BlockSize: 16, BucketSize: 4},
		levels: 1,
		bucket: 124,
		tree:   124,
		state:  4,
	}, {
		// L = 3, 15 buckets of 12 + 3*(8+7) + 16 bytes.
		cfg:    Config{Blocks: 5, BlockSize: 7, BucketSize: 3},
		levels: 4,
		bucket: 73,
		tree:   1095,
		state:  20,
	}, {
		// L = 10, 2047 buckets of 12 + 5*(8+24) + 16 bytes.
		cfg:    Config{Blocks: 1000, BlockSize: 24, BucketSize: 5},
		levels: 11,
		bucket: 188,
		tree:   384836,
		state:  4000,
	}, {
		// L = 20, 2^21 - 1 buckets of 12 + 4*(8+256) + 16 bytes.
		cfg:    Config{Blocks: 1 << 20, BlockSize: 256},
		levels: 21,
		bucket: 1084,
		tree:   2273311684,
		state:  4194304,
	}, {
		// The largest tree the bounds admit stays within uint64.
		cfg: Config{
			Blocks:     MaxBlocks,
			BlockSize:  MaxBlockSize,
			BucketSize: 15,
		},
		levels: 31,
		bucket: 15728788,
		tree:   (1<<31 - 1) * 15728788,
		state:  1 << 32,
	}}
	for _, test := range tests {
		cfg := test.cfg
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%+v: %v", cfg, err)
		}
		if got := Levels(cfg); got != test.levels {
			t.Errorf("%+v: levels %d, want %d", cfg, got,
				test.levels)
		}
		if got := BucketBytes(cfg); got != test.bucket {
			t.Errorf("%+v: bucket %d, want %d", cfg, got,
				test.bucket)
		}
		down, up := AccessBytes(cfg)
		if want := test.levels * test.bucket; down != want ||
			up != want {

			t.Errorf("%+v: access %d/%d, want %d", cfg, down, up,
				want)
		}
		if got := TreeBytes(cfg); got != test.tree {
			t.Errorf("%+v: tree %d, want %d", cfg, got, test.tree)
		}
		if got := ClientStateBytes(cfg); got != test.state {
			t.Errorf("%+v: state %d, want %d", cfg, got,
				test.state)
		}
	}
}

// TestInvalidConfig checks that nonsensical configs are rejected with an
// error everywhere and cost nothing in the closed forms.
func TestInvalidConfig(t *testing.T) {
	t.Parallel()

	tests := []Config{
		{},
		{Blocks: 0, BlockSize: 16},
		{Blocks: -1, BlockSize: 16},
		{Blocks: MaxBlocks + 1, BlockSize: 16},
		{Blocks: 16, BlockSize: 0},
		{Blocks: 16, BlockSize: -4},
		{Blocks: 16, BlockSize: MaxBlockSize + 1},
		{Blocks: 16, BlockSize: 16, BucketSize: -1},
		{Blocks: 16, BlockSize: 16, BucketSize: MaxBucketSize + 1},
		{Blocks: 16, BlockSize: MaxBlockSize, BucketSize: 16},
		{Blocks: math.MinInt, BlockSize: math.MaxInt},
		{Blocks: math.MaxInt, BlockSize: math.MaxInt,
			BucketSize: math.MaxInt},
	}
	for _, cfg := range tests {
		if err := cfg.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%+v: validate returned %v", cfg, err)
		}
		_, _, err := Setup(cfg, func(int) []byte {
			return nil
		}, testRNG(1))
		if !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%+v: setup returned %v", cfg, err)
		}

		down, up := AccessBytes(cfg)
		if Levels(cfg) != 0 || BucketBytes(cfg) != 0 || down != 0 ||
			up != 0 || TreeBytes(cfg) != 0 ||
			ClientStateBytes(cfg) != 0 {

			t.Errorf("%+v: closed forms are not zero", cfg)
		}
	}
}

// TestSetupErrors checks that Setup fails cleanly on a tree it will not
// allocate, a missing or wrong-sized row and a reader that runs dry.
func TestSetupErrors(t *testing.T) {
	t.Parallel()

	cfg := Config{Blocks: 300, BlockSize: 16}
	row := func(i int) []byte {
		return rowBytes(i, 0, cfg.BlockSize)
	}

	// A valid config whose tree is far beyond the allocation bound.
	huge := Config{Blocks: MaxBlocks, BlockSize: MaxBlockSize}
	if err := huge.Validate(); err != nil {
		t.Fatal(err)
	}
	_, _, err := Setup(huge, row, testRNG(1))
	if !errors.Is(err, ErrTreeTooLarge) {
		t.Errorf("huge tree: got %v", err)
	}

	if _, _, err := Setup(cfg, nil, testRNG(1)); err == nil {
		t.Error("nil rows accepted")
	}

	// Every block is either in the tree or in the stash, so a single bad
	// row must surface whichever it is.
	for bad := range cfg.Blocks {
		_, _, err := Setup(cfg, func(i int) []byte {
			if i == bad {
				return make([]byte, cfg.BlockSize+1)
			}

			return row(i)
		}, testRNG(1))
		if !errors.Is(err, ErrBlockSize) {
			t.Fatalf("bad row %d: got %v", bad, err)
		}
	}

	// Setup reads the key, then 4 bytes per block, then 12 bytes per
	// bucket. Cut the stream at every interesting point.
	buckets := int64(1)<<Levels(cfg) - 1
	need := keySize + 4*int64(cfg.Blocks) + nonceSize*buckets
	for _, limit := range []int64{0, 31, 32, 33, 1000, 1232, 1300,
		need - 1} {

		rng := io.LimitReader(testRNG(1), limit)
		if _, _, err := Setup(cfg, row, rng); err == nil {
			t.Errorf("setup succeeded on %d random bytes", limit)
		}
	}
	rng := io.LimitReader(testRNG(1), need)
	if _, _, err := Setup(cfg, row, rng); err != nil {
		t.Errorf("setup failed on exactly %d random bytes: %v", need,
			err)
	}
}

// TestCorrectness reads every block after setup, replays a random mix of
// reads and writes against a plain map and reads every block again.
func TestCorrectness(t *testing.T) {
	t.Parallel()

	tests := []Config{
		{Blocks: 1, BlockSize: 16, BucketSize: 4},
		{Blocks: 1, BlockSize: 1, BucketSize: 1},
		{Blocks: 2, BlockSize: 1},
		{Blocks: 3, BlockSize: 32},
		{Blocks: 5, BlockSize: 7, BucketSize: 3},
		{Blocks: 100, BlockSize: 64},
		{Blocks: 255, BlockSize: 33, BucketSize: 6},
		{Blocks: 1000, BlockSize: 24, BucketSize: 5},
		{Blocks: 1024, BlockSize: 32, BucketSize: 4},
		{Blocks: 1025, BlockSize: 8, BucketSize: 3},
		{Blocks: 4096, BlockSize: 16},
	}
	for n, cfg := range tests {
		name := fmt.Sprintf("N=%d/B=%d/Z=%d", cfg.Blocks,
			cfg.BlockSize, cfg.BucketSize)
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c, _ := mustSetup(t, cfg, uint64(100+n))
			oracle := make(map[int][]byte, cfg.Blocks)
			for i := range cfg.Blocks {
				oracle[i] = rowBytes(i, 0, cfg.BlockSize)
			}
			check := func(i int) {
				t.Helper()

				got, err := c.Read(i)
				if err != nil {
					t.Fatalf("read %d: %v", i, err)
				}
				if !bytes.Equal(got, oracle[i]) {
					t.Fatalf("read %d: got %x, want %x",
						i, got, oracle[i])
				}
			}

			for i := range cfg.Blocks {
				check(i)
			}

			choose := mrand.New(mrand.NewPCG(uint64(n), 7))
			for op := range 3000 {
				i := choose.IntN(cfg.Blocks)
				if choose.IntN(2) == 0 {
					check(i)

					continue
				}

				data := rowBytes(i, uint64(op+1),
					cfg.BlockSize)
				if err := c.Write(i, data); err != nil {
					t.Fatalf("write %d: %v", i, err)
				}
				oracle[i] = bytes.Clone(data)

				// The client must hold a copy, not the
				// caller's buffer.
				clear(data)
			}

			for i := cfg.Blocks - 1; i >= 0; i-- {
				check(i)
			}

			want := uint64(2*cfg.Blocks + 3000)
			if got := c.Stats().Accesses; got != want {
				t.Fatalf("accesses %d, want %d", got, want)
			}
		})
	}
}

// TestAccessErrors checks that bad arguments return errors and cost nothing.
func TestAccessErrors(t *testing.T) {
	t.Parallel()

	cfg := Config{Blocks: 10, BlockSize: 8}
	c, s := mustSetup(t, cfg, 2)
	before, serverBefore := c.Stats(), s.Stats()

	for _, i := range []int{-1, 10, 16, math.MaxInt, math.MinInt} {
		if _, err := c.Read(i); !errors.Is(err, ErrBlockIndex) {
			t.Errorf("read %d: got %v", i, err)
		}
		err := c.Write(i, make([]byte, 8))
		if !errors.Is(err, ErrBlockIndex) {
			t.Errorf("write %d: got %v", i, err)
		}
	}
	for _, size := range []int{0, 7, 9} {
		err := c.Write(3, make([]byte, size))
		if !errors.Is(err, ErrBlockSize) {
			t.Errorf("write of %d bytes: got %v", size, err)
		}
	}
	if err := c.Write(3, nil); !errors.Is(err, ErrBlockSize) {
		t.Errorf("write of nil: got %v", err)
	}

	if c.Stats() != before || s.Stats() != serverBefore {
		t.Error("rejected calls changed the counters")
	}
}

// flakyReader fails on demand.
type flakyReader struct {
	io.Reader
	fail bool
}

// Read returns an error while fail is set.
func (r *flakyReader) Read(p []byte) (int, error) {
	if r.fail {
		return 0, errors.New("entropy unavailable")
	}

	return r.Reader.Read(p)
}

// TestRandomnessFailure checks that an access whose randomness cannot be
// drawn fails without touching the server or the client's state.
func TestRandomnessFailure(t *testing.T) {
	t.Parallel()

	cfg := Config{Blocks: 50, BlockSize: 8}
	rng := &flakyReader{Reader: testRNG(3)}
	c, s, err := Setup(cfg, func(i int) []byte {
		return rowBytes(i, 0, cfg.BlockSize)
	}, rng)
	if err != nil {
		t.Fatal(err)
	}

	before, serverBefore := c.Stats(), s.Stats()
	rng.fail = true
	if _, err := c.Read(4); err == nil {
		t.Fatal("read succeeded without randomness")
	}
	if c.Stats() != before || s.Stats() != serverBefore {
		t.Fatal("failed access changed the counters")
	}

	rng.fail = false
	for i := range cfg.Blocks {
		got, err := c.Read(i)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, rowBytes(i, 0, cfg.BlockSize)) {
			t.Fatalf("block %d changed", i)
		}
	}
}

// TestPathDependsOnlyOnLeaf checks that the buckets an access touches, and
// their order, are a function of the leaf the block was assigned and nothing
// else: not the block, not its contents and not whether it is read or
// written.
func TestPathDependsOnlyOnLeaf(t *testing.T) {
	t.Parallel()

	for _, cfg := range []Config{
		{Blocks: 1, BlockSize: 8},
		{Blocks: 37, BlockSize: 8, BucketSize: 3},
		{Blocks: 512, BlockSize: 8},
	} {
		c, s := mustSetup(t, cfg, 4)
		events := record(s)

		choose := mrand.New(mrand.NewPCG(4, 4))
		for op := range 2000 {
			i := choose.IntN(cfg.Blocks)
			leaf := c.pos[i]

			*events = (*events)[:0]
			var err error
			if choose.IntN(2) == 0 {
				_, err = c.Read(i)
			} else {
				err = c.Write(i, rowBytes(i, uint64(op),
					cfg.BlockSize))
			}
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(*events, wantTrace(&c.geo, leaf)) {
				t.Fatalf("%+v: access to block %d on leaf %d "+
					"touched %v", cfg, i, leaf, *events)
			}
		}
	}
}

// TestLeavesLookUniform checks that the leaves the server sees look uniform
// and unlinked whatever the client is doing. Reading one block over and over
// must spread across the leaves exactly as a scan of the database does. This
// is a sanity check on the remapping, not a proof of obliviousness.
func TestLeavesLookUniform(t *testing.T) {
	t.Parallel()

	const (
		blocks   = 256
		accesses = 8192
	)
	cfg := Config{Blocks: blocks, BlockSize: 8}

	patterns := map[string]func(op int) int{
		"same block": func(int) int { return 7 },
		"scan":       func(op int) int { return op % blocks },
		"two blocks": func(op int) int { return 250 * (op % 2) },
		"hot and cold": func(op int) int {
			if op%4 != 0 {
				return 3
			}

			return (op * 31) % blocks
		},
	}
	for name, pattern := range patterns {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c, s := mustSetup(t, cfg, 5)
			leaves := c.geo.leafMask + 1
			firstLeaf := c.geo.bucketIndex(c.geo.depth, 0)

			// The server learns the leaf from the deepest bucket
			// it is asked for.
			var seen []uint32
			s.trace = func(write bool, index int) {
				if !write && index >= firstLeaf {
					seen = append(seen,
						uint32(index-firstLeaf))
				}
			}
			for op := range accesses {
				if _, err := c.Read(pattern(op)); err != nil {
					t.Fatal(err)
				}
			}
			if len(seen) != accesses {
				t.Fatalf("saw %d leaves, want %d", len(seen),
					accesses)
			}

			// Pearson's statistic against the uniform
			// distribution has mean leaves-1 and standard
			// deviation sqrt(2*(leaves-1)). Allow five of them.
			counts := make([]int, leaves)
			for _, leaf := range seen {
				counts[leaf]++
			}
			expect := float64(accesses) / float64(leaves)
			var chi float64
			for _, count := range counts {
				d := float64(count) - expect
				chi += d * d / expect
			}
			dof := float64(leaves - 1)
			slack := 5 * math.Sqrt(2*dof)
			if chi < dof-slack || chi > dof+slack {
				t.Errorf("chi-square %.1f outside %.1f +- "+
					"%.1f", chi, dof, slack)
			}
			if n := slices.Index(counts, 0); n >= 0 {
				t.Errorf("leaf %d was never read", n)
			}

			// Consecutive paths coincide with probability
			// 1/leaves when leaves are fresh. Expect 32 here.
			repeats := 0
			for k := 1; k < len(seen); k++ {
				if seen[k] == seen[k-1] {
					repeats++
				}
			}
			if repeats < 8 || repeats > 72 {
				t.Errorf("%d consecutive repeats, want about "+
					"%d", repeats, accesses/int(leaves))
			}
			t.Logf("chi-square %.1f (dof %.0f), %d repeats", chi,
				dof, repeats)
		})
	}
}

// TestSequencesCostTheSame checks that two different access sequences of the
// same length are indistinguishable by volume: the same bytes, the same
// number of buckets and the same shape of operations level by level.
func TestSequencesCostTheSame(t *testing.T) {
	t.Parallel()

	const accesses = 600
	cfg := Config{Blocks: 300, BlockSize: 24}

	// shape strips the bucket index down to its level, which is all that
	// two honest traces must share.
	shape := func(events []traceEvent) []traceEvent {
		out := make([]traceEvent, len(events))
		for k, event := range events {
			level := bits.Len(uint(event.index)+1) - 1
			out[k] = traceEvent{event.write, level}
		}

		return out
	}

	// The first client reads one block. The second mixes reads and
	// writes over the whole database, under a different key.
	first, firstServer := mustSetup(t, cfg, 6)
	firstEvents := record(firstServer)
	for range accesses {
		if _, err := first.Read(42); err != nil {
			t.Fatal(err)
		}
	}

	second, secondServer := mustSetup(t, cfg, 7)
	secondEvents := record(secondServer)
	choose := mrand.New(mrand.NewPCG(6, 7))
	for op := range accesses {
		i := choose.IntN(cfg.Blocks)
		var err error
		if op%3 == 0 {
			_, err = second.Read(i)
		} else {
			err = second.Write(i, rowBytes(i, 9, cfg.BlockSize))
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	// The stash is client state the server never sees.
	a, b := first.Stats(), second.Stats()
	a.StashBlocks, a.MaxStashBlocks = 0, 0
	b.StashBlocks, b.MaxStashBlocks = 0, 0
	if a != b {
		t.Errorf("client stats differ:\n%+v\n%+v", a, b)
	}
	if firstServer.Stats() != secondServer.Stats() {
		t.Errorf("server stats differ:\n%+v\n%+v",
			firstServer.Stats(), secondServer.Stats())
	}
	if !slices.Equal(shape(*firstEvents), shape(*secondEvents)) {
		t.Error("operation shapes differ")
	}
	if slices.Equal(*firstEvents, *secondEvents) {
		t.Error("two independent clients took identical paths")
	}
}

// openBucket decrypts one bucket ciphertext with the client's key.
func openBucket(t *testing.T, c *Client, index int, sealed []byte) []byte {
	t.Helper()

	var aad [8]byte
	binary.BigEndian.PutUint64(aad[:], uint64(index))
	plain, err := c.aead.Open(nil, sealed[:nonceSize], sealed[nonceSize:],
		aad[:])
	if err != nil {
		t.Fatalf("bucket %d: %v", index, err)
	}

	return plain
}

// TestRerandomization checks that an access rewrites every bucket on its
// path under a new nonce, including buckets whose contents did not change,
// and leaves every other bucket alone.
func TestRerandomization(t *testing.T) {
	t.Parallel()

	for _, cfg := range []Config{
		{Blocks: 1, BlockSize: 16},
		{Blocks: 64, BlockSize: 16},
		{Blocks: 1000, BlockSize: 16},
	} {
		c, s := mustSetup(t, cfg, 8)
		size := s.BucketBytes()
		unchanged := 0

		for i := range min(cfg.Blocks, 32) {
			leaf := c.pos[i]
			onPath := make(map[int]bool)
			for level := 0; level <= c.geo.depth; level++ {
				onPath[c.geo.bucketIndex(level, leaf)] = true
			}

			before := bytes.Clone(s.data)
			if _, err := c.Read(i); err != nil {
				t.Fatal(err)
			}

			for index := range s.Buckets() {
				old := before[index*size : (index+1)*size]
				now := s.data[index*size : (index+1)*size]
				same := bytes.Equal(old, now)
				if !onPath[index] {
					if !same {
						t.Fatalf("bucket %d off the "+
							"path changed", index)
					}

					continue
				}

				if same {
					t.Fatalf("bucket %d on the path kept "+
						"its ciphertext", index)
				}
				if bytes.Equal(old[:nonceSize],
					now[:nonceSize]) {

					t.Fatalf("bucket %d reused its nonce",
						index)
				}
				if bytes.Equal(
					openBucket(t, c, index, old),
					openBucket(t, c, index, now),
				) {
					unchanged++
				}
			}
		}

		// The claim is about buckets whose plaintext did not change,
		// so make sure the test met some.
		if unchanged == 0 {
			t.Errorf("%+v: no unchanged bucket was rewritten", cfg)
		}
	}
}

// TestTamperDetected checks that a modified or relocated bucket fails the
// access with an error and that the client is unharmed once the server
// behaves again.
func TestTamperDetected(t *testing.T) {
	t.Parallel()

	cfg := Config{Blocks: 200, BlockSize: 16}
	c, s := mustSetup(t, cfg, 9)
	size := s.BucketBytes()
	bucket := func(index int) []byte {
		return s.data[index*size : (index+1)*size]
	}

	const block = 77
	path := wantTrace(&c.geo, c.pos[block])[:c.geo.depth+1]
	stats, held := c.Stats(), c.stash.len()

	// Flip one bit in each bucket of the path in turn: nonce, body, tag.
	for k, event := range path {
		offset := []int{0, nonceSize + 3, size - 1}[k%3]
		bucket(event.index)[offset] ^= 0x40
		if _, err := c.Read(block); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("flipped bucket %d: got %v", event.index, err)
		}
		bucket(event.index)[offset] ^= 0x40
	}

	// Swap the root's two children. Each is authentic, but not there.
	swap := func() {
		tmp := bytes.Clone(bucket(1))
		copy(bucket(1), bucket(2))
		copy(bucket(2), tmp)
	}
	swap()
	if _, err := c.Read(block); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("swapped buckets: got %v", err)
	}
	swap()

	// Nothing above may have changed the client.
	after := c.Stats()
	if after.Accesses != stats.Accesses ||
		after.UploadBytes != stats.UploadBytes ||
		c.stash.len() != held {

		t.Fatalf("failed accesses changed the client: %+v", after)
	}
	for i := range cfg.Blocks {
		got, err := c.Read(i)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, rowBytes(i, 0, cfg.BlockSize)) {
			t.Fatalf("block %d changed", i)
		}
	}
}

// TestStashStaysSmall runs 20,000 random accesses and reports the largest
// stash seen. The bound asserted is loose. The value logged is the
// measurement.
func TestStashStaysSmall(t *testing.T) {
	t.Parallel()

	const accesses = 20000
	for n, cfg := range []Config{
		{Blocks: 1 << 12, BlockSize: 8, BucketSize: 4},
		{Blocks: 1 << 12, BlockSize: 8, BucketSize: 5},
		{Blocks: 3000, BlockSize: 8, BucketSize: 4},
	} {
		name := fmt.Sprintf("N=%d/Z=%d", cfg.Blocks, cfg.BucketSize)
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c, _ := mustSetup(t, cfg, uint64(10+n))
			afterSetup := c.Stats().MaxStashBlocks

			choose := mrand.New(mrand.NewPCG(10, uint64(n)))
			var total uint64
			for range accesses {
				i := choose.IntN(cfg.Blocks)
				if _, err := c.Read(i); err != nil {
					t.Fatal(err)
				}
				total += uint64(c.Stats().StashBlocks)
			}

			stats := c.Stats()
			if stats.StashBlocks != c.stash.len() {
				t.Fatalf("stats report %d stash blocks, "+
					"have %d", stats.StashBlocks,
					c.stash.len())
			}
			if stats.MaxStashBlocks > 40 {
				t.Fatalf("stash reached %d blocks",
					stats.MaxStashBlocks)
			}
			t.Logf("max stash %d blocks (%d after setup), mean "+
				"%.3f, over %d accesses",
				stats.MaxStashBlocks, afterSetup,
				float64(total)/accesses, accesses)
		})
	}
}

// TestStashOverflowReported checks that a stash over its limit is reported
// as an error and that the client still answers correctly afterwards. One
// slot per bucket and a tiny limit make the overflow certain.
func TestStashOverflowReported(t *testing.T) {
	t.Parallel()

	cfg := Config{Blocks: 64, BlockSize: 8, BucketSize: 1}
	c, _ := mustSetup(t, cfg, 11)
	c.stashLimit = 2

	var err error
	for op := 0; op < 5000 && err == nil; op++ {
		_, err = c.Read(op % cfg.Blocks)
	}
	if !errors.Is(err, ErrStashOverflow) {
		t.Fatalf("got %v, want a stash overflow", err)
	}
	if got := c.Stats().MaxStashBlocks; got <= c.stashLimit {
		t.Fatalf("max stash %d does not exceed the limit", got)
	}

	c.stashLimit = cfg.Blocks
	for i := range cfg.Blocks {
		got, err := c.Read(i)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, rowBytes(i, 0, cfg.BlockSize)) {
			t.Fatalf("block %d changed", i)
		}
	}

}

// zeroReader is a broken random source that assigns every block to leaf 0.
type zeroReader struct{}

// Read fills p with zeros.
func (zeroReader) Read(p []byte) (int, error) {
	clear(p)

	return len(p), nil
}

// TestSetupSpillsIntoStash drives the bulk build with every block on one
// path. The blocks the path cannot hold must land in the stash and stay
// readable, and a spill over the limit must be an error. It also covers a
// stash that is far from empty for a whole run.
func TestSetupSpillsIntoStash(t *testing.T) {
	t.Parallel()

	// L = 7, so the one path holds 8 buckets of 4 and 96 blocks spill.
	cfg := Config{Blocks: 128, BlockSize: 8}
	row := func(i int) []byte {
		return rowBytes(i, 0, cfg.BlockSize)
	}
	c, _, err := Setup(cfg, row, zeroReader{})
	if err != nil {
		t.Fatal(err)
	}
	for round := range 3 {
		for i := range cfg.Blocks {
			got, err := c.Read(i)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, row(i)) {
				t.Fatalf("round %d: block %d is wrong", round,
					i)
			}
		}
	}
	stats := c.Stats()
	if stats.StashBlocks != 96 || stats.MaxStashBlocks != 96 {
		t.Fatalf("stash holds %d blocks, max %d, want 96",
			stats.StashBlocks, stats.MaxStashBlocks)
	}
	if want := 4*128 + 96*(8+8) + 32; c.StateBytes() != want {
		t.Fatalf("state %d bytes, want %d", c.StateBytes(), want)
	}

	// L = 10, so the path holds 44 blocks and 980 spill.
	cfg.Blocks = 1024
	_, _, err = Setup(cfg, row, zeroReader{})
	if !errors.Is(err, ErrStashOverflow) {
		t.Fatalf("setup with 980 spilled blocks: got %v", err)
	}
}

// TestByteAccounting checks the client's counters against the server's, and
// both against the closed forms, after setup and after every access.
func TestByteAccounting(t *testing.T) {
	t.Parallel()

	tests := []Config{
		{Blocks: 1, BlockSize: 16},
		{Blocks: 2, BlockSize: 5, BucketSize: 2},
		{Blocks: 100, BlockSize: 64},
		{Blocks: 1000, BlockSize: 24, BucketSize: 5},
		{Blocks: 1 << 12, BlockSize: 256},
		{Blocks: 1<<12 + 1, BlockSize: 256},
	}
	for n, cfg := range tests {
		c, s := mustSetup(t, cfg, uint64(12+n))

		levels := Levels(cfg)
		bucket := uint64(BucketBytes(cfg))
		down, up := AccessBytes(cfg)
		if uint64(down) != uint64(levels)*bucket || down != up {
			t.Fatalf("%+v: access bytes %d/%d", cfg, down, up)
		}
		if s.BucketBytes() != BucketBytes(cfg) ||
			s.Buckets() != 1<<levels-1 {

			t.Fatalf("%+v: server holds %d buckets of %d bytes",
				cfg, s.Buckets(), s.BucketBytes())
		}

		// Setup uploads every bucket exactly once and reads nothing.
		stats, server := c.Stats(), s.Stats()
		tree := TreeBytes(cfg)
		wantStats := Stats{
			SetupUploadBytes: tree,
			StashBlocks:      stats.StashBlocks,
			MaxStashBlocks:   stats.StashBlocks,
			TreeBytes:        tree,
			Levels:           levels,
		}
		if stats != wantStats {
			t.Fatalf("%+v: after setup %+v, want %+v", cfg, stats,
				wantStats)
		}
		wantServer := ServerStats{
			BucketsWritten: uint64(s.Buckets()),
			BytesWritten:   tree,
		}
		if server != wantServer || s.StorageBytes() != tree ||
			uint64(len(s.data)) != tree {

			t.Fatalf("%+v: server after setup %+v, want %+v", cfg,
				server, wantServer)
		}

		choose := mrand.New(mrand.NewPCG(12, uint64(n)))
		for op := range 300 {
			i := choose.IntN(cfg.Blocks)
			var err error
			if op%2 == 0 {
				_, err = c.Read(i)
			} else {
				err = c.Write(i, rowBytes(i, 1, cfg.BlockSize))
			}
			if err != nil {
				t.Fatal(err)
			}

			next, nextServer := c.Stats(), s.Stats()
			moved := [4]uint64{
				next.Accesses - stats.Accesses,
				next.DownloadBytes - stats.DownloadBytes,
				next.UploadBytes - stats.UploadBytes,
				next.BucketsTouched - stats.BucketsTouched,
			}
			wantMoved := [4]uint64{
				1, uint64(down), uint64(up), uint64(2 * levels),
			}
			if moved != wantMoved ||
				next.SetupUploadBytes != tree ||
				next.TreeBytes != tree {

				t.Fatalf("%+v: access moved %v, want %v", cfg,
					moved, wantMoved)
			}

			served := [4]uint64{
				nextServer.BucketsRead - server.BucketsRead,
				nextServer.BucketsWritten -
					server.BucketsWritten,
				nextServer.BytesRead - server.BytesRead,
				nextServer.BytesWritten - server.BytesWritten,
			}
			wantServed := [4]uint64{
				uint64(levels), uint64(levels), uint64(down),
				uint64(up),
			}
			if served != wantServed {
				t.Fatalf("%+v: server served %v, want %v", cfg,
					served, wantServed)
			}
			stats, server = next, nextServer

			// Client state is the position map, the stash and
			// the key.
			state := ClientStateBytes(cfg) + keySize +
				uint64(stats.StashBlocks)*
					uint64(8+cfg.BlockSize)
			if uint64(c.StateBytes()) != state {
				t.Fatalf("%+v: state %d bytes, want %d", cfg,
					c.StateBytes(), state)
			}
		}

		// The two sides agree on the totals.
		if server.BytesRead != stats.DownloadBytes ||
			server.BytesWritten != stats.SetupUploadBytes+
				stats.UploadBytes ||
			server.BucketsRead+server.BucketsWritten !=
				stats.BucketsTouched+uint64(s.Buckets()) {

			t.Fatalf("%+v: client %+v and server %+v disagree",
				cfg, stats, server)
		}
	}
}

// TestServerBounds checks that the server rejects bad indices and buffers
// without counting them.
func TestServerBounds(t *testing.T) {
	t.Parallel()

	_, s := mustSetup(t, Config{Blocks: 9, BlockSize: 8}, 13)
	before := s.Stats()
	good := make([]byte, s.BucketBytes())

	for _, index := range []int{-1, s.Buckets(), math.MaxInt,
		math.MinInt} {

		err := s.ReadBucket(index, good)
		if !errors.Is(err, ErrBucketIndex) {
			t.Errorf("read %d: got %v", index, err)
		}
		err = s.WriteBucket(index, good)
		if !errors.Is(err, ErrBucketIndex) {
			t.Errorf("write %d: got %v", index, err)
		}
	}
	for _, size := range []int{0, len(good) - 1, len(good) + 1} {
		buf := make([]byte, size)
		if err := s.ReadBucket(0, buf); !errors.Is(err, ErrBucketSize) {
			t.Errorf("read into %d bytes: got %v", size, err)
		}
		err := s.WriteBucket(0, buf)
		if !errors.Is(err, ErrBucketSize) {
			t.Errorf("write of %d bytes: got %v", size, err)
		}
	}
	if s.Stats() != before {
		t.Error("rejected calls changed the counters")
	}
}

// FuzzConfig checks that no config makes the closed forms or Setup panic and
// that the closed forms agree with each other and with a built tree.
func FuzzConfig(f *testing.F) {
	f.Add(1, 1, 0)
	f.Add(5, 7, 3)
	f.Add(1024, 32, 4)
	f.Add(0, 0, 0)
	f.Add(-1, 16, 4)
	f.Add(MaxBlocks, MaxBlockSize, MaxBucketSize)
	f.Add(MaxBlocks+1, 1, 1)
	f.Add(math.MaxInt, math.MaxInt, math.MaxInt)
	f.Add(math.MinInt, math.MinInt, math.MinInt)

	f.Fuzz(func(t *testing.T, blocks, blockSize, bucketSize int) {
		cfg := Config{
			Blocks:     blocks,
			BlockSize:  blockSize,
			BucketSize: bucketSize,
		}
		levels, bucket := Levels(cfg), BucketBytes(cfg)
		down, up := AccessBytes(cfg)
		tree, state := TreeBytes(cfg), ClientStateBytes(cfg)

		if cfg.Validate() != nil {
			if levels != 0 || bucket != 0 || down != 0 || up != 0 ||
				tree != 0 || state != 0 {

				t.Fatalf("%+v: invalid but not free", cfg)
			}

			return
		}

		z := bucketSize
		if z == 0 {
			z = DefaultBucketSize
		}
		leaves := uint64(1) << (levels - 1)
		switch {
		case leaves < uint64(blocks),
			levels > 1 && leaves/2 >= uint64(blocks),
			bucket != 28+z*(8+blockSize),
			down != levels*bucket, up != down,
			tree != (2*leaves-1)*uint64(bucket),
			state != 4*uint64(blocks):

			t.Fatalf("%+v: inconsistent closed forms", cfg)
		}

		// Build the small ones and read a few blocks back.
		if tree > 1<<20 {
			return
		}
		c, s, err := Setup(cfg, func(i int) []byte {
			return rowBytes(i, 0, blockSize)
		}, testRNG(uint64(blocks)))
		if errors.Is(err, ErrStashOverflow) {
			return
		}
		if err != nil {
			t.Fatalf("%+v: %v", cfg, err)
		}
		if s.StorageBytes() != tree {
			t.Fatalf("%+v: built %d bytes, want %d", cfg,
				s.StorageBytes(), tree)
		}
		for i := 0; i < blocks; i += max(blocks/16, 1) {
			got, err := c.Read(i)
			if errors.Is(err, ErrStashOverflow) {
				return
			}
			if err != nil {
				t.Fatalf("%+v: read %d: %v", cfg, i, err)
			}
			if !bytes.Equal(got, rowBytes(i, 0, blockSize)) {
				t.Fatalf("%+v: block %d is wrong", cfg, i)
			}
		}
	})
}

// BenchmarkAccess measures one oblivious read against an in-memory server
// with randomness from crypto/rand. It reports the ciphertext bytes moved in
// each direction, the buckets the server touched and, once per size, the
// time the bulk setup took and the bytes it uploaded.
func BenchmarkAccess(b *testing.B) {
	for _, logBlocks := range []int{16, 20} {
		name := fmt.Sprintf("N=2^%d/B=256", logBlocks)
		b.Run(name, func(b *testing.B) {
			cfg := Config{Blocks: 1 << logBlocks, BlockSize: 256}

			row := make([]byte, cfg.BlockSize)
			start := time.Now()
			c, s, err := Setup(cfg, func(i int) []byte {
				binary.BigEndian.PutUint64(row, uint64(i))

				return row
			}, nil)
			if err != nil {
				b.Fatal(err)
			}
			setup := time.Since(start)

			before, serverBefore := c.Stats(), s.Stats()
			x := uint64(logBlocks)
			b.ReportAllocs()
			for b.Loop() {
				// A fixed pseudo-random walk over the blocks.
				x = x*6364136223846793005 + 1442695040888963407
				i := int(x >> 40 & uint64(cfg.Blocks-1))

				got, err := c.Read(i)
				if err != nil {
					b.Fatal(err)
				}
				if binary.BigEndian.Uint64(got) != uint64(i) {
					b.Fatalf("block %d is wrong", i)
				}
			}
			b.StopTimer()

			after, serverAfter := c.Stats(), s.Stats()
			n := float64(after.Accesses - before.Accesses)
			b.ReportMetric(float64(after.DownloadBytes-
				before.DownloadBytes)/n, "down-B/op")
			b.ReportMetric(float64(after.UploadBytes-
				before.UploadBytes)/n, "up-B/op")
			b.ReportMetric(float64(after.BucketsTouched-
				before.BucketsTouched)/n, "buckets/op")
			b.ReportMetric(float64(serverAfter.BytesRead+
				serverAfter.BytesWritten-
				serverBefore.BytesRead-
				serverBefore.BytesWritten)/n, "server-B/op")
			b.ReportMetric(float64(after.MaxStashBlocks),
				"max-stash-blocks")
			b.ReportMetric(float64(setup.Milliseconds()),
				"setup-ms")
			b.ReportMetric(float64(after.SetupUploadBytes)/(1<<20),
				"setup-upload-MiB")
			b.ReportMetric(float64(c.StateBytes())/(1<<20),
				"client-state-MiB")
		})
	}
}
