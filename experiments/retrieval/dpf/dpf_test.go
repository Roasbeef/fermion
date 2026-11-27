package dpf

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/roasbeef/fermion/pir/xor"
)

// TestSelectorsDifferOnlyAtIndex checks every index of several table sizes,
// including sizes around the 128-bit leaf boundary.
func TestSelectorsDifferOnlyAtIndex(t *testing.T) {
	for _, rows := range []uint32{1, 2, 7, 8, 127, 128, 129, 255, 1000} {
		for index := range rows {
			keys, err := Gen(rand.Reader, rows, index)
			if err != nil {
				t.Fatal(err)
			}
			a, err := keys[0].Selector()
			if err != nil {
				t.Fatal(err)
			}
			b, err := keys[1].Selector()
			if err != nil {
				t.Fatal(err)
			}
			if len(a) != int((rows+7)/8) || len(a) != len(b) {
				t.Fatalf("rows %d: selector sizes %d, %d",
					rows, len(a), len(b))
			}
			for i := range a {
				want := byte(0)
				if uint32(i) == index/8 {
					want = 1 << (index % 8)
				}
				if a[i]^b[i] != want {
					t.Fatalf("rows %d index %d byte %d",
						rows, index, i)
				}
			}
		}
	}
}

// TestLargeDomain spot-checks a table that exercises many tree levels.
func TestLargeDomain(t *testing.T) {
	const rows = 1<<22 + 12345
	for _, index := range []uint32{0, 1, 127, 128, 1 << 21, rows - 1} {
		keys, err := Gen(rand.Reader, rows, index)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := keys[0].Selector()
		b, _ := keys[1].Selector()
		ones := 0
		for i := range a {
			if d := a[i] ^ b[i]; d != 0 {
				if uint32(i) != index/8 || d != 1<<(index%8) {
					t.Fatalf("index %d: stray bit", index)
				}
				ones++
			}
		}
		if ones != 1 {
			t.Fatalf("index %d: %d differing bytes", index, ones)
		}
	}
}

// TestKeyEncoding round-trips keys and rejects malformed ones.
func TestKeyEncoding(t *testing.T) {
	const rows = 5000
	keys, err := Gen(rand.Reader, rows, 4242)
	if err != nil {
		t.Fatal(err)
	}
	size, err := KeySize(rows)
	if err != nil {
		t.Fatal(err)
	}

	// Six levels cover the 40 leaves of 128 bits.
	if want := 4 + 1 + 16 + 6*17 + 16; size != want {
		t.Fatalf("key size %d, want %d", size, want)
	}
	for _, key := range keys {
		raw, err := key.MarshalBinary()
		if err != nil || len(raw) != size {
			t.Fatalf("marshal: %v, %d bytes", err, len(raw))
		}
		var parsed Key
		if err := parsed.UnmarshalBinary(raw); err != nil {
			t.Fatal(err)
		}
		want, _ := key.Selector()
		got, _ := parsed.Selector()
		if !bytes.Equal(want, got) {
			t.Fatal("selector changed across encoding")
		}

		for _, bad := range [][]byte{
			nil, raw[:len(raw)-1], append(bytes.Clone(raw), 0),
		} {
			if err := parsed.UnmarshalBinary(bad); !errors.Is(
				err, ErrKey,
			) {
				t.Fatalf("accepted %d bytes", len(bad))
			}
		}
		flipped := bytes.Clone(raw)
		flipped[4] = 2
		if err := parsed.UnmarshalBinary(flipped); !errors.Is(
			err, ErrKey,
		) {
			t.Fatal("accepted party 2")
		}
		flipped = bytes.Clone(raw)
		binary.BigEndian.PutUint32(flipped, 0)
		if err := parsed.UnmarshalBinary(flipped); !errors.Is(
			err, ErrKey,
		) {
			t.Fatal("accepted zero rows")
		}
	}
}

// TestBounds rejects out-of-range requests.
func TestBounds(t *testing.T) {
	if _, err := Gen(rand.Reader, 0, 0); !errors.Is(err, ErrRows) {
		t.Fatal("accepted zero rows")
	}
	if _, err := Gen(rand.Reader, MaxRows+1, 0); !errors.Is(err, ErrRows) {
		t.Fatal("accepted oversized table")
	}
	if _, err := Gen(rand.Reader, 10, 10); !errors.Is(err, ErrIndex) {
		t.Fatal("accepted out-of-range index")
	}
	if _, err := KeySize(0); !errors.Is(err, ErrRows) {
		t.Fatal("sized zero rows")
	}
}

// TestSelectorLooksBalanced is a coarse check that one key's selector does
// not single out the target. It is not a proof of pseudorandomness.
func TestSelectorLooksBalanced(t *testing.T) {
	const rows = 1 << 16
	keys, err := Gen(rand.Reader, rows, 31337)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		sel, _ := key.Selector()
		ones := 0
		for _, b := range sel {
			for ; b != 0; b &= b - 1 {
				ones++
			}
		}

		// Sixteen standard deviations around half of 65,536 bits.
		if ones < rows/2-2048 || ones > rows/2+2048 {
			t.Fatalf("selector weight %d of %d", ones, rows)
		}
	}
}

// TestReferenceReplicaAcceptsSelectors recovers a row from the repository's
// XOR reference using DPF-expanded selectors in place of full-length masks.
func TestReferenceReplicaAcceptsSelectors(t *testing.T) {
	domain := xor.Domain{
		SnapshotID: sha256.Sum256([]byte("dpf test snapshot")),
		TableID:    sha256.Sum256([]byte("dpf test table")),
		Shape:      xor.Shape{RowCount: 777, RowSize: 96},
	}
	image := make([]byte, 777*96)
	if _, err := rand.Read(image); err != nil {
		t.Fatal(err)
	}
	db, err := xor.NewDatabase(domain, image)
	if err != nil {
		t.Fatal(err)
	}

	const target = 555
	keys, err := Gen(rand.Reader, domain.Shape.RowCount, target)
	if err != nil {
		t.Fatal(err)
	}
	var shares [2][]byte
	for i, key := range keys {
		selector, err := key.Selector()
		if err != nil {
			t.Fatal(err)
		}
		answer, err := db.Answer(xor.Query{
			Domain: domain, Selector: selector,
		})
		if err != nil {
			t.Fatal(err)
		}
		shares[i] = answer.Data
	}
	for i := range shares[0] {
		shares[0][i] ^= shares[1][i]
	}
	if !bytes.Equal(shares[0], image[target*96:(target+1)*96]) {
		t.Fatal("reconstructed row differs")
	}
}

func BenchmarkSelector(b *testing.B) {
	for _, logRows := range []int{20, 24, 27} {
		rows := uint32(1) << logRows
		keys, err := Gen(rand.Reader, rows, rows/3)
		if err != nil {
			b.Fatal(err)
		}
		b.Run("rows=2^"+string(rune('0'+logRows/10))+
			string(rune('0'+logRows%10)), func(b *testing.B) {

			b.SetBytes(int64(rows / 8))
			for b.Loop() {
				if _, err := keys[0].Selector(); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/
				float64(b.N)/float64(rows), "ns/row")
		})
	}
}
