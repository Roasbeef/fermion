package twoserver

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"

	"github.com/roasbeef/fermion/experiments/retrieval/dpf"
)

func randomTable(t testing.TB, rows, rowSize int) (*Table, []byte) {
	t.Helper()
	data := make([]byte, rows*rowSize)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	table, err := NewTable(rowSize, data)
	if err != nil {
		t.Fatal(err)
	}

	return table, data
}

func read(t testing.TB, table *Table, index uint32) ([]byte, error) {
	t.Helper()
	keys, err := dpf.Gen(rand.Reader, table.Rows(), index)
	if err != nil {
		t.Fatal(err)
	}
	var shares [2]Share
	for i, key := range keys {
		selector, err := key.Selector()
		if err != nil {
			t.Fatal(err)
		}
		if shares[i], err = table.Answer(selector); err != nil {
			t.Fatal(err)
		}
	}

	return Open(table.Root(), index, shares[0], shares[1])
}

// TestReadEveryRow recovers and authenticates every row of several shapes,
// including a single row and row counts that are not powers of two.
func TestReadEveryRow(t *testing.T) {
	for _, shape := range [][2]int{
		{1, 32}, {2, 7}, {3, 64}, {17, 100}, {128, 16}, {300, 48},
	} {
		table, data := randomTable(t, shape[0], shape[1])
		for index := range table.Rows() {
			row, err := read(t, table, index)
			if err != nil {
				t.Fatalf("%v index %d: %v", shape, index, err)
			}
			want := data[int(index)*shape[1]:][:shape[1]]
			if !bytes.Equal(row, want) {
				t.Fatalf("%v index %d: wrong row", shape, index)
			}
		}
	}
}

// TestRejectsTampering flips each part of a share and substitutes a
// different index or root.
func TestRejectsTampering(t *testing.T) {
	table, _ := randomTable(t, 1000, 40)
	const index = 613
	keys, err := dpf.Gen(rand.Reader, table.Rows(), index)
	if err != nil {
		t.Fatal(err)
	}
	var shares [2]Share
	for i, key := range keys {
		selector, _ := key.Selector()
		if shares[i], err = table.Answer(selector); err != nil {
			t.Fatal(err)
		}
	}
	root := table.Root()
	if _, err := Open(root, index, shares[0], shares[1]); err != nil {
		t.Fatal(err)
	}

	bad := shares[0]
	bad.Row = bytes.Clone(bad.Row)
	bad.Row[3] ^= 1
	if _, err := Open(root, index, bad, shares[1]); !errors.Is(
		err, ErrProof,
	) {
		t.Fatal("accepted a modified row")
	}
	for depth := range shares[0].Siblings {
		bad = shares[0]
		bad.Siblings = append([]Hash(nil), shares[0].Siblings...)
		bad.Siblings[depth][0] ^= 1
		if _, err := Open(root, index, bad, shares[1]); !errors.Is(
			err, ErrProof,
		) {
			t.Fatalf("accepted a modified sibling at %d", depth)
		}
	}
	if _, err := Open(root, index^1, shares[0], shares[1]); !errors.Is(
		err, ErrProof,
	) {
		t.Fatal("accepted the row at a different index")
	}
	if _, err := Open(root, 1<<20, shares[0], shares[1]); !errors.Is(
		err, ErrProof,
	) {
		t.Fatal("accepted an index beyond the tree")
	}
	other := root
	other[0] ^= 1
	if _, err := Open(other, index, shares[0], shares[1]); !errors.Is(
		err, ErrProof,
	) {
		t.Fatal("accepted a different root")
	}
	short := shares[1]
	short.Siblings = short.Siblings[1:]
	if _, err := Open(root, index, shares[0], short); !errors.Is(
		err, ErrShare,
	) {
		t.Fatal("accepted mismatched shares")
	}
}

// TestSelectorValidation rejects wrong lengths and stray high bits.
func TestSelectorValidation(t *testing.T) {
	table, _ := randomTable(t, 13, 8)
	for _, selector := range [][]byte{
		nil, {0}, {0, 0, 0}, {0, 0x20},
	} {
		if _, err := table.Answer(selector); !errors.Is(
			err, ErrSelector,
		) {
			t.Fatalf("accepted selector %x", selector)
		}
	}
	if _, err := NewTable(8, make([]byte, 9)); !errors.Is(err, ErrShape) {
		t.Fatal("accepted a ragged image")
	}
	if _, err := NewTable(0, make([]byte, 8)); !errors.Is(err, ErrShape) {
		t.Fatal("accepted zero-size rows")
	}
}

// TestPathMatchesPrivateRead compares the clear path with a private read.
func TestPathMatchesPrivateRead(t *testing.T) {
	table, data := randomTable(t, 77, 24)
	for index := range table.Rows() {
		path, err := table.Path(index)
		if err != nil {
			t.Fatal(err)
		}
		row := data[int(index)*24:][:24]
		if err := Verify(table.Root(), index, row, path); err != nil {
			t.Fatalf("index %d: %v", index, err)
		}
		if err := Verify(table.Root(), index^1, row, path); !errors.Is(
			err, ErrProof,
		) {
			t.Fatalf("index %d verified at its neighbor", index)
		}
	}
	if _, err := table.Path(77); !errors.Is(err, ErrShape) {
		t.Fatal("returned a path beyond the table")
	}
}

// TestFold checks the selector fold against its definition.
func TestFold(t *testing.T) {
	selector := make([]byte, 37)
	if _, err := rand.Read(selector); err != nil {
		t.Fatal(err)
	}
	folded := fold(selector)
	for j := range len(selector) * 4 {
		a := selector[2*j/8] >> (2 * j % 8) & 1
		b := selector[(2*j+1)/8] >> ((2*j + 1) % 8) & 1
		if got := folded[j/8] >> (j % 8) & 1; got != a^b {
			t.Fatalf("bit %d", j)
		}
	}
}

func BenchmarkAnswer(b *testing.B) {
	const rows, rowSize = 1 << 20, 256
	table, _ := randomTable(b, rows, rowSize)
	keys, err := dpf.Gen(rand.Reader, rows, 12345)
	if err != nil {
		b.Fatal(err)
	}
	selector, _ := keys[0].Selector()
	b.SetBytes(int64(table.ScanBytes()))
	for b.Loop() {
		if _, err := table.Answer(selector); err != nil {
			b.Fatal(err)
		}
	}
}
