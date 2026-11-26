package progressive

import (
	"bytes"
	"testing"
)

func FuzzSplit(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0})
	f.Add([]byte{1, 0x9d, 0xfc, 0xa8})
	f.Add([]byte{0xfd, 1, 0, 0x9d, 0xfc, 0xa8})
	f.Add([]byte{3, 0x12, 0x34, 0x50, 0, 0, 0, 0xca, 0x80})

	f.Fuzz(func(t *testing.T, data []byte) {
		count, stages, err := Split(data)
		if err != nil {
			return
		}

		got, err := Reconstruct(count, stages)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("accepted basic filter failed round trip: %v", err)
		}
	})
}

func FuzzReconstruct(f *testing.F) {
	f.Add(uint32(0), []byte{}, []byte{}, []byte{}, []byte{})
	f.Add(uint32(3), []byte{0x12, 0, 0}, []byte{0x33, 0xf0},
		[]byte{0x44, 0xe0}, []byte{0x55, 0xd0})
	f.Add(uint32(1), []byte{0x9f, 0x81}, []byte{0xa0},
		[]byte{0x20}, []byte{0x20})
	f.Add(uint32(MaxElements+1), []byte{0}, []byte{0}, []byte{0}, []byte{0})

	f.Fuzz(func(t *testing.T, count uint32, s0, s1, s2, s3 []byte) {
		stages := [StageCount][]byte{s0, s1, s2, s3}
		basic, err := Reconstruct(count, stages)
		if err != nil {
			return
		}

		gotCount, got, err := Split(basic)
		if err != nil || gotCount != count {
			t.Fatalf("reconstructed basic filter failed round trip: %v", err)
		}
		for i := range stages {
			if !bytes.Equal(got[i], stages[i]) {
				t.Fatalf("accepted stage %d was not canonical", i)
			}
		}
	})
}
