package xor

import (
	"bytes"
	"testing"
)

// TestSelectorVector fixes the low-bit-first packing across a byte boundary.
// The first selector includes rows 0, 2, 6, 7, and 8. The second also
// includes row 9, so the combined answer contains only that row.
func TestSelectorVector(t *testing.T) {
	t.Parallel()

	domain := testDomain(10, 3)
	image := []byte{
		0x03, 0x11, 0x20,
		0x12, 0x22, 0x33,
		0x24, 0x42, 0x55,
		0x38, 0x55, 0x99,
		0x4f, 0x60, 0xaa,
		0x5a, 0x71, 0xbb,
		0x67, 0x83, 0xcc,
		0x78, 0x94, 0xdd,
		0x89, 0xa5, 0xee,
		0x99, 0xb6, 0xff,
	}
	replicas := [2]*Database{
		testDatabase(t, domain, image),
		testDatabase(t, domain, image),
	}

	selectors := shareSelectors([]byte{0xc5, 0xfd}, 10, 9)
	wantSelectors := [2][]byte{{0xc5, 0x01}, {0xc5, 0x03}}
	wantAnswers := [2][]byte{{0xb1, 0xe1, 0x8a}, {0x28, 0x57, 0x75}}
	tokens := [2][16]byte{{2}, {3}}
	var answers [2]Answer
	for i := range selectors {
		if !bytes.Equal(selectors[i], wantSelectors[i]) {
			t.Fatalf("selector %d is %x, want %x", i, selectors[i],
				wantSelectors[i])
		}

		answer, err := replicas[i].Answer(Query{
			Domain:   domain,
			Token:    tokens[i],
			Selector: selectors[i],
		})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(answer.Data, wantAnswers[i]) {
			t.Fatalf("answer %d is %x, want %x", i, answer.Data,
				wantAnswers[i])
		}
		answers[i] = answer
	}

	request := Request{domain: domain, tokens: tokens}
	got, err := request.Combine(answers)
	want := []byte{0x99, 0xb6, 0xff}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("combined row got (%x, %v), want %x", got, err, want)
	}
}
