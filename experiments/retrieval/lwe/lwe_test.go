package lwe

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

func setup(t testing.TB, records uint32, recordBytes int) (
	Params, *Server, *Client, []byte) {

	t.Helper()
	image := make([]byte, int(records)*recordBytes)
	if _, err := rand.Read(image); err != nil {
		t.Fatal(err)
	}
	params, err := NewParams(records, recordBytes, [32]byte{7})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(params, image)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(params, server.Hint())
	if err != nil {
		t.Fatal(err)
	}

	return params, server, client, image
}

// TestRecoverRecords reads records across several shapes, including a
// single record and widths that do not divide the plaintext size.
func TestRecoverRecords(t *testing.T) {
	for _, shape := range []struct {
		records     uint32
		recordBytes int
	}{
		{1, 1}, {5, 3}, {100, 33}, {1000, 64}, {4096, 256},
	} {
		p, server, client, image := setup(
			t, shape.records, shape.recordBytes,
		)
		step := max(shape.records/40, 1)
		for record := uint32(0); record < shape.records; record += step {
			query, pending, err := client.Query(record)
			if err != nil {
				t.Fatal(err)
			}
			if len(query) != p.QueryBytes() {
				t.Fatalf("query is %d bytes", len(query))
			}
			answer, err := server.Answer(query)
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.Recover(pending, answer)
			if err != nil {
				t.Fatal(err)
			}
			want := image[int(record)*shape.recordBytes:]
			if !bytes.Equal(got, want[:shape.recordBytes]) {
				t.Fatalf("%+v: record %d differs", shape, record)
			}
		}
	}
}

// TestRepeatedQueriesDecode exercises the error margin on one shape with
// many fresh secrets.
func TestRepeatedQueriesDecode(t *testing.T) {
	_, server, client, image := setup(t, 2048, 128)
	for i := range 200 {
		record := uint32(i*37) % 2048
		query, pending, err := client.Query(record)
		if err != nil {
			t.Fatal(err)
		}
		answer, _ := server.Answer(query)
		got, _ := client.Recover(pending, answer)
		if !bytes.Equal(got, image[int(record)*128:][:128]) {
			t.Fatalf("query %d decoded incorrectly", i)
		}
	}
}

// TestParams checks the published bounds and the reported sizes.
func TestParams(t *testing.T) {
	p, err := NewParams(1<<22, 256, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Columns > MaxColumns || plainBits(p.Columns) < p.PlainBits {
		t.Fatalf("parameters do not decode: %+v", p)
	}
	if p.PerColumn*p.Columns < int(p.Records) {
		t.Fatalf("layout too small: %+v", p)
	}
	if p.HintBytes() != uint64(p.Rows)*1024*4 ||
		p.QueryBytes() != p.Columns*4 || p.AnswerBytes() != p.Rows*4 {

		t.Fatalf("sizes disagree with the layout: %+v", p)
	}

	// At most 2^15 columns leave room for nine plaintext bits.
	if got := plainBits(1 << 15); got != 9 {
		t.Fatalf("plainBits(2^15) = %d", got)
	}
	if _, err := NewParams(0, 8, [32]byte{}); !errors.Is(err, ErrShape) {
		t.Fatal("accepted an empty table")
	}
}

// TestRejectsBadSizes checks message validation.
func TestRejectsBadSizes(t *testing.T) {
	p, server, client, _ := setup(t, 64, 16)
	if _, err := server.Answer(make([]byte, 3)); !errors.Is(err, ErrSize) {
		t.Fatal("accepted a short query")
	}
	if _, _, err := client.Query(64); !errors.Is(err, ErrIndex) {
		t.Fatal("accepted an out-of-range record")
	}
	_, pending, _ := client.Query(1)
	if _, err := client.Recover(pending, nil); !errors.Is(err, ErrSize) {
		t.Fatal("accepted a short answer")
	}
	if _, err := NewClient(p, make([]byte, 5)); !errors.Is(err, ErrSize) {
		t.Fatal("accepted a short hint")
	}
}

func BenchmarkAnswer(b *testing.B) {
	const records, recordBytes = 1 << 16, 256
	_, server, client, _ := setup(b, records, recordBytes)
	query, _, err := client.Query(4242)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(records * recordBytes)
	for b.Loop() {
		if _, err := server.Answer(query); err != nil {
			b.Fatal(err)
		}
	}
}
