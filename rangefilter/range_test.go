package rangefilter

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"testing"
)

const testNetwork = 0x0709110b

func projection() []Block {
	return []Block{
		{
			Height:           42,
			Hash:             [32]byte{0x11},
			Outputs:          [][]byte{nil, {0x51}, {0x6a, 0x51}, {0x52}},
			SpentPrevOutputs: [][]byte{nil, {0x53}, {0x51}},
		},
		{
			Height:           43,
			Hash:             [32]byte{0x22},
			PrevHash:         [32]byte{0x11},
			Outputs:          [][]byte{{0x52}, {0x53}},
			SpentPrevOutputs: [][]byte{{0x54}, {0x52}},
		},
	}
}

func TestRangeVector(t *testing.T) {
	// Independent SipHash and Golomb-Rice encoding of scripts 51..54,
	// with the fixed network and interval from projection.
	const want = "010b1109072a0000002b000000" +
		"1100000000000000000000000000000000000000000000000000000000000000" +
		"2200000000000000000000000000000000000000000000000000000000000000" +
		"0c0000000452fcad4e0309a5ec1a12c0" +
		"88524efb2eb37730ac888925e82fccaecf35de8276b55f2b24d43bb4bae82a56"
	source := projection()
	object, err := Build(testNetwork, source)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(object) != want {
		t.Fatalf("object = %x, want %s", object, want)
	}
	verified, err := Verify(object, testNetwork, source)
	if err != nil {
		t.Fatal(err)
	}
	descriptor, ok := verified.Descriptor()
	if !ok || descriptor != (Descriptor{
		Network: testNetwork, FirstHeight: 42, LastHeight: 43,
		FirstHash: [32]byte{0x11}, LastHash: [32]byte{0x22},
	}) {
		t.Fatalf("unexpected verified descriptor: %+v, ok = %v", descriptor, ok)
	}
	commitment, ok := verified.Commitment()
	if !ok || !bytes.Equal(commitment[:], object[len(object)-32:]) {
		t.Fatalf("unexpected verified commitment: %x, ok = %v", commitment, ok)
	}

	// The result owns its filter and is independent of subsequent writes
	// to the supplied object and source scripts.
	clear(object)
	for _, script := range source[0].Outputs {
		clear(script)
	}
	for _, script := range [][]byte{{0x51}, {0x52}, {0x53}, {0x54}} {
		match, err := verified.MatchAny([][]byte{script})
		if err != nil || !match {
			t.Fatalf("included script %x has match=%v, err=%v", script, match, err)
		}
	}
	match, err := verified.MatchAny([][]byte{nil, {0x6a, 0x51}, {0x55}})
	if err != nil || match {
		t.Fatalf("excluded scripts have match=%v, err=%v", match, err)
	}
}

func TestRangeCanonicalUnion(t *testing.T) {
	first := projection()
	second := projection()
	// The same set, presented in a different order with extra duplicates.
	second[0].Outputs = [][]byte{{0x52}, {0x51}, {0x51}, {0x6a, 0x55}}
	second[0].SpentPrevOutputs = [][]byte{{0x53}, {0x53}, nil}
	second[1].Outputs = nil
	second[1].SpentPrevOutputs = [][]byte{{0x54}}
	left, err := Build(testNetwork, first)
	if err != nil {
		t.Fatal(err)
	}
	right, err := Build(testNetwork, second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(left, right) {
		t.Fatalf("equivalent script sets produced different objects")
	}
	if _, err := Verify(left, testNetwork, second); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRejectsWrongUnionAndInterval(t *testing.T) {
	source := projection()
	object, err := Build(testNetwork, source)
	if err != nil {
		t.Fatal(err)
	}
	wrongScripts := projection()
	wrongScripts[1].SpentPrevOutputs = nil
	wrongHeight := projection()
	wrongHeight[0].Height++
	wrongHeight[1].Height++
	wrongBranch := projection()
	wrongBranch[0].Hash[0]++
	wrongBranch[1].PrevHash = wrongBranch[0].Hash
	wrongBranch[1].Hash[0]++

	for _, test := range []struct {
		name       string
		projection []Block
		network    uint32
	}{
		{"omitted spend", wrongScripts, testNetwork},
		{"shifted heights", wrongHeight, testNetwork},
		{"different branch", wrongBranch, testNetwork},
		{"different network", source, testNetwork + 1},
		{"subset of blocks", source[1:], testNetwork},
	} {
		t.Run(test.name, func(t *testing.T) {
			verified, err := Verify(object, test.network, test.projection)
			if !errors.Is(err, ErrMismatch) {
				t.Fatalf("Verify error = %v, want ErrMismatch", err)
			}
			assertUnavailable(t, verified)
		})
	}

	// A sender can commit arbitrary GCS bytes. Recomputing the checksum
	// after altering the GCS still fails the independently rebuilt union.
	forged := bytes.Clone(object)
	forged[headerSize+1] ^= 0x01
	end := len(forged) - 32
	checksum := digest(commitmentDomain, forged[:end])
	copy(forged[end:], checksum[:])
	verified, err := Verify(forged, testNetwork, source)
	if !errors.Is(err, ErrMismatch) {
		t.Fatalf("Verify forged GCS error = %v, want ErrMismatch", err)
	}
	assertUnavailable(t, verified)
}

func TestRejectMalformedObjects(t *testing.T) {
	source := projection()
	object, err := Build(testNetwork, source)
	if err != nil {
		t.Fatal(err)
	}
	wrongVersion := bytes.Clone(object)
	wrongVersion[0]++
	wrongLength := bytes.Clone(object)
	binary.LittleEndian.PutUint32(wrongLength[descriptorSize:headerSize], math.MaxUint32)
	wrongCommitment := bytes.Clone(object)
	wrongCommitment[len(wrongCommitment)-1]++
	for name, data := range map[string][]byte{
		"missing":    nil,
		"short":      object[:1],
		"truncated":  object[:len(object)-1],
		"trailing":   append(bytes.Clone(object), 0),
		"version":    wrongVersion,
		"length":     wrongLength,
		"commitment": wrongCommitment,
		"size limit": make([]byte, MaxObjectSize+1),
	} {
		t.Run(name, func(t *testing.T) {
			verified, err := Verify(data, testNetwork, source)
			if !errors.Is(err, ErrObject) {
				t.Fatalf("Verify error = %v, want ErrObject", err)
			}
			assertUnavailable(t, verified)
		})
	}
}

func TestRangeProjectionLimits(t *testing.T) {
	wrongParent := projection()
	wrongParent[1].PrevHash[0]++
	skippedHeight := projection()
	skippedHeight[1].Height++
	wrappedHeight := projection()
	wrappedHeight[0].Height, wrappedHeight[1].Height = math.MaxUint32, 0
	tooManyUnique := make([][]byte, MaxElements+1)
	for i := range tooManyUnique {
		tooManyUnique[i] = binary.LittleEndian.AppendUint32(nil, uint32(i))
	}

	for name, source := range map[string][]Block{
		"missing":      nil,
		"too many":     make([]Block, MaxBlocks+1),
		"wrong parent": wrongParent,
		"height gap":   skippedHeight,
		"wraparound":   wrappedHeight,
		"script count": {{Outputs: make([][]byte, MaxProjectionScripts+1)}},
		"script size":  {{Outputs: [][]byte{make([]byte, MaxProjectionBytes+1)}}},
		"unique count": {{SpentPrevOutputs: tooManyUnique}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Build(testNetwork, source); !errors.Is(err, ErrProjection) {
				t.Fatalf("Build error = %v, want ErrProjection", err)
			}
		})
	}
}

func TestVerifiedEmptyRange(t *testing.T) {
	assertUnavailable(t, VerifiedRange{})
	source := make([]Block, MaxBlocks)
	for i := range source {
		source[i].Height = math.MaxUint32 - MaxBlocks + 1 + uint32(i)
		source[i].Hash[0] = byte(i + 1)
		if i > 0 {
			source[i].PrevHash = source[i-1].Hash
		}
	}
	object, err := Build(testNetwork, source)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(object, testNetwork, source)
	if err != nil {
		t.Fatal(err)
	}
	match, err := verified.MatchAny([][]byte{{0x51}})
	if err != nil || match {
		t.Fatalf("verified empty range has match=%v, err=%v", match, err)
	}
}

func assertUnavailable(t *testing.T, filter VerifiedRange) {
	t.Helper()
	if match, err := filter.MatchAny([][]byte{{0x51}}); !match || !errors.Is(err, ErrUnverified) {
		t.Fatalf("unverified filter returned match=%v, err=%v", match, err)
	}
	if _, ok := filter.Descriptor(); ok {
		t.Fatal("unverified filter returned a descriptor")
	}
	if _, ok := filter.Commitment(); ok {
		t.Fatal("unverified filter returned a commitment")
	}
}
