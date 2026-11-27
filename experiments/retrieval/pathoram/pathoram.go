package pathoram

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"runtime"
	"sync"
	"sync/atomic"
)

const (
	// DefaultBucketSize is the bucket capacity Z used when
	// Config.BucketSize is zero. Four slots is the capacity for which the
	// Path ORAM paper proves a negligible stash overflow probability.
	DefaultBucketSize = 4

	// MaxBlocks bounds Config.Blocks. Leaf labels are stored as uint32 and
	// bucket indices as int, and 2^30 blocks keep both in range on every
	// platform.
	MaxBlocks = 1 << 30

	// MaxBlockSize bounds Config.BlockSize in bytes.
	MaxBlockSize = 1 << 20

	// MaxBucketSize bounds Config.BucketSize in slots.
	MaxBucketSize = 255

	// MaxBucketBytes bounds the ciphertext size of one bucket in bytes.
	// Together with MaxBlocks it keeps every closed form in this package
	// within int and uint64.
	MaxBucketBytes = 1 << 24

	// MaxSetupTreeBytes bounds the tree that Setup will allocate. The
	// server keeps the whole tree in memory, so Setup refuses larger
	// configurations before allocating. The closed forms accept them.
	MaxSetupTreeBytes = 1 << 34

	// StashLimit is the number of blocks the stash may hold after an
	// access before the client reports ErrStashOverflow. Correct
	// parameters keep the stash far below it.
	StashLimit = 200

	// keySize is the AES-256 key size in bytes.
	keySize = 32

	// nonceSize is the AES-GCM nonce size in bytes.
	nonceSize = 12

	// tagSize is the AES-GCM authentication tag size in bytes.
	tagSize = 16

	// idSize is the size of the block identifier that starts every slot.
	idSize = 8

	// posEntrySize is the size of one position map entry in bytes.
	posEntrySize = 4

	// dummyID marks an empty slot. No logical block uses it because block
	// identifiers are below MaxBlocks.
	dummyID = math.MaxUint64

	// emptySlot marks an unassigned slot while Setup builds the tree.
	emptySlot = math.MaxUint32
)

var (
	// ErrInvalidConfig is returned when a Config is outside the bounds
	// this package supports.
	ErrInvalidConfig = errors.New("pathoram: invalid config")

	// ErrTreeTooLarge is returned by Setup when the tree would exceed
	// MaxSetupTreeBytes or the address space.
	ErrTreeTooLarge = errors.New("pathoram: tree too large to build")

	// ErrBlockIndex is returned when a logical block index is outside
	// [0, Blocks).
	ErrBlockIndex = errors.New("pathoram: block index out of range")

	// ErrBlockSize is returned when a payload is not exactly BlockSize
	// bytes.
	ErrBlockSize = errors.New("pathoram: payload is not BlockSize bytes")

	// ErrBucketIndex is returned by the server when a bucket index is
	// outside the tree.
	ErrBucketIndex = errors.New("pathoram: bucket index out of range")

	// ErrBucketSize is returned by the server when a buffer is not exactly
	// one bucket ciphertext long.
	ErrBucketSize = errors.New("pathoram: wrong bucket ciphertext size")

	// ErrCorrupt is returned when a bucket fails authentication or its
	// contents contradict the client's state.
	ErrCorrupt = errors.New("pathoram: inconsistent server state")

	// ErrStashOverflow is returned when the stash holds more than
	// StashLimit blocks after an access. The access itself completed and
	// the client remains consistent.
	ErrStashOverflow = errors.New("pathoram: stash exceeds limit")
)

// Config selects the size of an ORAM.
type Config struct {
	// Blocks is the number of logical blocks N, in [1, MaxBlocks].
	Blocks int

	// BlockSize is the payload size of every block in bytes, in
	// [1, MaxBlockSize].
	BlockSize int

	// BucketSize is the bucket capacity Z in slots, in [1, MaxBucketSize].
	// Zero selects DefaultBucketSize.
	BucketSize int
}

// Validate reports whether the config is within the bounds this package
// supports. It returns an error wrapping ErrInvalidConfig otherwise.
func (cfg Config) Validate() error {
	_, err := newGeometry(cfg)

	return err
}

// geometry holds every size derived from a validated Config.
type geometry struct {
	// blocks is the number of logical blocks N.
	blocks int

	// blockSize is the payload size in bytes.
	blockSize int

	// bucketSize is the bucket capacity Z in slots.
	bucketSize int

	// depth is L, the number of levels below the root.
	depth int

	// leafMask is 2^L - 1. A leaf label is a uint32 in [0, 2^L).
	leafMask uint32

	// buckets is the number of buckets in the tree, 2^(L+1) - 1.
	buckets int

	// slotBytes is the plaintext size of one slot, idSize + blockSize.
	slotBytes int

	// plainBytes is the plaintext size of one bucket.
	plainBytes int

	// bucketBytes is the ciphertext size of one bucket.
	bucketBytes int
}

// newGeometry validates cfg and derives the tree shape. The tree has
// L = ceil(log2(N)) levels below the root, so it has 2^L >= N leaves. Every
// product is bounded before it is formed, so none can overflow int.
func newGeometry(cfg Config) (geometry, error) {
	bucketSize := cfg.BucketSize
	if bucketSize == 0 {
		bucketSize = DefaultBucketSize
	}

	switch {
	case cfg.Blocks < 1 || cfg.Blocks > MaxBlocks:
		return geometry{}, fmt.Errorf("%w: blocks %d not in [1, %d]",
			ErrInvalidConfig, cfg.Blocks, MaxBlocks)

	case cfg.BlockSize < 1 || cfg.BlockSize > MaxBlockSize:
		return geometry{}, fmt.Errorf("%w: block size %d not in "+
			"[1, %d]", ErrInvalidConfig, cfg.BlockSize,
			MaxBlockSize)

	case bucketSize < 1 || bucketSize > MaxBucketSize:
		return geometry{}, fmt.Errorf("%w: bucket size %d not in "+
			"[1, %d]", ErrInvalidConfig, cfg.BucketSize,
			MaxBucketSize)
	}

	// At most 255 * (2^20 + 8) < 2^28, which fits a 32-bit int.
	slotBytes := idSize + cfg.BlockSize
	plainBytes := bucketSize * slotBytes
	bucketBytes := nonceSize + plainBytes + tagSize
	if bucketBytes > MaxBucketBytes {
		return geometry{}, fmt.Errorf("%w: bucket of %d bytes exceeds "+
			"%d", ErrInvalidConfig, bucketBytes, MaxBucketBytes)
	}

	// Blocks is at most 2^30, so depth is at most 30 and the bucket count
	// is at most 2^31 - 1.
	depth := bits.Len32(uint32(cfg.Blocks - 1))

	return geometry{
		blocks:      cfg.Blocks,
		blockSize:   cfg.BlockSize,
		bucketSize:  bucketSize,
		depth:       depth,
		leafMask:    uint32(1)<<depth - 1,
		buckets:     int(uint32(1)<<(depth+1) - 1),
		slotBytes:   slotBytes,
		plainBytes:  plainBytes,
		bucketBytes: bucketBytes,
	}, nil
}

// bucketIndex returns the index of the bucket at the given level on the path
// from the root to leaf. Buckets are numbered in heap order: the root is 0,
// level l occupies [2^l - 1, 2^(l+1) - 1) and the children of bucket b are
// 2b + 1 and 2b + 2. Level 0 is the root and level L holds the leaves.
func (g *geometry) bucketIndex(level int, leaf uint32) int {
	return 1<<level - 1 + int(leaf>>(g.depth-level))
}

// treeBytes returns the server storage in bytes. It is at most 2^55.
func (g *geometry) treeBytes() uint64 {
	return uint64(g.buckets) * uint64(g.bucketBytes)
}

// Levels returns the number of buckets on one path, L + 1, where
// L = ceil(log2(Blocks)). It returns zero for an invalid config.
func Levels(cfg Config) int {
	g, err := newGeometry(cfg)
	if err != nil {
		return 0
	}

	return g.depth + 1
}

// BucketBytes returns the ciphertext size of one bucket in bytes: a 12-byte
// nonce, Z slots of 8 + BlockSize bytes and a 16-byte tag. It returns zero
// for an invalid config.
func BucketBytes(cfg Config) int {
	g, err := newGeometry(cfg)
	if err != nil {
		return 0
	}

	return g.bucketBytes
}

// AccessBytes returns the ciphertext bytes one access moves from the server
// to the client and from the client to the server. Both equal
// Levels * BucketBytes. They exclude request framing. It returns zeros for an
// invalid config.
func AccessBytes(cfg Config) (down, up int) {
	g, err := newGeometry(cfg)
	if err != nil {
		return 0, 0
	}

	// At most 31 * 2^24 < 2^31.
	path := (g.depth + 1) * g.bucketBytes

	return path, path
}

// TreeBytes returns the server storage in bytes, (2^(L+1) - 1) * BucketBytes.
// It is also the number of bytes Setup uploads. It returns zero for an invalid
// config.
func TreeBytes(cfg Config) uint64 {
	g, err := newGeometry(cfg)
	if err != nil {
		return 0
	}

	return g.treeBytes()
}

// ClientStateBytes returns the size of the position map in bytes, 4 * Blocks.
// The key and the stash are extra and are included in Client.StateBytes. It
// returns zero for an invalid config.
func ClientStateBytes(cfg Config) uint64 {
	g, err := newGeometry(cfg)
	if err != nil {
		return 0
	}

	return posEntrySize * uint64(g.blocks)
}

// ServerStats counts the bucket operations a Server has performed since it
// was created, including those made by Setup.
type ServerStats struct {
	// BucketsRead is the number of ReadBucket calls that succeeded.
	BucketsRead uint64

	// BucketsWritten is the number of WriteBucket calls that succeeded.
	BucketsWritten uint64

	// BytesRead is the number of ciphertext bytes returned to the client.
	BytesRead uint64

	// BytesWritten is the number of ciphertext bytes stored for the
	// client.
	BytesWritten uint64
}

// Server is the untrusted party. It stores one fixed-size ciphertext per
// bucket and never sees a key. It exposes only whole-bucket reads and writes,
// and it counts them, so its counters are the view an operator would have. A
// Server is safe for concurrent use.
type Server struct {
	mu sync.Mutex

	// bucketBytes is the size of every bucket ciphertext.
	bucketBytes int

	// buckets is the number of buckets in the tree.
	buckets int

	// data holds the bucket ciphertexts in heap order, bucketBytes each.
	data []byte

	stats ServerStats

	// trace, when set, observes every successful operation in order. It
	// is the server's view of an access and exists for tests.
	trace func(write bool, index int)
}

// newServer allocates an empty tree. The caller has already bounded the
// product of the two sizes by MaxSetupTreeBytes and by the address space.
func newServer(g *geometry) *Server {
	return &Server{
		bucketBytes: g.bucketBytes,
		buckets:     g.buckets,
		data:        make([]byte, g.buckets*g.bucketBytes),
	}
}

// bucket returns the storage for one bucket after checking the index and the
// length of the caller's buffer. The caller holds the mutex.
func (s *Server) bucket(index, size int) ([]byte, error) {
	if index < 0 || index >= s.buckets {
		return nil, fmt.Errorf("%w: %d not in [0, %d)", ErrBucketIndex,
			index, s.buckets)
	}
	if size != s.bucketBytes {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrBucketSize,
			size, s.bucketBytes)
	}

	start := index * s.bucketBytes

	return s.data[start : start+s.bucketBytes], nil
}

// ReadBucket copies the ciphertext of the bucket at index into dst, which
// must be exactly BucketBytes long. The index is in [0, Buckets).
func (s *Server) ReadBucket(index int, dst []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	bucket, err := s.bucket(index, len(dst))
	if err != nil {
		return err
	}

	copy(dst, bucket)
	s.stats.BucketsRead++
	s.stats.BytesRead += uint64(len(dst))
	if s.trace != nil {
		s.trace(false, index)
	}

	return nil
}

// WriteBucket replaces the ciphertext of the bucket at index with a copy of
// ciphertext, which must be exactly BucketBytes long. The index is in
// [0, Buckets).
func (s *Server) WriteBucket(index int, ciphertext []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	bucket, err := s.bucket(index, len(ciphertext))
	if err != nil {
		return err
	}

	copy(bucket, ciphertext)
	s.stats.BucketsWritten++
	s.stats.BytesWritten += uint64(len(ciphertext))
	if s.trace != nil {
		s.trace(true, index)
	}

	return nil
}

// Buckets returns the number of buckets in the tree.
func (s *Server) Buckets() int {
	return s.buckets
}

// BucketBytes returns the size of every bucket ciphertext in bytes.
func (s *Server) BucketBytes() int {
	return s.bucketBytes
}

// StorageBytes returns the size of the stored tree in bytes.
func (s *Server) StorageBytes() uint64 {
	return uint64(s.buckets) * uint64(s.bucketBytes)
}

// Stats returns the server's operation counters.
func (s *Server) Stats() ServerStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.stats
}

// Stats is the client's account of what the ORAM has cost so far.
type Stats struct {
	// Accesses is the number of completed Read and Write calls.
	Accesses uint64

	// DownloadBytes is the ciphertext bytes moved from the server to the
	// client by accesses.
	DownloadBytes uint64

	// UploadBytes is the ciphertext bytes moved from the client to the
	// server by accesses. Setup is counted separately.
	UploadBytes uint64

	// SetupUploadBytes is the ciphertext bytes uploaded to build the
	// tree. It equals TreeBytes.
	SetupUploadBytes uint64

	// BucketsTouched is the number of server buckets read plus the number
	// written by accesses. It is what an enclave-hosted client costs its
	// host per access, in buckets. Setup is not included.
	BucketsTouched uint64

	// StashBlocks is the number of blocks in the stash now.
	StashBlocks int

	// MaxStashBlocks is the largest number of blocks the stash has held
	// between accesses, including the stash Setup left behind.
	MaxStashBlocks int

	// TreeBytes is the server storage in bytes.
	TreeBytes uint64

	// Levels is the number of buckets on one path, L + 1.
	Levels int
}

// stash holds the blocks the client keeps outside the tree. The three slices
// are parallel: entry j has identifier ids[j], is assigned to leaves[j] and
// owns data[j*blockSize : (j+1)*blockSize]. The backing arrays are reused
// across accesses.
type stash struct {
	blockSize int
	ids       []uint64
	leaves    []uint32
	data      []byte
}

// len returns the number of blocks in the stash.
func (s *stash) len() int {
	return len(s.ids)
}

// payload returns the payload of entry j. The slice aliases the stash.
func (s *stash) payload(j int) []byte {
	return s.data[j*s.blockSize : (j+1)*s.blockSize]
}

// add appends a block. It copies payload, which is blockSize bytes.
func (s *stash) add(id uint64, leaf uint32, payload []byte) {
	s.ids = append(s.ids, id)
	s.leaves = append(s.leaves, leaf)
	s.data = append(s.data, payload...)
}

// remove deletes entry j by moving the last entry into its place.
func (s *stash) remove(j int) {
	last := len(s.ids) - 1
	if j != last {
		s.ids[j] = s.ids[last]
		s.leaves[j] = s.leaves[last]
		copy(s.payload(j), s.payload(last))
	}
	s.truncate(last)
}

// truncate drops every entry from index n on.
func (s *stash) truncate(n int) {
	s.ids = s.ids[:n]
	s.leaves = s.leaves[:n]
	s.data = s.data[:n*s.blockSize]
}

// find returns the index of the entry with the given identifier, or -1.
func (s *stash) find(id uint64) int {
	for j, have := range s.ids {
		if have == id {
			return j
		}
	}

	return -1
}

// Client is the trusted party. It owns the key, the position map and the
// stash, and it reaches the tree only through the Server's bucket operations.
// A Client is not safe for concurrent use.
type Client struct {
	geo    geometry
	server *Server
	rng    io.Reader

	// key is the AES-256 key. It is kept so StateBytes describes state
	// the client really holds.
	key  [keySize]byte
	aead cipher.AEAD

	// pos maps each logical block to the leaf whose path holds it.
	pos []uint32

	stash      stash
	stashLimit int
	stats      Stats

	// fault is set when a path write fails part way. The tree and the
	// stash may then disagree, so every later access returns it.
	fault error

	// random is the randomness for one access: a big-endian uint32 whose
	// low L bits are the new leaf, then one 12-byte nonce per level, root
	// first.
	random []byte

	// plain and sealed are scratch buffers for one bucket.
	plain  []byte
	sealed []byte

	// aad is the big-endian bucket index bound to each ciphertext.
	aad [8]byte
}

// Setup builds an ORAM holding rows(i) for i in [0, Blocks) and returns its
// client and server. A nil rng selects crypto/rand.
//
// Setup is a bulk build. It assigns every block an independent uniform leaf,
// places each block in the deepest bucket on its path that still has room and
// keeps the remainder in the stash. It then encrypts every bucket and uploads
// it through Server.WriteBucket, so SetupUploadBytes is the size of the whole
// tree. The build packs blocks deeper than N sequential writes would, so the
// stash it leaves is usually empty. Leaves are independent and uniform in
// both cases, and the server sees only ciphertexts either way.
//
// The rows callback must return exactly BlockSize bytes. Setup calls it once
// per block from the calling goroutine, in no particular order, and copies
// the result before the next call. Setup reads rng from the calling goroutine
// only, in a fixed order, so a deterministic reader reproduces the same tree.
func Setup(cfg Config, rows func(i int) []byte, rng io.Reader) (*Client,
	*Server, error) {

	geo, err := newGeometry(cfg)
	if err != nil {
		return nil, nil, err
	}
	if rows == nil {
		return nil, nil, fmt.Errorf("%w: nil rows", ErrInvalidConfig)
	}
	if rng == nil {
		rng = rand.Reader
	}

	// Bound every allocation below by the tree size. The position map and
	// the slot table are each smaller than the tree.
	treeBytes := geo.treeBytes()
	if treeBytes > MaxSetupTreeBytes || treeBytes > math.MaxInt {
		return nil, nil, fmt.Errorf("%w: %d bytes exceeds %d",
			ErrTreeTooLarge, treeBytes, uint64(MaxSetupTreeBytes))
	}

	c := &Client{
		geo:        geo,
		rng:        rng,
		stash:      stash{blockSize: geo.blockSize},
		stashLimit: StashLimit,
		random:     make([]byte, 4+nonceSize*(geo.depth+1)),
		plain:      make([]byte, geo.plainBytes),
		sealed:     make([]byte, geo.bucketBytes),
	}
	if _, err := io.ReadFull(rng, c.key[:]); err != nil {
		return nil, nil, fmt.Errorf("pathoram: reading key: %w", err)
	}
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return nil, nil, err
	}
	c.aead, err = cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}

	if err := c.assignLeaves(); err != nil {
		return nil, nil, err
	}
	slots, spill := c.placeBlocks()
	if len(spill) > c.stashLimit {
		return nil, nil, fmt.Errorf("%w: setup left %d blocks, limit "+
			"%d", ErrStashOverflow, len(spill), c.stashLimit)
	}
	for _, id := range spill {
		row, err := checkedRow(rows, int(id), geo.blockSize)
		if err != nil {
			return nil, nil, err
		}
		c.stash.add(uint64(id), c.pos[id], row)
	}

	c.server = newServer(&geo)
	uploaded, err := c.upload(slots, rows)
	if err != nil {
		return nil, nil, err
	}

	c.stats = Stats{
		SetupUploadBytes: uploaded,
		StashBlocks:      c.stash.len(),
		MaxStashBlocks:   c.stash.len(),
		TreeBytes:        c.server.StorageBytes(),
		Levels:           geo.depth + 1,
	}

	return c, c.server, nil
}

// checkedRow fetches one row and checks its length.
func checkedRow(rows func(i int) []byte, i, blockSize int) ([]byte, error) {
	row := rows(i)
	if len(row) != blockSize {
		return nil, fmt.Errorf("%w: row %d has %d bytes, want %d",
			ErrBlockSize, i, len(row), blockSize)
	}

	return row, nil
}

// leafFrom decodes a leaf label from the first four bytes of b. The bytes are
// a big-endian uint32 and the label is its low L bits. The leaf count is a
// power of two, so masking uniform bits is exactly uniform and needs no
// rejection.
func (g *geometry) leafFrom(b []byte) uint32 {
	return binary.BigEndian.Uint32(b) & g.leafMask
}

// assignLeaves fills the position map with independent uniform leaves, read
// from the rng in block order.
func (c *Client) assignLeaves() error {
	const batch = 1 << 14

	c.pos = make([]uint32, c.geo.blocks)
	buf := make([]byte, posEntrySize*min(batch, c.geo.blocks))
	for start := 0; start < len(c.pos); start += batch {
		part := c.pos[start:min(start+batch, len(c.pos))]
		raw := buf[:posEntrySize*len(part)]
		if _, err := io.ReadFull(c.rng, raw); err != nil {
			return fmt.Errorf("pathoram: reading leaves: %w", err)
		}
		for j := range part {
			part[j] = c.geo.leafFrom(raw[posEntrySize*j:])
		}
	}

	return nil
}

// placeBlocks assigns every block to a slot of the deepest bucket on its
// path that has room. It returns the slot table, which holds a block
// identifier or emptySlot for each of the buckets * Z slots, and the blocks
// that found no room and belong in the stash.
func (c *Client) placeBlocks() (slots []uint32, spill []uint32) {
	z := c.geo.bucketSize
	slots = make([]uint32, c.geo.buckets*z)
	for j := range slots {
		slots[j] = emptySlot
	}

nextBlock:
	for id, leaf := range c.pos {
		for level := c.geo.depth; level >= 0; level-- {
			first := c.geo.bucketIndex(level, leaf) * z
			for j := first; j < first+z; j++ {
				if slots[j] == emptySlot {
					slots[j] = uint32(id)

					continue nextBlock
				}
			}
		}
		spill = append(spill, uint32(id))
	}

	return slots, spill
}

// setupChunk is a run of consecutive buckets on its way to being encrypted.
type setupChunk struct {
	// first is the index of the first bucket and count the number of
	// buckets.
	first, count int

	// plain holds count bucket plaintexts and nonces count nonces.
	plain, nonces []byte
}

// upload encrypts every bucket described by the slot table and writes it to
// the server. The calling goroutine fills plaintexts and draws nonces in
// bucket order, and a pool of workers seals and uploads them. It returns the
// number of ciphertext bytes uploaded.
func (c *Client) upload(slots []uint32, rows func(i int) []byte) (uint64,
	error) {

	geo := &c.geo

	// Chunks of about 256 KiB keep the workers busy without holding much
	// plaintext in flight.
	perChunk := min(max((1<<18)/geo.plainBytes, 1), geo.buckets)
	workers := max(min(runtime.GOMAXPROCS(0), geo.buckets/perChunk), 1)

	// Every chunk is always in exactly one of the two channels or in a
	// goroutine's hands, so neither send below can block forever.
	work := make(chan *setupChunk, 2*workers)
	free := make(chan *setupChunk, 2*workers)
	for range 2 * workers {
		free <- &setupChunk{
			plain:  make([]byte, perChunk*geo.plainBytes),
			nonces: make([]byte, perChunk*nonceSize),
		}
	}

	var (
		wg       sync.WaitGroup
		uploaded atomic.Uint64
		failed   atomic.Bool
		errOnce  sync.Once
		sealErr  error
	)
	for range workers {
		wg.Go(func() {
			sealed := make([]byte, geo.bucketBytes)
			for chunk := range work {
				if !failed.Load() {
					n, err := c.sealChunk(chunk, sealed)
					uploaded.Add(n)
					if err != nil {
						errOnce.Do(func() {
							sealErr = err
						})
						failed.Store(true)
					}
				}
				free <- chunk
			}
		})
	}

	var fillErr error
	for first := 0; first < geo.buckets; first += perChunk {
		if failed.Load() {
			break
		}

		chunk := <-free
		chunk.first = first
		chunk.count = min(perChunk, geo.buckets-first)
		fillErr = c.fillChunk(chunk, slots, rows)
		if fillErr != nil {
			break
		}
		work <- chunk
	}
	close(work)
	wg.Wait()

	if fillErr != nil {
		return 0, fillErr
	}
	if sealErr != nil {
		return 0, sealErr
	}

	return uploaded.Load(), nil
}

// fillChunk writes the plaintext of every bucket in the chunk and draws one
// nonce per bucket from the rng.
func (c *Client) fillChunk(chunk *setupChunk, slots []uint32,
	rows func(i int) []byte) error {

	geo := &c.geo
	z := geo.bucketSize

	nonces := chunk.nonces[:chunk.count*nonceSize]
	if _, err := io.ReadFull(c.rng, nonces); err != nil {
		return fmt.Errorf("pathoram: reading nonces: %w", err)
	}

	for j, id := range slots[chunk.first*z : (chunk.first+chunk.count)*z] {
		slot := chunk.plain[j*geo.slotBytes : (j+1)*geo.slotBytes]
		if id == emptySlot {
			putDummy(slot)

			continue
		}

		row, err := checkedRow(rows, int(id), geo.blockSize)
		if err != nil {
			return err
		}
		putBlock(slot, uint64(id), row)
	}

	return nil
}

// sealChunk encrypts and uploads every bucket in the chunk. It returns the
// number of ciphertext bytes the server accepted.
func (c *Client) sealChunk(chunk *setupChunk, sealed []byte) (uint64, error) {
	geo := &c.geo

	var (
		aad      [8]byte
		uploaded uint64
	)
	for k := range chunk.count {
		index := chunk.first + k
		plain := chunk.plain[k*geo.plainBytes : (k+1)*geo.plainBytes]
		nonce := chunk.nonces[k*nonceSize : (k+1)*nonceSize]

		sealBucket(c.aead, sealed, nonce, plain, &aad, index)
		if err := c.server.WriteBucket(index, sealed); err != nil {
			return uploaded, err
		}
		uploaded += uint64(len(sealed))
	}

	return uploaded, nil
}

// putBlock encodes a real block into a slot. A slot is the block identifier
// as a big-endian uint64 followed by BlockSize payload bytes. The identifier
// is in [0, Blocks).
func putBlock(slot []byte, id uint64, payload []byte) {
	binary.BigEndian.PutUint64(slot, id)
	copy(slot[idSize:], payload)
}

// putDummy encodes an empty slot: the reserved identifier 2^64 - 1 as a
// big-endian uint64 followed by BlockSize zero bytes.
func putDummy(slot []byte) {
	binary.BigEndian.PutUint64(slot, dummyID)
	clear(slot[idSize:])
}

// sealBucket encrypts one bucket into sealed, which is exactly BucketBytes
// long. The ciphertext is the 12-byte nonce, then the AES-256-GCM encryption
// of the Z slots, then the 16-byte tag. The bucket index, as a big-endian
// uint64, is the additional authenticated data, so a ciphertext only opens
// at the position it was written for.
func sealBucket(aead cipher.AEAD, sealed, nonce, plain []byte, aad *[8]byte,
	index int) {

	binary.BigEndian.PutUint64(aad[:], uint64(index))
	copy(sealed, nonce)
	aead.Seal(sealed[:nonceSize], nonce, plain, aad[:])
}

// Read returns a copy of block i, for i in [0, Blocks). It performs one
// oblivious access: it downloads the path of the block's current leaf,
// assigns the block a fresh uniform leaf and writes the path back.
func (c *Client) Read(i int) ([]byte, error) {
	if i < 0 || i >= c.geo.blocks {
		return nil, fmt.Errorf("%w: %d not in [0, %d)", ErrBlockIndex,
			i, c.geo.blocks)
	}

	out := make([]byte, c.geo.blockSize)
	if err := c.access(i, nil, out); err != nil {
		return nil, err
	}

	return out, nil
}

// Write replaces block i, for i in [0, Blocks), with a copy of data, which
// must be exactly BlockSize bytes. It performs one oblivious access that the
// server cannot tell from a Read.
func (c *Client) Write(i int, data []byte) error {
	if i < 0 || i >= c.geo.blocks {
		return fmt.Errorf("%w: %d not in [0, %d)", ErrBlockIndex, i,
			c.geo.blocks)
	}
	if len(data) != c.geo.blockSize {
		return fmt.Errorf("%w: got %d bytes, want %d", ErrBlockSize,
			len(data), c.geo.blockSize)
	}

	return c.access(i, data, nil)
}

// access performs one oblivious access to block i, which the caller has
// checked. A non-nil in replaces the payload and a non-nil out receives the
// payload as it was before the access.
//
// A failure before the path is written back leaves the client as it was. A
// failure while writing leaves the tree half written, so the client records
// it and refuses further accesses. A stash overflow is reported after the
// access has completed.
func (c *Client) access(i int, in, out []byte) error {
	if c.fault != nil {
		return c.fault
	}

	// Draw all randomness first, so a failing reader changes nothing.
	if _, err := io.ReadFull(c.rng, c.random); err != nil {
		return fmt.Errorf("pathoram: reading randomness: %w", err)
	}
	oldLeaf := c.pos[i]
	newLeaf := c.geo.leafFrom(c.random)

	// Read the whole path into the stash. Blocks are only appended, so
	// truncating restores the stash if the path turns out to be bad.
	before := c.stash.len()
	if err := c.readPath(oldLeaf); err != nil {
		c.stash.truncate(before)

		return err
	}
	j := c.stash.find(uint64(i))
	if j < 0 {
		c.stash.truncate(before)

		return fmt.Errorf("%w: block %d is on neither its path nor "+
			"the stash", ErrCorrupt, i)
	}

	payload := c.stash.payload(j)
	if out != nil {
		copy(out, payload)
	}
	if in != nil {
		copy(payload, in)
	}

	// Remap the block, then evict along the path that was read.
	c.pos[i] = newLeaf
	c.stash.leaves[j] = newLeaf
	if err := c.writePath(oldLeaf); err != nil {
		c.fault = fmt.Errorf("pathoram: path write failed, client "+
			"state is lost: %w", err)

		return c.fault
	}

	held := c.stash.len()
	c.stats.Accesses++
	c.stats.StashBlocks = held
	c.stats.MaxStashBlocks = max(c.stats.MaxStashBlocks, held)
	if held > c.stashLimit {
		return fmt.Errorf("%w: %d blocks, limit %d", ErrStashOverflow,
			held, c.stashLimit)
	}

	return nil
}

// readPath downloads the buckets on the path to leaf, root first, and moves
// every real block into the stash. It rejects a bucket that fails
// authentication, names a block outside [0, Blocks) or holds a block whose
// assigned leaf does not pass through that bucket.
func (c *Client) readPath(leaf uint32) error {
	geo := &c.geo

	for level := 0; level <= geo.depth; level++ {
		index := geo.bucketIndex(level, leaf)
		if err := c.server.ReadBucket(index, c.sealed); err != nil {
			return err
		}
		c.stats.DownloadBytes += uint64(len(c.sealed))
		c.stats.BucketsTouched++

		binary.BigEndian.PutUint64(c.aad[:], uint64(index))
		plain, err := c.aead.Open(
			c.plain[:0], c.sealed[:nonceSize],
			c.sealed[nonceSize:], c.aad[:],
		)
		if err != nil {
			return fmt.Errorf("%w: bucket %d: %v", ErrCorrupt,
				index, err)
		}

		shift := geo.depth - level
		for len(plain) > 0 {
			slot := plain[:geo.slotBytes]
			plain = plain[geo.slotBytes:]

			id := binary.BigEndian.Uint64(slot)
			if id == dummyID {
				continue
			}
			if id >= uint64(geo.blocks) {
				return fmt.Errorf("%w: bucket %d holds block "+
					"%d", ErrCorrupt, index, id)
			}

			blockLeaf := c.pos[id]
			if blockLeaf>>shift != leaf>>shift {
				return fmt.Errorf("%w: bucket %d is off the "+
					"path of block %d", ErrCorrupt, index,
					id)
			}
			c.stash.add(id, blockLeaf, slot[idSize:])
		}
	}

	return nil
}

// writePath evicts the stash along the path to leaf and uploads the path,
// leaf first. A block may rest in the bucket at a level when its own leaf
// shares that bucket, that is when the two leaves agree on their top level
// bits. Filling from the leaf upward puts every block as deep as it can go.
// Unused slots become dummies.
func (c *Client) writePath(leaf uint32) error {
	geo := &c.geo

	for level := geo.depth; level >= 0; level-- {
		shift := geo.depth - level
		want := leaf >> shift

		filled := 0
		for j := 0; j < c.stash.len() && filled < geo.bucketSize; {
			if c.stash.leaves[j]>>shift != want {
				j++

				continue
			}

			// Removing entry j moves another entry into its
			// place, so j is examined again.
			putBlock(
				c.plain[filled*geo.slotBytes:][:geo.slotBytes],
				c.stash.ids[j], c.stash.payload(j),
			)
			c.stash.remove(j)
			filled++
		}
		for s := filled; s < geo.bucketSize; s++ {
			putDummy(c.plain[s*geo.slotBytes:][:geo.slotBytes])
		}

		index := geo.bucketIndex(level, leaf)
		nonce := c.random[4+level*nonceSize:][:nonceSize]
		sealBucket(c.aead, c.sealed, nonce, c.plain, &c.aad, index)
		if err := c.server.WriteBucket(index, c.sealed); err != nil {
			return err
		}
		c.stats.UploadBytes += uint64(len(c.sealed))
		c.stats.BucketsTouched++
	}

	return nil
}

// Stats returns the client's counters.
func (c *Client) Stats() Stats {
	return c.stats
}

// StateBytes returns the size in bytes of the state the client must keep
// between accesses: 4 bytes per position map entry, 8 + BlockSize bytes per
// block now in the stash and the 32-byte key.
func (c *Client) StateBytes() int {
	return posEntrySize*len(c.pos) +
		c.stash.len()*c.geo.slotBytes + keySize
}
