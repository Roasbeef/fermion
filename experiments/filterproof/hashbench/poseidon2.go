package hashbench

const (
	// babyBear is the field's prime.
	babyBear = 15<<27 + 1

	cells         = 24
	rate          = 16
	halfFull      = 4
	partialRounds = 21
)

// absorbWords hashes whole blocks of eight words as the accelerator does
// when its input is not field elements. Each word gives two cells of 16
// bits. A block replaces the cells of the rate, and the other cells start
// at zero. It returns the eight output cells.
func absorbWords(in []uint32) [8]uint32 {
	var s [cells]uint32
	for ; len(in) > 0; in = in[poseidonBlock:] {
		for i, w := range in[:poseidonBlock] {
			s[2*i], s[2*i+1] = w&0xffff, w>>16
		}
		permute(&s)
	}

	return [8]uint32(s[:8])
}

// permute is the Poseidon2 permutation in RISC Zero's executor. It works
// on plain values, so it is slow.
func permute(s *[cells]uint32) {
	external(s)
	round := 0
	full := func() {
		for i := range s {
			s[i] = sbox(add(s[i], roundConstants[round*cells+i]))
		}
		external(s)
		round++
	}
	for range halfFull {
		full()
	}
	for range partialRounds {
		s[0] = sbox(add(s[0], roundConstants[round*cells]))
		var sum uint32
		for _, v := range s {
			sum = add(sum, v)
		}
		for i, v := range s {
			s[i] = add(sum, mul(internalDiagonal[i], v))
		}
		round++
	}
	for range halfFull {
		full()
	}
}

// external multiplies by the external matrix.
func external(s *[cells]uint32) {
	var sums [4]uint32
	for i := 0; i < cells; i += 4 {
		x := s[i : i+4]
		t0, t1 := add(x[0], x[1]), add(x[2], x[3])
		t2, t3 := add(mul(2, x[1]), t1), add(mul(2, x[3]), t0)
		t4, t5 := add(mul(4, t1), t3), add(mul(4, t0), t2)
		x[0], x[1], x[2], x[3] = add(t3, t5), t5, add(t2, t4), t4
		for j := range sums {
			sums[j] = add(sums[j], x[j])
		}
	}
	for i := range s {
		s[i] = add(s[i], sums[i%4])
	}
}

func add(a, b uint32) uint32 { return uint32((uint64(a) + uint64(b)) % babyBear) }

func mul(a, b uint32) uint32 { return uint32(uint64(a) * uint64(b) % babyBear) }

// sbox raises x to the seventh power.
func sbox(x uint32) uint32 {
	x2 := mul(x, x)

	return mul(mul(mul(x2, x2), x2), x)
}
