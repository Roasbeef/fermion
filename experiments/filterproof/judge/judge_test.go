package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/aead/siphash"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/filterproof"
)

// btcdFilter builds a basic-filter-style GCS with btcd.
func btcdFilter(t *testing.T, hash *chainhash.Hash, elements [][]byte) []byte {
	t.Helper()
	b := builder.WithKeyHash(hash)
	for _, e := range elements {
		b.AddEntry(e)
	}
	f, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.NBytes()
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

// TestRandomSetsMatchBtcd compares the sorted and hinted filters with
// btcd's over random sets with repeats, and lengths from 1 to 600.
func TestRandomSetsMatchBtcd(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 1))
	for range 300 {
		var hash chainhash.Hash
		for i := range hash {
			hash[i] = byte(rng.Uint32())
		}
		var elements [][]byte
		for range 1 + rng.IntN(800) {
			e := make([]byte, 1+rng.IntN(600))
			e[0] = byte(rng.IntN(4))
			elements = append(elements, e)
		}
		raw := [32]byte(hash)
		want := btcdFilter(t, &hash, elements)
		if !bytes.Equal(filterproof.BuildGCS(&raw, elements), want) {
			t.Fatal("the sorted filter differs from btcd's")
		}
		n, positions := filterproof.GCSHint(&raw, elements)
		got, ok := filterproof.CheckGCS(&raw, elements, n, positions)
		if !ok || !bytes.Equal(got, want) {
			t.Fatal("the hinted filter differs from btcd's")
		}
	}
}

// TestReducedCollision finds different elements that BIP158 maps to one
// value. btcd keeps both, with a gap of zero, so N does not fall. A rule
// that requires the values to increase would reject this filter.
func TestReducedCollision(t *testing.T) {
	hash := chainhash.Hash{9}
	key := builder.DeriveKey(&hash)
	const n = 8
	value := func(e []byte) uint64 {
		hi, _ := bits.Mul64(siphash.Sum64(e, &key), n*builder.DefaultM)
		return hi
	}
	seen := map[uint64][]byte{}
	var elements [][]byte
	for i := uint32(0); elements == nil; i++ {
		e := binary.BigEndian.AppendUint32(nil, i)
		if other, ok := seen[value(e)]; ok {
			elements = [][]byte{e, other}
		}
		seen[value(e)] = e
	}
	for i := byte(0); len(elements) < n; i++ {
		elements = append(elements, []byte{i})
	}
	// Repeat one of the two, which must not change the filter.
	elements = append(elements, elements[0])

	want := btcdFilter(t, &hash, elements)
	if want[0] != n {
		t.Fatalf("btcd has N = %d", want[0])
	}
	raw := [32]byte(hash)
	count, positions := filterproof.GCSHint(&raw, elements)
	got, ok := filterproof.CheckGCS(&raw, elements, count, positions)
	if !ok || count != n || !bytes.Equal(got, want) ||
		!bytes.Equal(filterproof.BuildGCS(&raw, elements), want) {

		t.Fatal("a collision gives another filter")
	}
	if positions[0] == positions[1] || positions[0] != positions[n] {
		t.Fatal("the hint merges different elements or splits equal ones")
	}

	// A prover that merges the two makes a filter with the wrong N.
	for i := range positions {
		if positions[i] > max(positions[0], positions[1]) {
			positions[i]--
		}
	}
	low := min(positions[0], positions[1])
	positions[0], positions[1], positions[n] = low, low, low
	if _, ok := filterproof.CheckGCS(
		&raw, elements, n-1, positions,
	); ok {
		t.Fatal("accepted two elements in one position")
	}
}

// chain builds blocks in memory, with the spent-output lists that block-dn
// would serve.
type chain struct {
	t       *testing.T
	scripts map[wire.OutPoint][]byte
	blocks  []*block
}

type payment struct {
	from []wire.OutPoint
	to   []string
}

// add appends a block and returns its transaction hashes, without the
// coinbase's. An input of index -1 spends output 0 of the transaction
// before it.
func (c *chain) add(payments ...payment) []chainhash.Hash {
	c.t.Helper()
	msg := wire.NewMsgBlock(&wire.BlockHeader{Nonce: uint32(len(c.blocks))})
	cb := wire.NewMsgTx(2)
	cb.AddTxIn(wire.NewTxIn(
		&wire.OutPoint{Index: math.MaxUint32},
		[]byte{byte(len(c.blocks)), 1}, nil,
	))
	cb.AddTxOut(wire.NewTxOut(50, []byte("miner")))
	cb.AddTxOut(wire.NewTxOut(0, []byte("\x6acommitment")))
	if err := msg.AddTransaction(cb); err != nil {
		c.t.Fatal(err)
	}
	type spent struct {
		ScriptPubKey map[string]string `json:"scriptPubKey"`
	}
	lists := [][]spent{{}}
	var ids []chainhash.Hash
	for _, p := range payments {
		tx := wire.NewMsgTx(2)
		list := []spent{}
		for _, at := range p.from {
			if at.Index == math.MaxUint32 {
				at = wire.OutPoint{Hash: ids[len(ids)-1]}
			}
			// A witness checks that the filters ignore it.
			tx.AddTxIn(wire.NewTxIn(&at, nil, [][]byte{{1, 2, 3}}))
			list = append(list, spent{map[string]string{
				"hex": hex.EncodeToString(c.scripts[at]),
			}})
		}
		for _, to := range p.to {
			tx.AddTxOut(wire.NewTxOut(1, []byte(to)))
		}
		lists = append(lists, list)
		if err := msg.AddTransaction(tx); err != nil {
			c.t.Fatal(err)
		}
		ids = append(ids, tx.TxHash())
		for i, to := range p.to {
			c.scripts[wire.OutPoint{
				Hash: tx.TxHash(), Index: uint32(i),
			}] = []byte(to)
		}
	}
	var leaves []*chainhash.Hash
	for _, tx := range msg.Transactions {
		id := tx.TxHash()
		leaves = append(leaves, &id)
	}
	for len(leaves) > 1 {
		var up []*chainhash.Hash
		for i := 0; i < len(leaves); i += 2 {
			right := leaves[min(i+1, len(leaves)-1)]
			h := chainhash.DoubleHashH(append(leaves[i][:], right[:]...))
			up = append(up, &h)
		}
		leaves = up
	}
	msg.Header.MerkleRoot = *leaves[0]

	var raw bytes.Buffer
	if err := msg.Serialize(&raw); err != nil {
		c.t.Fatal(err)
	}
	list, err := json.Marshal(lists)
	if err != nil {
		c.t.Fatal(err)
	}
	b, err := digest(len(c.blocks), raw.Bytes(), list, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	c.blocks = append(c.blocks, b)

	return ids
}

// outside returns an output from before the chain starts.
func (c *chain) outside(n byte, script string) wire.OutPoint {
	at := wire.OutPoint{Hash: chainhash.Hash{n, 0xff}}
	c.scripts[at] = []byte(script)

	return at
}

func newWallet(blocks []*block, scripts ...string) *wallet {
	w := &wallet{
		profile: "test", scripts: map[scriptID][]byte{},
		old: map[wire.OutPoint]scriptID{}, truth: map[event]struct{}{},
	}
	for _, s := range scripts {
		w.scripts[idOf([]byte(s))] = []byte(s)
	}
	fill([]*wallet{w}, blocks)

	return w
}

// previous stands for output 0 of the transaction before it in a block.
var previous = wire.OutPoint{Index: math.MaxUint32}

// sampleChain pays a wallet in each way the replay has to handle: an old
// output, a sweep to a stranger, a spend in the block that paid it, and a
// batch payment whose other outputs are spent later.
func sampleChain(t *testing.T) (*chain, *wallet) {
	c := &chain{t: t, scripts: map[wire.OutPoint][]byte{}}
	old := c.outside(1, "mine")
	fee := func(n byte) wire.OutPoint { return c.outside(n, "stranger") }
	c.add(payment{[]wire.OutPoint{fee(2)}, []string{"noise"}})
	c.add(payment{[]wire.OutPoint{old}, []string{"elsewhere"}})
	paid := c.add(payment{[]wire.OutPoint{fee(3)}, []string{"mine"}})
	c.add(payment{[]wire.OutPoint{fee(4)}, []string{"noise two"}})
	c.add(payment{
		[]wire.OutPoint{{Hash: paid[0]}}, []string{"elsewhere too"},
	})
	c.add(
		payment{[]wire.OutPoint{fee(5)}, []string{"mine"}},
		payment{[]wire.OutPoint{previous}, []string{"stranger two"}},
	)
	batch := c.add(payment{
		[]wire.OutPoint{fee(6)}, []string{"mine", "theirs", "theirs two"},
	})
	c.add(payment{[]wire.OutPoint{{Hash: batch[0], Index: 1}}, []string{"away"}})
	c.add(payment{[]wire.OutPoint{{Hash: batch[0]}}, []string{"swept"}})

	return c, newWallet(c.blocks, "mine")
}

func mustRun(t *testing.T, w *wallet, blocks []*block, f filter, s source) (
	*result, int, int,
) {

	t.Helper()
	r, err := w.run(blocks, f, s)
	if err != nil {
		t.Fatal(err)
	}
	receives, spends, err := w.missed(r)
	if err != nil {
		t.Fatal(err)
	}

	return r, receives, spends
}

// TestReplay checks every filter on the sample chain. Only the created
// scripts alone miss anything, and they miss all the spends in blocks that
// do not pay the wallet.
func TestReplay(t *testing.T) {
	c, w := sampleChain(t)
	if len(w.truth) != 7 || len(w.old) != 1 {
		t.Fatalf("the chain has %d events and %d old outputs",
			len(w.truth), len(w.old))
	}
	for f := range numFilters {
		r, receives, spends := mustRun(t, w, c.blocks, f, honest(c.blocks))
		wantSpends := 0
		if f == created {
			wantSpends = 3
		}
		if receives != 0 || spends != wantSpends {
			t.Errorf("%s misses %d receives and %d spends",
				filterNames[f], receives, spends)
		}
		// Someone else's output of the batch payment is spent in block
		// 7. Only a txid matches it.
		linked := 0
		if f == txids || f == outsideTxids {
			linked = 1
		}
		if r.linkedBlocks != linked || r.falseBlocks != linked {
			t.Errorf("%s fetched %d false blocks, %d of them linked",
				filterNames[f], r.falseBlocks, r.linkedBlocks)
		}
		if r.scanned != len(c.blocks) {
			t.Errorf("%s scanned %d filters", filterNames[f], r.scanned)
		}
	}
}

// without serves a filter for one block that leaves out one element.
func without(
	t *testing.T, blocks []*block, at int, f filter, elements [][]byte,
	drop []byte,
) source {

	t.Helper()
	var rest [][]byte
	for _, e := range elements {
		if !bytes.Equal(e, drop) {
			rest = append(rest, e)
		}
	}
	if len(rest) == len(elements) {
		t.Fatal("the element to leave out is not there")
	}
	hash := [32]byte(blocks[at].hash)
	bad := filterproof.BuildGCS(&hash, rest)

	return func(i int, g filter) []byte {
		if i == at && g == f {
			return bad
		}

		return blocks[i].filters[g]
	}
}

// TestOmission checks that the replay notices a filter without one needed
// element. Otherwise it could not show that a filter finds everything.
func TestOmission(t *testing.T) {
	c, w := sampleChain(t)

	// An ordinary spend needs the spent element. In block 4, the wallet's
	// output from block 2 is swept.
	var sweep wire.OutPoint
	for e := range w.truth {
		if e.block == 4 && e.spend {
			sweep = e.at
		}
	}
	point := binary.LittleEndian.AppendUint32(
		bytes.Clone(sweep.Hash[:]), sweep.Index,
	)
	base := [][]byte{[]byte("miner"), []byte("elsewhere too")}
	for f, spent := range map[filter][]byte{
		outpoints: point, txids: point[:32], outsideTxids: point[:32],
	} {
		serve := without(t, c.blocks, 4, f, append(base, spent), spent)
		_, receives, spends := mustRun(t, w, c.blocks, f, serve)
		if receives != 0 || spends != 1 {
			t.Errorf("%s without the spent element misses %d, %d",
				filterNames[f], receives, spends)
		}
	}

	// A spend in the block that paid needs the created script. The
	// wallet does not know the outpoint yet, so leaving that out changes
	// nothing, and C never had its txid.
	var inner wire.OutPoint
	for e := range w.truth {
		if e.block == 5 && e.spend {
			inner = e.at
		}
	}
	point = binary.LittleEndian.AppendUint32(
		bytes.Clone(inner.Hash[:]), inner.Index,
	)
	elements := [][]byte{
		[]byte("miner"), []byte("mine"), []byte("stranger two"), point,
	}
	serve := without(t, c.blocks, 5, outpoints, elements, point)
	if _, receives, spends := mustRun(
		t, w, c.blocks, outpoints, serve,
	); receives != 0 || spends != 0 {

		t.Errorf("needed the same-block outpoint: %d, %d", receives, spends)
	}
	serve = without(t, c.blocks, 5, outpoints, elements, []byte("mine"))
	if _, receives, spends := mustRun(
		t, w, c.blocks, outpoints, serve,
	); receives != 1 || spends != 1 {

		t.Errorf("without the created script: missed %d, %d", receives, spends)
	}
}

// TestForgottenOutputs checks that a wallet which starts without its old
// outputs misses their spends, except with the basic filter. This is the
// cost of matching outpoints.
func TestForgottenOutputs(t *testing.T) {
	c, w := sampleChain(t)
	clear(w.old)
	for f, want := range map[filter]int{
		outpoints: 1, txids: 1, outsideTxids: 1,
	} {
		if _, receives, spends := mustRun(
			t, w, c.blocks, f, honest(c.blocks),
		); receives != 0 || spends != want {

			t.Errorf("%s misses %d, %d", filterNames[f], receives, spends)
		}
	}
	// The basic filter still shows the block, but this wallet model
	// follows outpoints, so it needs the script of what an input spends.
	r, err := w.run(c.blocks, basic, honest(c.blocks))
	if err != nil {
		t.Fatal(err)
	}
	if r.blocks != 6 {
		t.Errorf("the basic filter shows %d blocks, not 6", r.blocks)
	}
}

// TestLateImport checks the second pass. A script imported after block 5
// was paid before the import, with one spend on each side of it.
func TestLateImport(t *testing.T) {
	c := &chain{t: t, scripts: map[wire.OutPoint][]byte{}}
	paid := c.add(payment{
		[]wire.OutPoint{c.outside(1, "x")}, []string{"late", "late"},
	})
	for n := byte(2); n < 5; n++ {
		c.add(payment{[]wire.OutPoint{c.outside(n, "x")}, []string{"mine"}})
	}
	c.add(payment{[]wire.OutPoint{{Hash: paid[0]}}, []string{"y"}})
	c.add(payment{[]wire.OutPoint{c.outside(6, "x")}, []string{"noise"}})
	c.add(payment{[]wire.OutPoint{{Hash: paid[0], Index: 1}}, []string{"z"}})
	w := newWallet(c.blocks, "mine", "late")
	w.late, w.lateAt = idOf([]byte("late")), 5
	for f := range numFilters {
		r, receives, spends := mustRun(t, w, c.blocks, f, honest(c.blocks))
		want := 0
		if f == created {
			want = 2
		}
		if receives != 0 || spends != want {
			t.Errorf("%s misses %d, %d", filterNames[f], receives, spends)
		}
		if r.scanned != len(c.blocks)+6 {
			t.Errorf("%s scanned %d filters", filterNames[f], r.scanned)
		}
	}
}

// TestMissedRejectsInventions checks that a replay cannot count an event
// that never happened.
func TestMissedRejectsInventions(t *testing.T) {
	_, w := sampleChain(t)
	r := &result{found: map[event]struct{}{{block: 3}: {}}}
	if _, _, err := w.missed(r); !errors.Is(err, errMismatch) {
		t.Fatalf("got %v", err)
	}
}

// TestDigestRejects changes block-dn's side of the comparison.
func TestDigestRejects(t *testing.T) {
	msg := wire.NewMsgBlock(&wire.BlockHeader{})
	cb := wire.NewMsgTx(2)
	cb.AddTxIn(wire.NewTxIn(
		&wire.OutPoint{Index: math.MaxUint32}, []byte{1, 2}, nil,
	))
	cb.AddTxOut(wire.NewTxOut(50, []byte("miner")))
	if err := msg.AddTransaction(cb); err != nil {
		t.Fatal(err)
	}
	msg.Header.MerkleRoot = cb.TxHash()
	serialize := func() []byte {
		var raw bytes.Buffer
		if err := msg.Serialize(&raw); err != nil {
			t.Fatal(err)
		}

		return raw.Bytes()
	}
	raw, hash := serialize(), msg.BlockHash()
	served := btcdFilter(t, &hash, [][]byte{[]byte("miner")})
	if _, err := digest(1, raw, []byte("[[]]"), served); err != nil {
		t.Fatal(err)
	}
	bad := bytes.Clone(served)
	bad[len(bad)-1] ^= 1
	msg.Header.MerkleRoot[0] ^= 1
	for name, in := range map[string][3][]byte{
		"another filter":        {raw, []byte("[[]]"), bad},
		"a missing spent list":  {raw, []byte("[]"), served},
		"a spend of a coinbase": {raw, []byte(`[[{}]]`), served},
		"another Merkle root":   {serialize(), []byte("[[]]"), nil},
	} {
		if _, err := digest(1, in[0], in[1], in[2]); !errors.Is(
			err, errMismatch,
		) {
			t.Errorf("accepted %s: %v", name, err)
		}
	}
}

// TestSameParse changes each part of a parse that the filters use. All but
// the hash and txids would pass a comparison of the filters alone.
func TestSameParse(t *testing.T) {
	id := chainhash.Hash{1}
	tx := wire.NewMsgTx(2)
	tx.AddTxIn(wire.NewTxIn(&wire.OutPoint{Index: math.MaxUint32}, []byte{1, 2}, nil))
	tx.AddTxOut(wire.NewTxOut(1, []byte("miner")))
	tx.AddTxOut(wire.NewTxOut(0, []byte("\x6acommitment")))
	spend := wire.NewMsgTx(2)
	spend.AddTxIn(wire.NewTxIn(&wire.OutPoint{Hash: id, Index: 258}, nil, nil))
	spend.AddTxIn(wire.NewTxIn(&wire.OutPoint{Hash: id, Index: 3}, nil, nil))
	spend.AddTxOut(wire.NewTxOut(1, []byte("alice")))
	spend.AddTxOut(wire.NewTxOut(1, nil))
	first, second := tx.TxHash(), spend.TxHash()
	msg := wire.NewMsgBlock(&wire.BlockHeader{
		MerkleRoot: chainhash.DoubleHashH(append(first[:], second[:]...)),
	})
	for _, tx := range []*wire.MsgTx{tx, spend} {
		if err := msg.AddTransaction(tx); err != nil {
			t.Fatal(err)
		}
	}
	var raw bytes.Buffer
	if err := msg.SerializeNoWitness(&raw); err != nil {
		t.Fatal(err)
	}
	parse := func() *filterproof.Block {
		b, ok := filterproof.ParseBlock(raw.Bytes())
		if !ok {
			t.Fatal("rejected a valid block")
		}

		return b
	}
	if b := parse(); !sameParse(b, msg) || len(b.Created) != 2 || len(b.Spent) != 2 {
		t.Fatal("a valid parse differs from btcd's")
	}
	for name, change := range map[string]func(b *filterproof.Block){
		"another hash":         func(b *filterproof.Block) { b.Hash[0] ^= 1 },
		"another txid":         func(b *filterproof.Block) { b.Txids[1][0] ^= 1 },
		"a missing script":     func(b *filterproof.Block) { b.Created = b.Created[1:] },
		"a short script":       func(b *filterproof.Block) { b.Created[0] = b.Created[0][1:] },
		"a missing outpoint":   func(b *filterproof.Block) { b.Spent = b.Spent[:1] },
		"outpoints in reverse": func(b *filterproof.Block) { b.Spent[0], b.Spent[1] = b.Spent[1], b.Spent[0] },
		"an extra outpoint":    func(b *filterproof.Block) { b.Spent = append(b.Spent, b.Spent[0]) },
	} {
		b := parse()
		change(b)
		if sameParse(b, msg) {
			t.Errorf("missed %s", name)
		}
	}
}

// TestCensusEarly checks that a script counts as early only if it is paid
// by the block after which late imports happen.
func TestCensusEarly(t *testing.T) {
	c := &chain{t: t, scripts: map[wire.OutPoint][]byte{}}
	for n := range byte(6) {
		c.add(payment{
			[]wire.OutPoint{c.outside(n+1, "x")},
			[]string{fmt.Sprintf("paid %d", n)},
		})
	}
	all := census(c.blocks)
	for n := range 6 {
		got := all[idOf(fmt.Appendf(nil, "paid %d", n))].early
		if want := n <= importAfter(6); got != want {
			t.Errorf("paid in block %d: early is %v", n, got)
		}
	}
}

// TestPick checks that the choice of wallets depends only on the seed, and
// that each wallet fits its profile and shares no script with another of
// the same kind.
func TestPick(t *testing.T) {
	all := map[scriptID]history{}
	for i := range 4000 {
		all[idOf(fmt.Append(nil, i))] = history{
			receives: 1 + uint32(i%2)*30, spends: 1, batch: i%4 == 0,
			sameBlock: i%4 < 2, quietSpend: i%8 != 1, early: i%8 < 6,
		}
	}
	first, err := pick(7, all, 100)
	if err != nil {
		t.Fatal(err)
	}
	second, err := pick(7, all, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != len(profiles)*walletsEach {
		t.Fatalf("got %d wallets", len(first))
	}
	used := map[string]map[scriptID]bool{}
	for i, w := range first {
		if fmt.Sprint(w) != fmt.Sprint(second[i]) {
			t.Fatal("the same seed gives other wallets")
		}
		p := profiles[i/walletsEach]
		if w.profile != p.name || (w.late != 0) != p.late ||
			len(w.scripts) != activeScripts || len(w.absent) != absentScripts {

			t.Fatalf("bad %s wallet", p.name)
		}
		if used[p.name] == nil {
			used[p.name] = map[scriptID]bool{}
		}
		for id := range w.scripts {
			if !p.fits(all[id]) || used[p.name][id] {
				t.Fatalf("a %s wallet has the wrong scripts", p.name)
			}
			used[p.name][id] = true
		}
	}
	if _, err := pick(7, map[scriptID]history{1: {}}, 100); err == nil {
		t.Fatal("picked wallets from too few scripts")
	}
}

// TestParallel checks that an error is returned and stops new work.
func TestParallel(t *testing.T) {
	want := errors.New("stop")
	done := make([]bool, 1000)
	if err := parallel(len(done), func(i int) error {
		done[i] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := range done {
		if !done[i] {
			t.Fatalf("skipped %d", i)
		}
	}
	if err := parallel(1000, func(i int) error {
		if i == 3 {
			return want
		}
		return nil
	}); !errors.Is(err, want) {
		t.Fatalf("got %v", err)
	}
}

// TestSampleBlocks checks the choice of blocks and that a written one is
// the block without its witnesses.
func TestSampleBlocks(t *testing.T) {
	c, _ := sampleChain(t)
	for i, size := range []int{5, 1, 9, 9, 4, 1, 7, 3, 2} {
		c.blocks[i].stripped = size
	}
	got := sampleBlocks(c.blocks)
	if len(got) != 3 || got[0].Height != 1 || got[1].Height != 4 ||
		got[2].Height != 3 {

		t.Fatalf("picked %+v", got)
	}

	tx := wire.NewMsgTx(2)
	tx.AddTxIn(wire.NewTxIn(
		&wire.OutPoint{Index: math.MaxUint32}, []byte{1, 2}, [][]byte{{9}},
	))
	tx.AddTxOut(wire.NewTxOut(50, []byte("miner")))
	msg := wire.NewMsgBlock(&wire.BlockHeader{MerkleRoot: tx.TxHash()})
	if err := msg.AddTransaction(tx); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if err := msg.Serialize(&raw); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "blocks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blockFile(dir, 5), raw.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := writeStripped(dir, out, "small", 5); err != nil {
		t.Fatal(err)
	}
	stripped, err := os.ReadFile(filepath.Join(out, "small.block"))
	if err != nil {
		t.Fatal(err)
	}
	b, ok := filterproof.ParseBlock(stripped)
	if !ok || b.Hash != [32]byte(msg.BlockHash()) ||
		len(stripped) >= raw.Len() {

		t.Fatal("the written block is not the one without witnesses")
	}
}

// TestAimFuse checks that the search finds filters which pass the check
// and match many targets, and no more than there are spare slots.
func TestAimFuse(t *testing.T) {
	hash := [32]byte{3}
	elements := randomScripts(rand.New(rand.NewPCG(5, 5)), 2000)
	row, f, err := aimFuse(&hash, elements, 9)
	if err != nil {
		t.Fatal(err)
	}
	if row.Elements != len(elements) || row.Targets < 100 ||
		row.Elements+row.Targets > row.Slots {

		t.Fatalf("got %+v", row)
	}
	if !filterproof.CheckFuse(&hash, elements, f) {
		t.Fatal("the aimed filter fails the check")
	}
	for _, target := range randomScripts(
		rand.New(rand.NewPCG(9, 1)), row.Targets,
	) {
		if !f.Match(&hash, target) {
			t.Fatal("a target does not match")
		}
	}
	if _, _, err := aimFuse(&hash, nil, 9); !errors.Is(err, errMismatch) {
		t.Fatalf("aimed an empty filter: %v", err)
	}
}

// TestReceipt checks the stored receipt: the filters that have to find
// every event did, each profile has all its rows, and the cycle counts are
// for its sample blocks.
func TestReceipt(t *testing.T) {
	read := func(path string, v any) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatal(err)
		}
	}
	var r receipt
	read("receipt.json", &r)
	if r.Blocks != windowBlocks || r.MatchedBasicFilters != windowBlocks ||
		r.LastHash != lastHash || len(r.Filters) != int(numFilters) ||
		len(r.Replays) != len(profiles)*int(numFilters) {

		t.Fatal("the receipt is not for the whole window")
	}
	for i, row := range r.Replays {
		if row.Profile != profiles[i/int(numFilters)].name ||
			row.Filter != filterNames[i%int(numFilters)] {

			t.Fatalf("row %d is for %s, %s", i, row.Profile, row.Filter)
		}
		missed := row.MissedReceives + row.MissedSpends
		if row.Receives == 0 || row.Spends == 0 ||
			(mustFind(row.Filter) && missed != 0) {

			t.Errorf("%s, %s misses %d of %d events", row.Profile,
				row.Filter, missed, row.Receives+row.Spends)
		}
	}

	// About 256 matches are expected, with a standard deviation of 16.
	// Five of those is a wide bound for six rows.
	if len(r.FuseMatches) != 6 {
		t.Fatalf("%d false-match rows", len(r.FuseMatches))
	}
	for _, row := range r.FuseMatches {
		if row.Probes != probeChunks*chunkProbes ||
			math.Abs(float64(row.Matches)-256) > 80 {

			t.Errorf("%+v", row)
		}
	}

	var cycles struct {
		Blocks []struct {
			Name, Hash    string
			StrippedBytes int
		}
	}
	read("../cycles.json", &cycles)
	if len(cycles.Blocks) != len(r.Samples) {
		t.Fatal("the cycle counts are for other blocks")
	}
	for i, s := range r.Samples {
		b := cycles.Blocks[i]
		if b.Name != s.Name || b.Hash != s.Hash ||
			b.StrippedBytes != s.StrippedBytes {

			t.Errorf("the cycle counts are for %+v, not %+v", b, s)
		}
	}
}
