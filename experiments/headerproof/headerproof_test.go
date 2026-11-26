package headerproof

import "testing"

func TestFirstChangingRetarget(t *testing.T) {
	bits, target, intervalWork := retarget(1262152739, 1261130161)
	if bits != 0x1d00d86a || intervalWork != 81289477408 {
		t.Fatalf("got bits %08x and work %d", bits, intervalWork)
	}
	var equality [32]byte
	for i := range target {
		equality[i] = target[len(target)-1-i]
	}
	if !validPoW(equality, target) {
		t.Fatal("rejected hash equal to the target")
	}
	equality[0]++
	if validPoW(equality, target) {
		t.Fatal("accepted hash above the target")
	}
}

func TestRetargetClamps(t *testing.T) {
	for _, test := range []struct {
		last uint32
		bits uint32
	}{
		{last: 0, bits: 0x1c3fffc0},
		{last: twoWeeks * 8, bits: 0x1d00ffff},
	} {
		bits, _, _ := retarget(test.last, 1)
		if bits != test.bits {
			t.Fatalf("last time %d, got bits %08x, want %08x", test.last, bits, test.bits)
		}
	}
}
