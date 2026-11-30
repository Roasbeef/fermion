package filterproof

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
)

// sampleBlock has repeated scripts, two spends of one transaction and a
// spend of an output from the same block.
func sampleBlock() []byte {
	pay := testTx{
		spends:  [][]byte{outpoint([32]byte{1}, 0), outpoint([32]byte{1}, 1)},
		scripts: []string{"alice", "bob", "alice"},
	}

	return serializeBlock(
		coinbase("miner").serialize(), pay.serialize(), testTx{
			spends:  [][]byte{outpoint(pay.txid(), 0)},
			scripts: []string{"carol"},
		}.serialize(),
	)
}

// honestClaim makes a claim with the hint that its method needs.
func honestClaim(t *testing.T, raw []byte, kind Kind, method Method) Claim {
	t.Helper()
	c, ok := NewClaim(raw, kind, method)
	if !ok {
		t.Fatalf("no claim for %v, %v", kind, method)
	}

	return c
}

// TestClaim checks that each candidate has one journal for both ways to
// build its GCS, and another for its fuse filter.
func TestClaim(t *testing.T) {
	raw := sampleBlock()
	seen := map[string]string{}
	for kind := range numKinds {
		var filters [][]byte
		for method := range numMethods {
			c := honestClaim(t, raw, kind, method)
			journal, ok := c.Check()
			if !ok {
				t.Fatalf("rejected %v, %v", kind, method)
			}
			hash := doubleSHA256(raw[:HeaderSize])
			if string(journal[:8]) != journalTag ||
				journal[8] != byte(kind) || journal[9] != byte(method) ||
				!bytes.Equal(journal[10:42], hash[:]) {

				t.Fatalf("bad journal %x", journal)
			}
			name := fmt.Sprintf("%v, %v", kind, method)
			if other, ok := seen[string(journal[:])]; ok {
				t.Errorf("%s has the journal of %s", name, other)
			}
			seen[string(journal[:])] = name
			filters = append(filters, bytes.Clone(journal[42:]))
		}
		if !bytes.Equal(filters[Sort], filters[SortHint]) {
			t.Errorf("%v: the hint changes the filter", kind)
		}
		if bytes.Equal(filters[Sort], filters[FuseTable]) {
			t.Errorf("%v: the fuse filter has the GCS's hash", kind)
		}
	}
}

// TestClaimRejects checks inputs that a guest has to refuse.
func TestClaimRejects(t *testing.T) {
	raw := sampleBlock()
	for kind := range numKinds {
		for method := range numMethods {
			for name, change := range BadClaims(method) {
				c := honestClaim(t, raw, kind, method)
				change(&c)
				if _, ok := c.Check(); ok {
					t.Errorf("%v, %v: accepted %s", kind, method, name)
				}
			}
		}
	}
	for _, c := range []Claim{
		{Kind: numKinds}, {Kind: -1}, {Method: numMethods},
	} {
		c.Block = raw
		if _, ok := c.Check(); ok {
			t.Errorf("accepted kind %d, method %d", c.Kind, c.Method)
		}
	}
	if _, ok := NewClaim(raw[1:], CreatedOnly, Sort); ok {
		t.Error("made a claim about a bad block")
	}
	if _, ok := NewClaim(raw, CreatedOnly, numMethods); ok {
		t.Error("made a claim with an unknown method")
	}
}

// TestInput checks the encoding for a claim with every part.
func TestInput(t *testing.T) {
	c := Claim{
		Kind: OutsideTxids, Method: FuseTable, Block: []byte("block"),
		Fuse: Fuse{
			Counter: 9, N: 258, Table: []byte("tab"),
			Positions: []uint32{1, 515},
		},
	}
	want := "\x03\x00\x00\x00\x02\x00\x00\x00\x05\x00\x00\x00" +
		"\x02\x00\x00\x00\x03\x00\x00\x00\x02\x01\x00\x00" +
		"\x09\x00\x00\x00" + "block" +
		"\x01\x00\x00\x00\x03\x02\x00\x00" + "tab"
	if got := string(c.Input()); got != want {
		t.Fatalf("got %q", got)
	}
}

// TestPhases checks that each method reports its phases once, in order.
func TestPhases(t *testing.T) {
	defer func() { PhaseEnd = nil }()
	start := []Phase{PhaseParse, PhaseTxids, PhaseMerkle, PhaseElements}
	for method, rest := range map[Method][]Phase{
		Sort:      {PhaseSipHash, PhaseOrder, PhaseFilter},
		SortHint:  {PhaseGroup, PhaseSipHash, PhaseOrder, PhaseFilter},
		FuseTable: {PhaseGroup, PhaseSipHash, PhaseOrder, PhaseFilter},
	} {
		c := honestClaim(t, sampleBlock(), Outpoints, method)
		var got []Phase
		PhaseEnd = func(p Phase) { got = append(got, p) }
		if _, ok := c.Check(); !ok {
			t.Fatal("rejected a valid claim")
		}
		PhaseEnd = nil
		if want := slices.Concat(start, rest); !slices.Equal(got, want) {
			t.Errorf("%v: phases %v, not %v", method, got, want)
		}
	}
}

// TestNames checks the names that the receipts use.
func TestNames(t *testing.T) {
	var got []string
	for kind := Kind(0); kind <= numKinds; kind++ {
		got = append(got, kind.String())
	}
	for method := Method(0); method <= numMethods; method++ {
		got = append(got, method.String())
	}
	want := "[created A B C unknown sort sort hint fuse unknown]"
	if fmt.Sprint(got) != want {
		t.Fatalf("got %v", got)
	}
}

// TestCompactSize checks each length against the reader's rules.
func TestCompactSize(t *testing.T) {
	for n, size := range map[uint64]int{
		0: 1, 0xfc: 1, 0xfd: 3, 0xffff: 3, 1 << 16: 5, 1<<32 - 1: 5, 1 << 32: 9,
	} {
		if got := appendCompactSize(nil, n); len(got) != size {
			t.Errorf("%d takes %d bytes", n, len(got))
		}
		if n > 1<<17 {
			continue
		}
		r := reader{rest: append(appendCompactSize(nil, n), make([]byte, n)...)}
		if got := r.size(); r.failed || uint64(got) != n {
			t.Errorf("read %d as %d", n, got)
		}
	}
}
