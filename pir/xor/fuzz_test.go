package xor

import (
	"bytes"
	"errors"
	"testing"
)

// FuzzAnswer checks the selector grammar and compares valid responses with
// a row-by-row oracle that selects rows explicitly.
func FuzzAnswer(f *testing.F) {
	f.Add(uint8(0), uint8(0), []byte{}, []byte{0})
	f.Add(uint8(6), uint8(2), []byte{0x53, 0x11}, []byte{0x80})
	f.Add(uint8(7), uint8(4), []byte{0xfe}, []byte{0xff})
	f.Add(uint8(8), uint8(3), []byte{0x12}, []byte{0x10, 0x01})
	f.Add(uint8(63), uint8(31), []byte{}, make([]byte, 8))

	f.Fuzz(func(t *testing.T, rowInput, sizeInput uint8, fill, selector []byte) {
		rows := 1 + uint32(rowInput%64)
		width := 1 + uint32(sizeInput%32)
		domain := testDomain(rows, width)
		image := testImage(domain)
		if len(fill) > 0 {
			for i := range image {
				image[i] ^= fill[i%len(fill)]
			}
		}
		database := testDatabase(t, domain, image)
		query := Query{Domain: domain, Token: [16]byte{7}, Selector: selector}
		answer, err := database.Answer(query)

		valid := len(selector) == int((rows+7)/8)
		if valid {
			for bit := rows; bit < uint32(len(selector)*8); bit++ {
				if selector[bit/8]&(1<<(bit%8)) != 0 {
					valid = false
				}
			}
		}
		if !valid {
			if !errors.Is(err, ErrSelector) || answer.Data != nil {
				t.Fatalf("malformed selector got (%+v, %v)",
					answer, err)
			}
			return
		}

		if err != nil {
			t.Fatal(err)
		}
		if answer.Token != query.Token || answer.Domain != domain {
			t.Fatalf("answer lost request binding: %+v", answer)
		}
		want := make([]byte, width)
		for row := uint32(0); row < rows; row++ {
			if selector[row/8]&(1<<(row%8)) == 0 {
				continue
			}
			start := row * width
			for i := range want {
				want[i] ^= image[int(start)+i]
			}
		}
		if !bytes.Equal(answer.Data, want) {
			t.Fatalf("answer %x, want %x", answer.Data, want)
		}
	})
}
