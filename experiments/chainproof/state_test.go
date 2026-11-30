package chainproof

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
)

// chainReceipt is the part of chain.json the tests read. The chain command
// wrote it after running the header step from genesis.
type chainReceipt struct {
	TipHeight uint32        `json:"tip_height"`
	TipHash   string        `json:"tip_hash"`
	Work      string        `json:"chainwork"`
	Bits      string        `json:"compact_target"`
	EpochTime uint32        `json:"epoch_first_timestamp"`
	MaxTime   uint32        `json:"largest_timestamp"`
	First     anchorReceipt `json:"epoch_483_anchor"`
	Anchor    anchorReceipt `json:"epoch_484_anchor"`
}

type anchorReceipt struct {
	Height    uint32 `json:"height"`
	Hash      string `json:"hash"`
	Work      string `json:"chainwork"`
	Bits      string `json:"compact_target"`
	EpochTime uint32 `json:"epoch_first_timestamp"`
}

func readReceipt(t *testing.T) chainReceipt {
	t.Helper()
	raw, err := os.ReadFile("chain.json")
	if err != nil {
		t.Fatal(err)
	}
	var receipt chainReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func hash32(t *testing.T, s string) [32]byte {
	t.Helper()
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 {
		t.Fatalf("bad 32-byte hex %q", s)
	}
	return [32]byte(raw)
}

func displayHash(hash [32]byte) string {
	reversed := slices.Clone(hash[:])
	slices.Reverse(reversed)
	return hex.EncodeToString(reversed)
}

// epochAnchor builds the state at height 975,743 from the eleven headers
// that end there, with the chainwork and the first timestamp of epoch 483
// from the receipt.
func epochAnchor(t *testing.T) State {
	t.Helper()
	return pinnedAnchor(
		t, "testdata/epoch-484-context.bin", readReceipt(t).Anchor,
	)
}

// firstAnchor builds the state at height 973,727, the block before epoch
// 483, in the same way.
func firstAnchor(t *testing.T) State {
	t.Helper()
	return pinnedAnchor(
		t, "testdata/epoch-483-context.bin", readReceipt(t).First,
	)
}

func pinnedAnchor(t *testing.T, context string, pin anchorReceipt) State {
	t.Helper()
	state, ok := Anchor(
		readFile(t, context), pin.Height, pin.EpochTime, hash32(t, pin.Work),
	)
	if !ok {
		t.Fatal("the context headers do not link")
	}
	if displayHash(state.Tip) != pin.Hash {
		t.Fatalf("anchor hash %s", displayHash(state.Tip))
	}
	return state
}

// testImage stands in for the step guest's image ID.
var testImage = [32]byte{1, 2, 3}

// bigTarget decodes a compact target with math/big.
func bigTarget(compact uint32) *big.Int {
	target := big.NewInt(int64(compact & 0x007fffff))
	return target.Lsh(target, uint(8*(compact>>24-3)))
}

// bigWork is floor(2^256 / (target + 1)) with math/big.
func bigWork(compact uint32) *big.Int {
	one := big.NewInt(1)
	work := new(big.Int).Lsh(one, 256)
	return work.Quo(work, new(big.Int).Add(bigTarget(compact), one))
}

// bigCompact encodes a value as Bitcoin Core's GetCompact does.
func bigCompact(value *big.Int) uint32 {
	size := uint32(value.BitLen()+7) / 8
	var mantissa uint32
	if size <= 3 {
		mantissa = uint32(value.Uint64()) << (8 * (3 - size))
	} else {
		mantissa = uint32(new(big.Int).Rsh(value, uint(8*(size-3))).Uint64())
	}
	if mantissa&0x00800000 != 0 {
		mantissa >>= 8
		size++
	}
	return size<<24 | mantissa
}

// bigRetarget is CalculateNextWorkRequired with math/big.
func bigRetarget(compact, first, last uint32) uint32 {
	elapsed := int64(last) - int64(first)
	elapsed = min(max(elapsed, targetTimespan/4), targetTimespan*4)
	target := bigTarget(compact)
	target.Mul(target, big.NewInt(elapsed))
	target.Quo(target, big.NewInt(targetTimespan))
	limit := new(big.Int).Lsh(big.NewInt(1), 224)
	limit.Sub(limit, big.NewInt(1))
	if target.Cmp(limit) > 0 {
		target = limit
	}
	return bigCompact(target)
}

// randomCompact returns a canonical compact target at or below the limit.
func randomCompact(r *rand.Rand) uint32 {
	for {
		size := uint32(3 + r.IntN(27))
		mantissa := uint32(r.IntN(0x7fffff) + 1)
		if size == 29 && mantissa > 0xffff {
			continue
		}
		return size<<24 | mantissa
	}
}

func TestEpochStep(t *testing.T) {
	receipt := readReceipt(t)
	headers := fixture(t)
	state := epochAnchor(t)
	start := state
	if !state.Extend(headers) {
		t.Fatal("epoch 484 was rejected")
	}

	if displayHash(state.Tip) != receipt.TipHash || displayHash(state.Tip) != epochLastHash {
		t.Fatalf("tip %s", displayHash(state.Tip))
	}
	if state.Height != receipt.TipHeight || state.Height != 484*EpochBlocks+EpochBlocks-1 {
		t.Fatalf("height %d", state.Height)
	}
	if got := hex.EncodeToString(state.Work[:]); got != receipt.Work {
		t.Fatalf("chainwork %s", got)
	}
	bits := binary.LittleEndian.Uint32(headers[72:76])
	if state.Bits != bits || receipt.Bits != hex.EncodeToString(binary.BigEndian.AppendUint32(nil, bits)) {
		t.Fatalf("compact target %08x", state.Bits)
	}

	// The step added 2,016 blocks of work at the new target, by a second
	// route.
	added := new(big.Int).Sub(
		new(big.Int).SetBytes(state.Work[:]), new(big.Int).SetBytes(start.Work[:]),
	)
	want := new(big.Int).Mul(bigWork(bits), big.NewInt(EpochBlocks))
	if added.Cmp(want) != 0 {
		t.Fatalf("added work %x, want %x", added, want)
	}

	// The retarget at height 975,744 moved the target, and the reference
	// arithmetic agrees on the new one.
	last := start.Times[start.Height%MedianSpan]
	if start.Bits == bits || bigRetarget(start.Bits, start.EpochTime, last) != bits {
		t.Fatalf("retarget from %08x did not give %08x", start.Bits, bits)
	}

	var largest uint32
	for at := 0; at < len(headers); at += HeaderSize {
		largest = max(largest, binary.LittleEndian.Uint32(headers[at+68:]))
	}
	if state.MaxTime != largest || state.MaxTime != receipt.MaxTime {
		t.Fatalf("largest timestamp %d", state.MaxTime)
	}
	first := binary.LittleEndian.Uint32(headers[68:72])
	if state.EpochTime != first || state.EpochTime != receipt.EpochTime {
		t.Fatalf("epoch start %d", state.EpochTime)
	}
	for i := range MedianSpan {
		height := state.Height - uint32(i)
		at := (EpochBlocks - 1 - i) * HeaderSize
		if state.Times[height%MedianSpan] != binary.LittleEndian.Uint32(headers[at+68:]) {
			t.Fatalf("timestamp slot for height %d", height)
		}
	}

	// The commitment started empty, so it is the probe's epoch root.
	root := state.HeaderRoot()
	if state.Leaves != EpochBlocks || hex.EncodeToString(root[:]) != epochRoot {
		t.Fatalf("header root %x over %d leaves", root, state.Leaves)
	}
}

func TestStepJournalsCompose(t *testing.T) {
	headers := fixture(t)
	anchor := epochAnchor(t)
	start := anchor.Encode(nil)
	whole, ok := CheckFirst(testImage, start, headers)
	if !ok {
		t.Fatal("the step was rejected")
	}
	end, ok := VerifyStepJournal(whole, testImage, anchor.Digest())
	if !ok || end.Height != anchor.Height+EpochBlocks {
		t.Fatal("the journal does not end with a state")
	}

	// Two steps commit the same journal as one, wherever the run is cut.
	for _, cut := range []int{1, 11, 1000, EpochBlocks - 1} {
		first, ok := CheckFirst(testImage, start, headers[:cut*HeaderSize])
		if !ok {
			t.Fatalf("cut %d: first step rejected", cut)
		}
		second, ok := CheckNext(testImage, first, headers[cut*HeaderSize:])
		if !ok || !bytes.Equal(second, whole) {
			t.Fatalf("cut %d: two steps commit another journal", cut)
		}
	}

	// Every byte of the starting state reaches the journal, and a changed
	// encoding that still decodes is the encoding of the state it decodes
	// to.
	digest := anchor.Digest()
	for at := range start {
		changed := slices.Clone(start)
		changed[at] ^= 1
		journal, ok := CheckFirst(testImage, changed, headers[:HeaderSize])
		if ok {
			if _, ok := VerifyStepJournal(journal, testImage, digest); ok {
				t.Fatalf("byte %d of the starting state is not bound", at)
			}
		}
		if state, ok := DecodeState(changed); ok && !bytes.Equal(state.Encode(nil), changed) {
			t.Fatalf("byte %d: a second encoding of one state decodes", at)
		}
	}
}

// TestTwoEpochs composes epochs 483 and 484 from the anchor before both.
func TestTwoEpochs(t *testing.T) {
	receipt := readReceipt(t)
	anchor := firstAnchor(t)
	early := readFile(t, "testdata/epoch-483-headers.bin")
	late := fixture(t)
	first, ok := CheckFirst(testImage, anchor.Encode(nil), early)
	if !ok {
		t.Fatal("epoch 483 was rejected")
	}
	middle, ok := VerifyStepJournal(first, testImage, anchor.Digest())
	if !ok || middle.Height != receipt.Anchor.Height ||
		displayHash(middle.Tip) != receipt.Anchor.Hash ||
		hex.EncodeToString(middle.Work[:]) != receipt.Anchor.Work ||
		middle.EpochTime != receipt.Anchor.EpochTime {

		t.Fatalf("epoch 483 ends at %+v", middle)
	}

	// The state epoch 483 ends at is not the anchor built at that height.
	// It has seen 2,016 headers and the anchor none.
	built := epochAnchor(t)
	if middle.Digest() == built.Digest() || middle.Leaves != EpochBlocks {
		t.Fatal("the ending state equals the anchor built at its height")
	}

	second, ok := CheckNext(testImage, first, late)
	if !ok {
		t.Fatal("epoch 484 was rejected")
	}
	end, ok := VerifyStepJournal(second, testImage, anchor.Digest())
	if !ok || end.Height != receipt.TipHeight ||
		displayHash(end.Tip) != receipt.TipHash ||
		hex.EncodeToString(end.Work[:]) != receipt.Work ||
		end.Leaves != 2*EpochBlocks {

		t.Fatalf("epoch 484 ends at %+v", end)
	}
	whole, ok := CheckFirst(
		testImage, anchor.Encode(nil), slices.Concat(early, late),
	)
	if !ok || !bytes.Equal(whole, second) {
		t.Fatal("one step over both epochs commits another journal")
	}

	// The header commitment spans both epochs.
	hashes := make([][32]byte, 2*EpochBlocks)
	for i, run := range [][]byte{early, late} {
		if _, ok := LinkedHashes(run, hashes[i*EpochBlocks:][:EpochBlocks]); !ok {
			t.Fatal("hashes rejected")
		}
	}
	if end.HeaderRoot() != Root(hashes) {
		t.Fatal("the header root does not cover both epochs")
	}
}

// TestComposeMeasurement ties compose.json to the statement and the stored
// receipts. It recomputes every journal natively and hashes the receipts. It
// does not verify a proof, which needs the host library.
func TestComposeMeasurement(t *testing.T) {
	var measured struct {
		ImageID     string
		StartDigest string
		Proofs      []struct {
			Predecessor   bool
			LastHeight    uint32
			Journal       string
			ReceiptSHA256 string
		}
	}
	if err := json.Unmarshal(readFile(t, "compose.json"), &measured); err != nil {
		t.Fatal(err)
	}
	if len(measured.Proofs) != 3 {
		t.Fatalf("%d proofs", len(measured.Proofs))
	}
	image := hash32(t, measured.ImageID)
	anchor := firstAnchor(t)
	if anchor.Digest() != hash32(t, measured.StartDigest) {
		t.Fatal("the measurement starts at another state")
	}
	early := readFile(t, "testdata/epoch-483-headers.bin")
	late := fixture(t)
	first, ok := CheckFirst(image, anchor.Encode(nil), early)
	if !ok {
		t.Fatal("epoch 483 was rejected")
	}
	middle, ok := VerifyStepJournal(first, image, anchor.Digest())
	if !ok {
		t.Fatal("the epoch 483 journal was rejected")
	}
	control, ok := CheckFirst(image, middle.Encode(nil), late)
	if !ok {
		t.Fatal("the control was rejected")
	}
	joined, ok := CheckNext(image, first, late)
	if !ok {
		t.Fatal("epoch 484 was rejected")
	}
	if _, ok := VerifyStepJournal(control, image, anchor.Digest()); ok {
		t.Error("the control verifies from the anchor")
	}
	for i, want := range []struct {
		journal     []byte
		predecessor bool
		receipt     string
	}{
		{first, false, "testdata/step-483.receipt"},
		{control, false, ""},
		{joined, true, "testdata/step-484.receipt"},
	} {
		got := measured.Proofs[i]
		if got.Journal != hex.EncodeToString(want.journal) ||
			got.Predecessor != want.predecessor {

			t.Errorf("proof %d differs from the native statement", i)
		}
		if want.receipt == "" {
			continue
		}
		sum := sha256.Sum256(readFile(t, want.receipt))
		if got.ReceiptSHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("%s is not the measured receipt", want.receipt)
		}
	}
}

func TestRejectsInvalidJournals(t *testing.T) {
	headers := fixture(t)
	anchor := epochAnchor(t)
	start := anchor.Digest()
	first, ok := CheckFirst(testImage, anchor.Encode(nil), headers[:HeaderSize])
	if !ok {
		t.Fatal("the first step was rejected")
	}
	next := headers[HeaderSize : 2*HeaderSize]
	if _, ok := CheckNext(testImage, first, next); !ok {
		t.Fatal("the second step was rejected")
	}

	// A step takes a predecessor only from the same image, and a verifier
	// takes a journal only for the image and start it pins.
	other := testImage
	other[31] ^= 1
	if _, ok := CheckNext(other, first, next); ok {
		t.Error("a predecessor that names another image was accepted")
	}
	if _, ok := VerifyStepJournal(first, other, start); ok {
		t.Error("a journal that names another image was accepted")
	}
	otherStart := start
	otherStart[0] ^= 1
	if _, ok := VerifyStepJournal(first, testImage, otherStart); ok {
		t.Error("a journal with another start was accepted")
	}

	// Neither encoding passes for the other.
	if _, ok := CheckNext(testImage, anchor.Encode(nil), headers[:HeaderSize]); ok {
		t.Error("a state was accepted as a journal")
	}
	if _, ok := CheckFirst(testImage, first, next); ok {
		t.Error("a journal was accepted as a state")
	}

	// A continued step does not restart the chain at another digest.
	second, _ := CheckNext(testImage, first, next)
	j, _ := DecodeStepJournal(second)
	if j.Start != start {
		t.Error("the starting digest did not carry over")
	}
	if !bytes.Equal(j.Encode(), second) {
		t.Error("the journal does not round-trip")
	}

	oldTag := slices.Clone(first)
	oldTag[len(Tag)-1] = '2'
	for name, data := range map[string][]byte{
		"old tag":    oldTag,
		"empty":      nil,
		"fixed part": first[:JournalFixedSize],
		"short":      first[:len(first)-1],
		"long":       append(slices.Clone(first), 0),
	} {
		if _, ok := CheckNext(testImage, data, next); ok {
			t.Errorf("%s: continued", name)
		}
		if _, ok := VerifyStepJournal(data, testImage, start); ok {
			t.Errorf("%s: verified", name)
		}
	}
	if _, ok := CheckNext(testImage, first, headers[:HeaderSize]); ok {
		t.Error("a header that does not follow the predecessor was accepted")
	}
}

func TestVersionFloors(t *testing.T) {
	for _, c := range []struct {
		height uint32
		lowest int32
	}{
		{227_931, 2}, {363_725, 3}, {388_381, 4}, {1 << 31, 4},
	} {
		if !versionAllowed(c.height, c.lowest) || versionAllowed(c.height, c.lowest-1) {
			t.Errorf("height %d: the lowest version is not %d", c.height, c.lowest)
		}
		// Versions are signed, so one with the top bit set is below
		// every floor.
		if versionAllowed(c.height, -1<<31) {
			t.Errorf("height %d: a negative version was accepted", c.height)
		}
	}
	for _, c := range []struct {
		height  uint32
		version int32
	}{{227_930, -1}, {363_724, 2}, {388_380, 3}} {
		if !versionAllowed(c.height, c.version) {
			t.Errorf("height %d: version %d was rejected", c.height, c.version)
		}
	}

	// Block 1 has version one. With its header intact, the step takes it
	// one block below the BIP 34 height and not at it.
	headers := readFile(t, "testdata/first-headers.bin")
	for _, c := range []struct {
		height uint32
		want   bool
	}{{bip34Height - 1, true}, {bip34Height, false}} {
		state, ok := Genesis(headers[:HeaderSize])
		if !ok {
			t.Fatal("genesis was rejected")
		}
		state.Height = c.height - 1
		if state.Extend(headers[HeaderSize:2*HeaderSize]) != c.want {
			t.Errorf("version one at height %d: want %v", c.height, c.want)
		}
	}
}

func TestRejectsInvalidSteps(t *testing.T) {
	headers := fixture(t)
	anchor := epochAnchor(t)
	first := binary.LittleEndian.Uint32(headers[68:72])
	type change func(s *State, h []byte) []byte
	cases := []struct {
		name   string
		change change
	}{
		// The six witnesses the 16-header experiment rejects. The fifth,
		// a timestamp past a supplied ceiling, has no guest check here:
		// see TestEpochStep for the reported largest timestamp.
		{"parent substitution", func(s *State, h []byte) []byte {
			h[4] ^= 0xff
			return h
		}},
		{"retarget substitution", func(s *State, h []byte) []byte {
			copy(h[72:], []byte{0xff, 0xff})
			return h
		}},
		{"timestamp of one", func(s *State, h []byte) []byte {
			copy(h[68:], []byte{1, 0, 0, 0})
			return h
		}},
		{"invalid proof of work", func(s *State, h []byte) []byte {
			copy(h[76:], []byte{0, 0, 0, 0})
			return h
		}},
		{"chainwork overflow", func(s *State, h []byte) []byte {
			for i := range s.Work {
				s.Work[i] = 0xff
			}
			return h
		}},

		// Wrong retargets at the real boundary, with every header intact.
		{"epoch start ten minutes late", func(s *State, h []byte) []byte {
			s.EpochTime += 600
			return h
		}},
		{"epoch start ten minutes early", func(s *State, h []byte) []byte {
			s.EpochTime -= 600
			return h
		}},
		{"previous target replaced by the new one", func(s *State, h []byte) []byte {
			s.Bits = binary.LittleEndian.Uint32(h[72:76])
			return h
		}},
		{"last timestamp of the closing epoch", func(s *State, h []byte) []byte {
			s.Times[s.Height%MedianSpan] -= 600
			return h
		}},

		// Median time past, with every header intact.
		{"median equal to the timestamp", func(s *State, h []byte) []byte {
			for i := range s.Times {
				if uint32(i) != s.Height%MedianSpan {
					s.Times[i] = first
				}
			}
			return h
		}},

		// The link, with every header intact.
		{"another tip", func(s *State, h []byte) []byte {
			s.Tip[0] ^= 1
			return h
		}},
		{"wrong height", func(s *State, h []byte) []byte {
			s.Height++
			return h
		}},
		{"link inside the run", func(s *State, h []byte) []byte {
			h[5*HeaderSize+4] ^= 1
			return h
		}},
		{"target inside the run", func(s *State, h []byte) []byte {
			h[7*HeaderSize+72] ^= 1
			return h
		}},
		{"partial header", func(s *State, h []byte) []byte { return h[:len(h)-1] }},
		{"no headers", func(s *State, h []byte) []byte { return nil }},
	}
	for _, c := range cases {
		state := anchor
		run := c.change(&state, slices.Clone(headers))
		// Encode before Extend, which leaves a rejected state changed.
		start := state.Encode(nil)
		if state.Extend(run) {
			t.Errorf("%s: accepted", c.name)
		}
		if _, ok := CheckFirst(testImage, start, run); ok {
			t.Errorf("%s: step accepted", c.name)
		}
	}

	// The median rule is strict, and the boundary is where it says.
	state := anchor
	for i := range state.Times {
		if uint32(i) != state.Height%MedianSpan {
			state.Times[i] = first - 1
		}
	}
	if !state.Extend(headers[:HeaderSize]) {
		t.Error("a timestamp one above the median was rejected")
	}
}

// TestHeaderByHeader applies the epoch one header per call and checks the
// running fields against values read straight from the headers.
func TestHeaderByHeader(t *testing.T) {
	headers := fixture(t)
	whole := epochAnchor(t)
	if !whole.Extend(headers) {
		t.Fatal("rejected")
	}
	state := epochAnchor(t)
	var largest uint32
	outOfOrder := 0
	for at := 0; at < len(headers); at += HeaderSize {
		if !state.Extend(headers[at : at+HeaderSize]) {
			t.Fatalf("header %d rejected", at/HeaderSize)
		}
		timestamp := binary.LittleEndian.Uint32(headers[at+68:])
		if timestamp < largest {
			outOfOrder++
		}
		largest = max(largest, timestamp)
		if state.MaxTime != largest {
			t.Fatalf("header %d: largest timestamp %d", at/HeaderSize, state.MaxTime)
		}
		if state.Times[state.Height%MedianSpan] != timestamp {
			t.Fatalf("header %d: timestamp slot", at/HeaderSize)
		}
	}
	// Timestamps on mainnet are not monotonic, so the largest is not
	// always the last.
	if outOfOrder == 0 {
		t.Fatal("the fixture has no out-of-order timestamp")
	}
	if state != whole {
		t.Fatal("single-header steps end at another state")
	}
}

func TestMainnetRetargets(t *testing.T) {
	records := readFile(t, "testdata/retargets.bin")
	if len(records) != 484*16 {
		t.Fatalf("%d bytes of retarget records", len(records))
	}
	moved, capped := 0, 0
	for at := 0; at < len(records); at += 16 {
		field := func(i int) uint32 {
			return binary.LittleEndian.Uint32(records[at+4*i:])
		}
		before, first, last, after := field(0), field(1), field(2), field(3)
		got, ok := retarget(before, first, last)
		if !ok || got != after {
			t.Fatalf("boundary %d: got %08x, the chain has %08x", at/16+1, got, after)
		}
		if bigRetarget(before, first, last) != after {
			t.Fatalf("boundary %d: the reference disagrees with the chain", at/16+1)
		}
		if before != after {
			moved++
		}
		if int64(last)-int64(first) > targetTimespan && after == 0x1d00ffff {
			capped++
		}
	}
	// The early chain sat at the limit, where a slow epoch cannot ease
	// the target. Both kinds of boundary are in the records.
	if moved < 400 || capped == 0 {
		t.Fatalf("%d boundaries moved the target and %d were capped", moved, capped)
	}
}

func TestRetargetMatchesReference(t *testing.T) {
	// Both clamps, the cap and the vector the 16-header experiment pins.
	fixed := []struct{ bits, first, last, want uint32 }{
		{0x1d00ffff, 1261130161, 1262152739, 0x1d00d86a},
		{0x1d00ffff, 1, 0, 0x1c3fffc0},
		{0x1d00ffff, 1, targetTimespan * 8, 0x1d00ffff},
		{0x1c00ffff, 1, targetTimespan * 8, 0x1c03fffc},
		{0x1c00ffff, 0, targetTimespan, 0x1c00ffff},
	}
	for _, c := range fixed {
		got, ok := retarget(c.bits, c.first, c.last)
		if !ok || got != c.want || bigRetarget(c.bits, c.first, c.last) != c.want {
			t.Errorf("%08x over %d to %d: got %08x", c.bits, c.first, c.last, got)
		}
	}
	r := rand.New(rand.NewPCG(484, 2016))
	for range 20000 {
		bits, first := randomCompact(r), r.Uint32()
		last := first + uint32(r.IntN(8*targetTimespan)) - targetTimespan
		got, ok := retarget(bits, first, last)
		if want := bigRetarget(bits, first, last); !ok || got != want {
			t.Fatalf("%08x over %d to %d: got %08x, want %08x", bits, first, last, got, want)
		}
	}
}

func TestWorkMatchesReference(t *testing.T) {
	check := func(bits uint32) {
		_, work, ok := difficulty(bits)
		encoded := work.bytes()
		if want := bigWork(bits); !ok || new(big.Int).SetBytes(encoded[:]).Cmp(want) != 0 {
			t.Fatalf("%08x: work %x, want %x", bits, encoded, want)
		}
	}
	for _, bits := range []uint32{0x1d00ffff, 0x17021673, 0x1701e5ac, 0x03000001, 0x037fffff} {
		check(bits)
	}
	r := rand.New(rand.NewPCG(256, 1))
	for range 5000 {
		check(randomCompact(r))
	}

	// A target above mainnet's limit is not a difficulty.
	for _, bits := range []uint32{0x1d010000, 0x1e00ffff, 0x20000001} {
		if _, _, ok := difficulty(bits); ok {
			t.Errorf("%08x: accepted above the limit", bits)
		}
	}
}

func TestCompactMatchesReference(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	for range 20000 {
		var raw [32]byte
		for i := range raw {
			raw[i] = byte(r.Uint32())
		}
		// Clear a random number of leading bits to cover every length.
		value := new(big.Int).SetBytes(raw[:])
		value.Rsh(value, uint(r.IntN(257)))
		value.FillBytes(raw[:])
		x := fromBytes(&raw)
		if x.bytes() != raw {
			t.Fatalf("%x does not round-trip", raw)
		}
		if got, want := x.compact(), bigCompact(value); got != want {
			t.Fatalf("%x: compact %08x, want %08x", raw, got, want)
		}
	}
}

// sortedMedian is Bitcoin Core's GetMedianTimePast over the given
// timestamps: sort and take the element at index count/2.
func sortedMedian(times []uint32) uint32 {
	sorted := slices.Clone(times)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}

func TestMedianTime(t *testing.T) {
	// Two timestamps: the median is the upper one.
	state := State{Height: 1, Times: [MedianSpan]uint32{5, 3}}
	if state.aboveMedian(5) || !state.aboveMedian(6) {
		t.Fatal("two timestamps: the median is not the upper one")
	}
	state = State{Height: 1000, Times: [MedianSpan]uint32{11, 3, 9, 1, 7, 5, 6, 2, 10, 4, 8}}
	if state.aboveMedian(6) || !state.aboveMedian(7) {
		t.Fatal("eleven timestamps: the median is not the sixth")
	}

	// Every count, with repeated values, against the sorted median.
	r := rand.New(rand.NewPCG(11, 11))
	for range 50000 {
		state := State{Height: uint32(r.IntN(30))}
		count := min(int(state.Height)+1, MedianSpan)
		for i := range count {
			state.Times[i] = uint32(r.IntN(8))
		}
		median := sortedMedian(state.Times[:count])
		for timestamp := range uint32(9) {
			if state.aboveMedian(timestamp) != (timestamp > median) {
				t.Fatalf("%v at height %d: timestamp %d against median %d",
					state.Times, state.Height, timestamp, median)
			}
		}
	}
}

func TestGenesisStep(t *testing.T) {
	headers := readFile(t, "testdata/first-headers.bin")
	state, ok := Genesis(headers[:HeaderSize])
	const genesis = "000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f"
	if !ok || displayHash(state.Tip) != genesis {
		t.Fatalf("genesis %s", displayHash(state.Tip))
	}
	if decoded, ok := DecodeState(state.Encode(nil)); !ok || decoded != state {
		t.Fatal("the genesis state does not round-trip")
	}
	// Fewer than eleven blocks exist for the first ten headers.
	if !state.Extend(headers[HeaderSize:]) {
		t.Fatal("the first headers were rejected")
	}
	count := len(headers) / HeaderSize
	want := new(big.Int).Mul(bigWork(0x1d00ffff), big.NewInt(int64(count)))
	if state.Height != uint32(count-1) || new(big.Int).SetBytes(state.Work[:]).Cmp(want) != 0 {
		t.Fatalf("height %d, work %x", state.Height, state.Work)
	}
	if state.Leaves != uint32(count-1) {
		t.Fatalf("%d leaves", state.Leaves)
	}

	// Block 2 at block 1's timestamp fails the median of two.
	state, _ = Genesis(headers[:HeaderSize])
	state.Extend(headers[HeaderSize : 2*HeaderSize])
	state.Times[0] = binary.LittleEndian.Uint32(headers[2*HeaderSize+68:])
	if state.Extend(headers[2*HeaderSize : 3*HeaderSize]) {
		t.Fatal("a timestamp below the upper of two was accepted")
	}
}

func TestAnchorContext(t *testing.T) {
	context := readFile(t, "testdata/epoch-484-context.bin")
	height := uint32(484*EpochBlocks - 1)
	if _, ok := Anchor(context, height, 0, [32]byte{}); !ok {
		t.Fatal("the context was rejected")
	}
	broken := slices.Clone(context)
	broken[3*HeaderSize] ^= 1
	if _, ok := Anchor(broken, height, 0, [32]byte{}); ok {
		t.Fatal("context headers that do not link were accepted")
	}
	if _, ok := Anchor(context[HeaderSize:], height, 0, [32]byte{}); ok {
		t.Fatal("ten context headers were accepted at a modern height")
	}
	// A height past the range of a 32-bit int still has eleven timestamps.
	if timeCount(1<<31) != MedianSpan || timeCount(^uint32(0)) != MedianSpan || timeCount(9) != 10 {
		t.Fatal("timestamp count")
	}
}

// TestStartingTargetAboveLimit mines a header at a target mainnet does not
// allow, which takes about two tries, and shows the step refuses a state
// that carries that target even though the header meets it.
func TestStartingTargetAboveLimit(t *testing.T) {
	const easy = 0x207fffff
	state := State{Height: 5, Bits: easy}
	header := make([]byte, HeaderSize)
	copy(header[4:36], state.Tip[:])
	binary.LittleEndian.PutUint32(header[68:], 1)
	binary.LittleEndian.PutUint32(header[72:], easy)
	target, ok := expand(easy)
	if !ok {
		t.Fatal("the compact target does not decode")
	}
	for nonce := uint32(0); ; nonce++ {
		binary.LittleEndian.PutUint32(header[76:], nonce)
		digest := sha256.Sum256(header)
		hash := sha256.Sum256(digest[:])
		if meets(&hash, &target) {
			break
		}
	}
	if state.Extend(header) {
		t.Fatal("a header at a target above the limit was accepted")
	}
}

func TestCommitmentMatchesRoot(t *testing.T) {
	headers := fixture(t)
	all := make([][32]byte, EpochBlocks)
	if _, ok := LinkedHashes(headers, all); !ok {
		t.Fatal("hashes rejected")
	}
	var state State
	if state.HeaderRoot() != [32]byte{} {
		t.Fatal("an empty commitment has a root")
	}
	for count := 1; count <= EpochBlocks; count++ {
		state.appendLeaf(all[count-1])
		if count > 300 && count != 1000 && count != EpochBlocks {
			continue
		}
		root := state.HeaderRoot()
		if root != Root(slices.Clone(all[:count])) {
			t.Fatalf("%d leaves: root differs from Root", count)
		}
		index := count / 3
		if !VerifyOpening(root, all[index], index, count, Open(all[:count], index)) {
			t.Fatalf("%d leaves: opening rejected", count)
		}
	}
}

func TestStateEncoding(t *testing.T) {
	state := epochAnchor(t)
	if !state.Extend(fixture(t)[:1000*HeaderSize]) {
		t.Fatal("rejected")
	}
	encoded := state.Encode(nil)
	if len(encoded) != StateFixedSize+32*6 {
		t.Fatalf("%d bytes for 1,000 leaves", len(encoded))
	}
	decoded, ok := DecodeState(encoded)
	if !ok || decoded != state {
		t.Fatal("the state does not round-trip")
	}
	for name, data := range map[string][]byte{
		"short":         encoded[:len(encoded)-1],
		"long":          append(slices.Clone(encoded), 0),
		"fixed part":    encoded[:StateFixedSize-1],
		"missing peaks": encoded[:StateFixedSize],
	} {
		if _, ok := DecodeState(data); ok {
			t.Errorf("%s: decoded", name)
		}
	}

	// Below height ten a timestamp slot past the tip is not canonical,
	// and the tip's own slot is.
	early := State{Height: 3}
	early.Times[3] = 1
	raw := early.Encode(nil)
	if decoded, ok := DecodeState(raw); !ok || decoded != early {
		t.Fatal("an early state was rejected")
	}
	binary.LittleEndian.PutUint32(raw[76+4*4:], 1)
	if _, ok := DecodeState(raw); ok {
		t.Fatal("a timestamp past the tip decoded")
	}
}
