package progressive

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"pgregory.net/rapid"
)

func TestPublishedBasicFilters(t *testing.T) {
	// The filter, previous header and basic header fields of the BIP158
	// Appendix C vectors.
	// https://github.com/bitcoin/bips/blob/master/bip-0158/testnet-19.json
	vectors := []struct {
		height     int
		filter     string
		prevHeader string
		header     string
	}{
		{
			0, "019dfca8",
			"0000000000000000000000000000000000000000000000000000000000000000",
			"21584579b7eb08997773e5aeff3a7f932700042d0ed2a6129012b7d7ae81b750",
		},
		{
			2, "0174a170",
			"d7bdac13a59d745b1add0d2ce852f1a0442e8945fc1bf3848d3cbffd88c24fe1",
			"186afd11ef2b5e7e3504f2e8cbf8df28a1fd251fe53d60dff8b1467d1b386cf0",
		},
		{
			3, "016cf7a0",
			"186afd11ef2b5e7e3504f2e8cbf8df28a1fd251fe53d60dff8b1467d1b386cf0",
			"8d63aadf5ab7257cb6d2316a57b16f517bff1c6388f124ec4c04af1212729d2a",
		},
		{
			15007, "013c3710",
			"18b5c2b0146d2d09d24fb00ff5b52bd0742f36c9e65527abdb9de30c027a4748",
			"07384b01311867949e0c046607c66b7a766d338474bb67f66c8ae9dbd454b20e",
		},
		{
			49291, "0afbc2920af1b027f31f87b592276eb4c32094bb4d3697021b4c6380",
			"ed47705334f4643892ca46396eb3f4196a5e30880589e4009ef38eae895d4a13",
			"b6d98692cec5145f67585f3434ec3c2b3030182e1cb3ec58b855c5c164dfaaa3",
		},
		{
			180480, "0db414c859a07e8205876354a210a75042d0463404913d61a8e068e58a3ae2aa080026",
			"d34ef98386f413769502808d4bac5f20f8dfd5bffc9eedafaa71de0eb1f01489",
			"c582d51c0ca365e3fcf36c51cb646d7f83a67e867cb4743fd2128e3e022b700c",
		},
		{
			926485, "09027acea61b6cc3fb33f5d52f7d088a6b2f75d234e89ca800",
			"8f13b9a9c85611635b47906c3053ac53cfcec7211455d4cb0d63dc9acc13d472",
			"546c574a0472144bcaf9b6aeabf26372ad87c7af7d1ee0dbfae5e099abeae49c",
		},
		{
			987876, "010c0b40",
			"fe4d230dbb0f4fec9bed23a5283e08baf996e3f32b93f52c7de1f641ddfd04ad",
			"0965a544743bbfa36f254446e75630c09404b3d164a261892372977538928ed5",
		},
		{
			1263442, "0385acb4f0fe889ef0",
			"31d66d516a9eda7de865df29f6ef6cb8e4bf9309e5dac899968a9a62a5df61e3",
			"4e6d564c2a2452065c205dd7eb2791124e0c4e0dbb064c410c24968572589dec",
		},
		{
			1414221, "00",
			"5e5e12d90693c8e936f01847859404c67482439681928353ca1296982042864e",
			"021e8882ef5a0ed932edeebbecfeda1d7ce528ec7b3daa27641acf1189d7b5dc",
		},
	}
	for _, vector := range vectors {
		t.Run(fmt.Sprint(vector.height), func(t *testing.T) {
			data := decodeHex(t, vector.filter)
			filter, err := gcs.FromNBytes(builder.DefaultP, builder.DefaultM, data)
			if err != nil {
				t.Fatal(err)
			}
			prev, err := chainhash.NewHashFromStr(vector.prevHeader)
			if err != nil {
				t.Fatal(err)
			}
			header, err := builder.MakeHeaderForFilter(filter, *prev)
			if err != nil || header.String() != vector.header {
				t.Fatalf("BIP158 header = %s, err = %v, want %s",
					header, err, vector.header)
			}
			checkRoundTrip(t, filter)
		})
	}
}

func TestSplitStageVector(t *testing.T) {
	// The mapped values are 0x12345, 0x12345, and 0x12fed. The equal
	// values have a zero delta and occupy separate positions at each stage.
	basic := decodeHex(t, "03123450000000ca80")
	want := [StageCount][]byte{
		{0x12, 0, 0},
		{0x33, 0xf0},
		{0x44, 0xe0},
		{0x55, 0xd0},
	}
	count, stages, err := Split(basic)
	if err != nil || count != 3 {
		t.Fatalf("Split count = %d, err = %v, want count 3", count, err)
	}
	for i := range want {
		if !bytes.Equal(stages[i], want[i]) {
			t.Fatalf("stage %d = %x, want %x", i, stages[i], want[i])
		}
	}
	got, err := Reconstruct(count, want)
	if err != nil || !bytes.Equal(got, basic) {
		t.Fatalf("Reconstruct = %x, err = %v, want %x", got, err, basic)
	}
}

func TestReferenceEncoder(t *testing.T) {
	// Exercise an empty filter and both variable-width CompactSize
	// encodings available in this profile.
	random := rand.New(rand.NewPCG(1, 2))
	for _, count := range []int{0, 1, 252, 253, 65535, 65536} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var key [gcs.KeySize]byte
			for i := range key {
				key[i] = byte(random.Uint32())
			}
			items := make([][]byte, count)
			for i := range items {
				items[i] = binary.LittleEndian.AppendUint64(nil, uint64(i))
			}
			filter, err := gcs.BuildGCSFilter(
				builder.DefaultP, builder.DefaultM, key, items,
			)
			if err != nil {
				t.Fatal(err)
			}
			checkRoundTrip(t, filter)
		})
	}
}

func TestReferenceEncoderProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var key [gcs.KeySize]byte
		for i := range key {
			key[i] = rapid.Byte().Draw(t, fmt.Sprintf("key[%d]", i))
		}
		item := rapid.SliceOfN(rapid.Byte(), 0, 32)
		items := rapid.SliceOfN(item, 0, 100).Draw(t, "items")
		filter, err := gcs.BuildGCSFilter(
			builder.DefaultP, builder.DefaultM, key, items,
		)
		if err != nil {
			t.Fatal(err)
		}
		checkRoundTrip(t, filter)
	})
}

func checkRoundTrip(t interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}, filter *gcs.Filter) {
	t.Helper()
	original, err := filter.NBytes()
	if err != nil {
		t.Fatal(err)
	}
	wantHash, err := builder.GetFilterHash(filter)
	if err != nil {
		t.Fatal(err)
	}
	count, stages, err := Split(original)
	if err != nil || count != filter.N() {
		t.Fatalf("Split count = %d, err = %v, want count %d", count, err, filter.N())
	}
	var a Assembly
	for i, payload := range stages {
		if err := a.Add(Stage(i), count, payload); err != nil {
			t.Fatalf("add stage %d: %v", i, err)
		}
	}
	verified, err := a.Verify(wantHash)
	if err != nil || !bytes.Equal(verified.Bytes(), original) {
		t.Fatalf("Verify returned wrong bytes for N=%d: %v", count, err)
	}
}

func TestRejectInvalidBasicFilters(t *testing.T) {
	tests := map[string]string{
		"missing count":             "",
		"noncanonical CompactSize":  "fd01009dfca8",
		"truncated CompactSize":     "fe01",
		"count overflows uint32":    "ffffffffffffffffff",
		"count above limit":         "fea1860100",
		"nonempty body for N=0":     "0000",
		"truncated stream":          "019dfc",
		"mapped value out of range": "01bfa230",
		"nonzero bit padding":       "019dfca9",
		"trailing zero byte":        "019dfca800",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Split(decodeHex(t, input)); !errors.Is(err, ErrInvalidFilter) {
				t.Fatalf("Split error = %v, want ErrInvalidFilter", err)
			}
		})
	}
}

func TestInvalidStageDoesNotAdvanceAssembly(t *testing.T) {
	tests := []struct {
		name     string
		count    uint32
		prefix   []byte
		badStage Stage
		badCount uint32
		badData  []byte
	}{
		{name: "unknown stage", badStage: 4},
		{name: "out of order", badStage: Refine1},
		{name: "too many elements", badCount: MaxElements + 1},
		{name: "stage too large", badData: make([]byte, MaxStageSize+1)},
		{name: "nonempty stage for N=0", badData: []byte{0}},
		{name: "missing prefix", badCount: 1},
		{name: "prefix unary out of range", badCount: 1, badData: []byte{0xc0, 0}},
		{name: "prefix remainder out of range", badCount: 1, badData: []byte{0xa0, 0}},
		{name: "prefix nonzero padding", badCount: 1, badData: []byte{0x9f, 0x81}},
		{name: "prefix extra padding", badCount: 1, badData: []byte{0, 0}},
		{
			name: "duplicate stage", count: 1, prefix: []byte{0},
			badStage: Prefix, badCount: 1, badData: []byte{0},
		},
		{
			name: "count changed", count: 1, prefix: []byte{0},
			badStage: Refine1, badCount: 2, badData: []byte{0},
		},
		{
			name: "refinement truncated", count: 1, prefix: []byte{0},
			badStage: Refine1, badCount: 1,
		},
		{
			name: "refinement too long", count: 1, prefix: []byte{0},
			badStage: Refine1, badCount: 1, badData: []byte{0, 0},
		},
		{
			name: "refinement nonzero padding", count: 1, prefix: []byte{0},
			badStage: Refine1, badCount: 1, badData: []byte{1},
		},
		{
			name: "refinement out of range", count: 1, prefix: []byte{0x9f, 0x80},
			badStage: Refine1, badCount: 1, badData: []byte{0xf0},
		},
		{
			name: "refinement out of order", count: 2, prefix: []byte{0, 0},
			badStage: Refine1, badCount: 2, badData: []byte{0x10},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var a Assembly
			if test.prefix != nil {
				if err := a.Add(Prefix, test.count, test.prefix); err != nil {
					t.Fatal(err)
				}
			}
			before := a
			if err := a.Add(test.badStage, test.badCount, test.badData); !errors.Is(err, ErrInvalidStage) {
				t.Fatalf("Add error = %v, want ErrInvalidStage", err)
			}
			if a.next != before.next || a.count != before.count {
				t.Fatal("invalid stage changed assembly position")
			}
			if verified, err := a.Verify([32]byte{}); !errors.Is(err, ErrIncomplete) || verified.Bytes() != nil {
				t.Fatalf("Verify incomplete = %x, err = %v", verified.Bytes(), err)
			}
		})
	}
}

func TestVerifyAndOwnership(t *testing.T) {
	basic := decodeHex(t, "019dfca8")
	hash := chainhash.DoubleHashH(basic)
	count, stages, err := Split(basic)
	if err != nil {
		t.Fatal(err)
	}
	var a Assembly
	for i, data := range stages {
		if err := a.Add(Stage(i), count, data); err != nil {
			t.Fatal(err)
		}
		clear(data)
	}
	unrelated := hash
	unrelated[0] ^= 1
	if verified, err := a.Verify(unrelated); !errors.Is(err, ErrHashMismatch) || verified.Bytes() != nil {
		t.Fatalf("Verify bad hash = %x, err = %v", verified.Bytes(), err)
	}
	assembled, err := a.Verify(hash)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := VerifyBasic(basic, hash)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(basic)
	clear(basic)
	for _, verified := range []VerifiedFilter{assembled, ordinary} {
		got := verified.Bytes()
		if !bytes.Equal(got, want) {
			t.Fatalf("verified bytes = %x, want %x", got, want)
		}
		clear(got)
		if !bytes.Equal(verified.Bytes(), want) {
			t.Fatal("writer obtained mutable access to verified bytes")
		}
	}
	malformed := []byte{0, 0}
	if verified, err := VerifyBasic(malformed, chainhash.DoubleHashH(malformed)); !errors.Is(err, ErrInvalidFilter) || verified.Bytes() != nil {
		t.Fatalf("VerifyBasic accepted malformed bytes: %v", err)
	}
}

func TestBasicFallbackOutsideProfile(t *testing.T) {
	const count = MaxElements + 1
	// Every delta is zero, so each item occupies exactly 20 zero bits.
	basic := appendCount(nil, count)
	basic = append(basic, make([]byte, (count*20+7)/8)...)
	if _, _, err := Split(basic); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("Split error = %v, want ErrInvalidFilter", err)
	}
	verified, err := VerifyBasic(basic, chainhash.DoubleHashH(basic))
	if err != nil || !bytes.Equal(verified.Bytes(), basic) {
		t.Fatalf("VerifyBasic rejected ordinary fallback: %v", err)
	}
}

func TestProfileLimits(t *testing.T) {
	// Fill the basic filter to exactly MaxFilterSize while using the
	// maximum element count. One nonzero delta provides the extra bits.
	filter := appendCount(nil, MaxElements)
	bodyBytes := MaxFilterSize - len(filter)
	quotient := uint64(bodyBytes*8 - (basicP+1)*MaxElements)
	values := make([]uint64, MaxElements)
	for i := range values {
		values[i] = quotient << basicP
	}
	body, err := encodeRice(values, basicP, bodyBytes)
	if err != nil {
		t.Fatal(err)
	}
	filter = append(filter, body...)
	if len(filter) != MaxFilterSize {
		t.Fatalf("test filter size = %d, want %d", len(filter), MaxFilterSize)
	}
	count, stages, err := Split(filter)
	if err != nil || count != MaxElements {
		t.Fatalf("Split count = %d, err = %v", count, err)
	}
	got, err := Reconstruct(count, stages)
	if err != nil || !bytes.Equal(got, filter) {
		t.Fatalf("Reconstruct disagrees at profile limits: %v", err)
	}
	if _, _, err := Split(append(filter, 0)); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("Split oversized filter error = %v, want ErrInvalidFilter", err)
	}
}

func TestAssemblyCopiesAdvanceIndependently(t *testing.T) {
	var first Assembly
	if err := first.Add(Prefix, 1, []byte{0x12}); err != nil {
		t.Fatal(err)
	}
	second := first
	for i, snapshot := range []*Assembly{&first, &second} {
		for stage := Refine1; stage <= Refine3; stage++ {
			nibble := byte((i+1)*int(stage)) << 4
			if err := snapshot.Add(stage, 1, []byte{nibble}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, snapshot := range []*Assembly{&first, &second} {
		want := decodeHex(t, []string{"01121230", "01122460"}[i])
		filter, err := snapshot.Verify(chainhash.DoubleHashH(want))
		if err != nil || !bytes.Equal(filter.Bytes(), want) {
			t.Fatalf("snapshot %d changed after the other advanced: %v", i, err)
		}
	}
}

func TestReconstructionSizeBound(t *testing.T) {
	const count = MaxElements
	// An otherwise valid filter with every value equal to the maximum has
	// a long first unary run in addition to a remainder for every entry.
	maximum := maxValue(count)
	prefixes := make([]uint64, count)
	for i := range prefixes {
		prefixes[i] = maximum >> lowBits
	}
	var stages [StageCount][]byte
	var err error
	stages[Prefix], err = encodeRice(prefixes, prefixP, MaxStageSize)
	if err != nil {
		t.Fatal(err)
	}
	for stage := Refine1; stage <= Refine3; stage++ {
		nibble := byte(maximum>>remainingBits(stage)) & 0x0f
		stages[stage] = bytes.Repeat([]byte{nibble<<4 | nibble}, count/2)
	}
	if _, err := Reconstruct(count, stages); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("Reconstruct error = %v, want ErrInvalidFilter", err)
	}
}

func decodeHex(t *testing.T, data string) []byte {
	t.Helper()
	got, err := hex.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
