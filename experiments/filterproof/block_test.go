package filterproof

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/roasbeef/fermion/filterproof/directsha"
)

// testTx is a transaction to serialize without witnesses.
type testTx struct {
	spends  [][]byte
	scripts []string
}

func (tx testTx) serialize() []byte {
	out := binary.LittleEndian.AppendUint32(nil, 2)
	out = appendCompactSize(out, uint64(len(tx.spends)))
	for i, outpoint := range tx.spends {
		out = append(out, outpoint...)
		// A signature script of some length, to move what follows it.
		out = append(appendCompactSize(out, uint64(i)), make([]byte, i)...)
		out = binary.LittleEndian.AppendUint32(out, 0xfffffffe)
	}
	out = appendCompactSize(out, uint64(len(tx.scripts)))
	for i, script := range tx.scripts {
		out = binary.LittleEndian.AppendUint64(out, uint64(i))
		out = appendCompactSize(out, uint64(len(script)))
		out = append(out, script...)
	}

	return binary.LittleEndian.AppendUint32(out, 0)
}

func (tx testTx) txid() [32]byte {
	return doubleSHA256(tx.serialize())
}

func outpoint(txid [32]byte, index uint32) []byte {
	return binary.LittleEndian.AppendUint32(txid[:], index)
}

func coinbase(scripts ...string) testTx {
	return testTx{
		spends: [][]byte{outpoint([32]byte{}, 0xffffffff)}, scripts: scripts,
	}
}

// rawRoot folds leaves as Bitcoin does. Unlike merkleRoot, it accepts equal
// pairs, so the tests can make lists that share a root.
func rawRoot(level [][32]byte) [32]byte {
	for len(level) > 1 {
		var up [][32]byte
		for i := 0; i < len(level); i += 2 {
			right := min(i+1, len(level)-1)
			up = append(up, doubleSHA256(
				append(bytes.Clone(level[i][:]), level[right][:]...),
			))
		}
		level = up
	}

	return level[0]
}

// serializeBlock puts serialized transactions after a header with their
// root.
func serializeBlock(txs ...[]byte) []byte {
	var leaves [][32]byte
	for _, tx := range txs {
		leaves = append(leaves, doubleSHA256(tx))
	}
	out := make([]byte, HeaderSize)
	root := rawRoot(leaves)
	copy(out[36:], root[:])
	out = appendCompactSize(out, uint64(len(txs)))
	for _, tx := range txs {
		out = append(out, tx...)
	}

	return out
}

// TestElements checks each candidate on a block with repeats of every
// sort: a script paid twice, a transaction spent twice, a spend of an
// output from the same block, and outputs that BIP158 leaves out.
func TestElements(t *testing.T) {
	outside, other := [32]byte{1}, [32]byte{2}
	first := coinbase("miner", "", "\x6acommitment")
	pay := testTx{
		spends:  [][]byte{outpoint(outside, 0), outpoint(outside, 7)},
		scripts: []string{"alice", "bob", "alice"},
	}
	chained := testTx{
		spends:  [][]byte{outpoint(pay.txid(), 1), outpoint(other, 3)},
		scripts: []string{"carol"},
	}
	raw := serializeBlock(
		first.serialize(), pay.serialize(), chained.serialize(),
	)
	b, ok := ParseBlock(raw)
	if !ok {
		t.Fatal("rejected a valid block")
	}
	if b.Hash != doubleSHA256(raw[:HeaderSize]) || len(b.Txids) != 3 ||
		b.Txids[2] != chained.txid() {

		t.Fatal("wrong block hash or txids")
	}
	created := []string{"miner", "alice", "bob", "alice", "carol"}
	inside := pay.txid()
	for kind, spent := range map[Kind][]string{
		CreatedOnly: {},
		Outpoints: {
			string(outpoint(outside, 0)), string(outpoint(outside, 7)),
			string(outpoint(inside, 1)), string(outpoint(other, 3)),
		},
		Txids: {
			string(outside[:]), string(outside[:]), string(inside[:]),
			string(other[:]),
		},
		OutsideTxids: {
			string(outside[:]), string(outside[:]), string(other[:]),
		},
	} {
		want := append(append([]string{}, created...), spent...)
		var got []string
		for _, e := range b.Elements(kind) {
			got = append(got, string(e))
		}
		if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
			t.Errorf("%v: got %q, want %q", kind, got, want)
		}
	}
	if b.Elements(numKinds) != nil || b.Elements(-1) != nil {
		t.Error("an unknown kind has elements")
	}
}

// TestParseBlockRejects checks the rules that tie a list of transactions
// to its header.
func TestParseBlockRejects(t *testing.T) {
	spend := func(n byte) []byte {
		return testTx{
			spends:  [][]byte{outpoint([32]byte{n}, 0)},
			scripts: []string{"script"},
		}.serialize()
	}
	first := coinbase("miner").serialize()
	valid := serializeBlock(first, spend(1), spend(2))
	if _, ok := ParseBlock(valid); !ok {
		t.Fatal("rejected a valid block")
	}

	// Every shorter input and every changed byte of the body has to
	// fail. The header's other fields are not checked here.
	for n := range valid {
		if _, ok := ParseBlock(valid[:n]); ok {
			t.Fatalf("accepted the first %d bytes", n)
		}
	}
	for at := 36; at < len(valid); at++ {
		if at == 68 {
			at = HeaderSize
		}
		changed := bytes.Clone(valid)
		changed[at] ^= 1
		if _, ok := ParseBlock(changed); ok {
			t.Fatalf("accepted a change to byte %d", at)
		}
	}

	// These have the same root as a valid block.
	repeated := serializeBlock(first, spend(1), spend(2), spend(2))
	if !bytes.Equal(repeated[36:68], valid[36:68]) {
		t.Fatal("the repeated list has another root")
	}
	four := serializeBlock(first, spend(1), spend(2), spend(3))
	var nodes []byte
	for _, tx := range [][]byte{first, spend(1), spend(2), spend(3)} {
		id := doubleSHA256(tx)
		nodes = append(nodes, id[:]...)
	}
	inner := serializeBlock(nodes[:64], nodes[64:])
	if !bytes.Equal(inner[36:68], four[36:68]) {
		t.Fatal("the inner nodes have another root")
	}

	long := bytes.Clone(valid[:HeaderSize])
	long = append(long, 0xfd, 3, 0)
	long = append(long, valid[HeaderSize+1:]...)
	huge := bytes.Clone(valid[:HeaderSize])
	huge = append(huge, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f)
	huge = append(huge, valid[HeaderSize+1:]...)
	two := testTx{
		spends: [][]byte{
			outpoint([32]byte{}, 0xffffffff), outpoint([32]byte{1}, 0),
		},
		scripts: []string{"script"},
	}.serialize()
	for name, raw := range map[string][]byte{
		"repeated last transaction":    repeated,
		"inner nodes as transactions":  inner,
		"trailing byte":                append(bytes.Clone(valid), 0),
		"count in more bytes":          long,
		"count past the end":           huge,
		"no coinbase":                  serializeBlock(spend(1), spend(2)),
		"two coinbases":                serializeBlock(first, coinbase("x").serialize()),
		"coinbase with another input":  serializeBlock(two),
		"null outpoint in a later one": serializeBlock(first, two),
		"no transactions":              append(make([]byte, HeaderSize), 0),
		"no outputs":                   serializeBlock(coinbase().serialize()),
	} {
		if _, ok := ParseBlock(raw); ok {
			t.Errorf("accepted a block with: %s", name)
		}
	}
}

// nodesOf copies hashes to aligned nodes.
func nodesOf(hashes [][32]byte) []directsha.Node {
	nodes := make([]directsha.Node, len(hashes))
	copy(directsha.Views(nodes), hashes)

	return nodes
}

// TestParseKeepsTxids checks that folding the tree leaves the txids alone.
func TestParseKeepsTxids(t *testing.T) {
	var txs [][]byte
	for n := byte(0); n < 23; n++ {
		tx := testTx{
			spends:  [][]byte{outpoint([32]byte{n}, 1)},
			scripts: []string{string(make([]byte, n))},
		}.serialize()
		if n == 0 {
			tx = coinbase("miner").serialize()
		}
		txs = append(txs, tx)
		b, ok := ParseBlock(serializeBlock(txs...))
		if !ok || len(b.Txids) != len(txs) {
			t.Fatalf("rejected %d transactions", len(txs))
		}
		for i, tx := range txs {
			if b.Txids[i] != doubleSHA256(tx) {
				t.Fatalf("txid %d of %d changed", i, len(txs))
			}
		}
	}
}

// TestMerkleRoot compares the roots with a direct fold for every size up
// to 40, with an equal pair rejected at each place.
func TestMerkleRoot(t *testing.T) {
	var leaves [][32]byte
	for n := 1; n <= 40; n++ {
		leaves = append(leaves, doubleSHA256([]byte{byte(n)}))
		got, ok := merkleRoot(nodesOf(leaves))
		if !ok || got != rawRoot(leaves) {
			t.Fatalf("wrong root for %d leaves", n)
		}
		for i := 0; i+1 < n; i += 2 {
			bad := append([][32]byte{}, leaves...)
			bad[i+1] = bad[i]
			if _, ok := merkleRoot(nodesOf(bad)); ok {
				t.Fatalf("accepted an equal pair at %d of %d", i, n)
			}
		}
	}
}

// TestMerkleRootInnerPair repeats the last two of six transactions. The
// root stays the same, and the equal pair is above the txids.
func TestMerkleRootInnerPair(t *testing.T) {
	var six [][32]byte
	for n := range byte(6) {
		six = append(six, doubleSHA256([]byte{n}))
	}
	eight := append(six[:6:6], six[4], six[5])
	root, ok := merkleRoot(nodesOf(six))
	if !ok || root != rawRoot(eight) {
		t.Fatal("the test needs two lists with one root")
	}
	if _, ok := merkleRoot(nodesOf(eight)); ok {
		t.Fatal("accepted an equal pair of inner nodes")
	}
}

// TestTxidSet checks lookups when every txid wants the same slot.
func TestTxidSet(t *testing.T) {
	var in [][32]byte
	for i := range 100 {
		in = append(in, [32]byte{8: byte(i), 9: 1})
	}
	for n := range len(in) {
		s := newTxidSet(in[:n])
		for i := range in {
			if s.has(in[i]) != (i < n) {
				t.Fatalf("wrong answer for %d of %d", i, n)
			}
		}
	}
}
