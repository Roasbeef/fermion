package join

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/roasbeef/fermion/chainproof"
)

var images = Images{Step: [32]byte{1}, Join: [32]byte{2}}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// anchor builds the state at height 973,727, the block before epoch 483.
func anchor(t *testing.T) chainproof.State {
	t.Helper()
	var pins struct {
		First struct {
			Height    uint32 `json:"height"`
			Work      string `json:"chainwork"`
			EpochTime uint32 `json:"epoch_first_timestamp"`
		} `json:"epoch_483_anchor"`
	}
	if err := json.Unmarshal(readFile(t, "chain.json"), &pins); err != nil {
		t.Fatal(err)
	}
	work, err := hex.DecodeString(pins.First.Work)
	if err != nil {
		t.Fatal(err)
	}
	state, ok := chainproof.Anchor(
		readFile(t, "testdata/epoch-483-context.bin"),
		pins.First.Height, pins.First.EpochTime, [32]byte(work),
	)
	if !ok {
		t.Fatal("the context headers do not link")
	}
	return state
}

// leaves splits epochs 483 and 484 into runs that each start from the state
// before them, as parallel provers would. It also returns the journal of
// one step over all the headers.
func leaves(t *testing.T, cuts ...int) (start [32]byte, runs [][]byte, whole []byte) {
	t.Helper()
	headers := slices.Concat(
		readFile(t, "testdata/epoch-483-headers.bin"),
		readFile(t, "testdata/epoch-484-headers.bin"),
	)
	state := anchor(t)
	start = state.Digest()
	whole, ok := chainproof.CheckFirst(images.Step, state.Encode(nil), headers)
	if !ok {
		t.Fatal("the headers were rejected")
	}
	from := 0
	for _, to := range append(cuts, len(headers)/chainproof.HeaderSize) {
		run := headers[from*chainproof.HeaderSize : to*chainproof.HeaderSize]
		journal, ok := chainproof.CheckFirst(images.Step, state.Encode(nil), run)
		if !ok || !state.Extend(run) {
			t.Fatal("a run was rejected")
		}
		runs = append(runs, journal)
		from = to
	}
	return start, runs, whole
}

func mustJoin(t *testing.T, left, right []byte, want [2][32]byte) []byte {
	t.Helper()
	journal, verify, ok := Check(images, left, right)
	if !ok || verify != want {
		t.Fatalf("join: ok %v, images %x", ok, verify)
	}
	return journal
}

// TestTreeMatchesOneStep joins four runs in three shapes. Each root has to
// cover what one step over all the headers covers, and each child has to be
// verified against the image that made it.
func TestTreeMatchesOneStep(t *testing.T) {
	start, l, whole := leaves(t, 7, 2016, 3000)
	step, joined := images.Step, images.Join
	a := mustJoin(t, l[0], l[1], [2][32]byte{step, step})
	b := mustJoin(t, l[2], l[3], [2][32]byte{step, step})
	balanced := mustJoin(t, a, b, [2][32]byte{joined, joined})
	leftDeep := mustJoin(t, mustJoin(t, a, l[2], [2][32]byte{joined, step}), l[3],
		[2][32]byte{joined, step})
	rightDeep := mustJoin(t, l[0], mustJoin(t, l[1], b, [2][32]byte{step, joined}),
		[2][32]byte{step, joined})
	if !bytes.Equal(balanced, leftDeep) || !bytes.Equal(balanced, rightDeep) {
		t.Fatal("the shape of the tree changes its journal")
	}
	end, ok := Verify(balanced, images, start)
	want, wantOK := chainproof.VerifyStepJournal(whole, images.Step, start)
	if !ok || !wantOK || end != want || end.Leaves != 2*chainproof.EpochBlocks {
		t.Fatal("the tree does not end where one step does")
	}
	if len(balanced) > MaxSize || len(whole) > MaxSize {
		t.Fatal("a journal is larger than MaxSize")
	}
}

func TestRejectsInvalidJoins(t *testing.T) {
	start, l, _ := leaves(t, 2016, 3000)
	pair := mustJoin(t, l[0], l[1], [2][32]byte{images.Step, images.Step})
	rename := func(data []byte, change func(*Images)) []byte {
		j, ok := Decode(data)
		if !ok {
			t.Fatal("the journal does not decode")
		}
		change(&j.Images)
		return j.Encode()
	}
	restep := func(data []byte, change func(*chainproof.StepJournal)) []byte {
		j, ok := chainproof.DecodeStepJournal(data)
		if !ok {
			t.Fatal("the journal does not decode")
		}
		change(&j)
		return j.Encode()
	}
	for _, c := range []struct {
		name        string
		left, right []byte
	}{
		{"reversed order", l[1], l[0]},
		{"a gap", l[0], l[2]},
		{"an overlap", pair, l[1]},
		{"the same child twice", l[0], l[0]},
		{"left step from another image", restep(l[0],
			func(j *chainproof.StepJournal) { j.Image[0] ^= 1 }), l[1]},
		{"right step from another image", l[0], restep(l[1],
			func(j *chainproof.StepJournal) { j.Image[0] ^= 1 })},
		{"join naming another step image",
			rename(pair, func(i *Images) { i.Step[0] ^= 1 }), l[2]},
		{"join naming another join image",
			rename(pair, func(i *Images) { i.Join[0] ^= 1 }), l[2]},
		{"left end differs only in its commitment", restep(l[0],
			func(j *chainproof.StepJournal) { j.End.Peaks[5][0] ^= 1 }), l[1]},
		{"left end differs only in its largest time", restep(l[0],
			func(j *chainproof.StepJournal) { j.End.MaxTime++ }), l[1]},
		{"empty left", nil, l[1]},
		{"short left", l[0][:len(l[0])-1], l[1]},
		{"long right", l[0], append(slices.Clone(l[1]), 0)},
		{"short join", pair[:len(pair)-1], l[2]},
	} {
		if _, _, ok := Check(images, c.left, c.right); ok {
			t.Errorf("%s: joined", c.name)
		}
	}

	// A verifier pins both images and the start, and a step journal is
	// never a root.
	for name, pin := range map[string]Images{
		"another step image": {Step: [32]byte{9}, Join: images.Join},
		"another join image": {Step: images.Step, Join: [32]byte{9}},
		"swapped images":     {Step: images.Join, Join: images.Step},
	} {
		if _, ok := Verify(pair, pin, start); ok {
			t.Errorf("%s: verified", name)
		}
	}
	other := start
	other[0] ^= 1
	if _, ok := Verify(pair, images, other); ok {
		t.Error("another start verified")
	}
	if _, ok := Verify(l[0], images, start); ok {
		t.Error("a step journal verified as a root")
	}
	if _, ok := chainproof.VerifyStepJournal(pair, images.Join, start); ok {
		t.Error("a join journal verified as a step")
	}
	if j, ok := Decode(pair); !ok || !bytes.Equal(j.Encode(), pair) {
		t.Error("the join journal does not round-trip")
	}
}
