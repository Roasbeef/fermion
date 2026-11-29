package chainproof

import (
	"encoding/binary"
	"math/bits"
)

// u256 is an unsigned 256-bit integer as four limbs, least significant
// first. It holds the handful of operations the retarget and chainwork rules
// need, so the guest does not link math/big.
type u256 [4]uint64

// powLimit is the largest target mainnet accepts, 2^224 - 1.
var powLimit = u256{^uint64(0), ^uint64(0), ^uint64(0), 0xffffffff}

// fromBytes reads 32 big-endian bytes.
func fromBytes(b *[32]byte) u256 {
	var x u256
	for i := range x {
		x[i] = binary.BigEndian.Uint64(b[24-8*i:])
	}
	return x
}

// bytes writes the integer as 32 big-endian bytes.
func (x *u256) bytes() [32]byte {
	var b [32]byte
	for i, limb := range x {
		binary.BigEndian.PutUint64(b[24-8*i:], limb)
	}
	return b
}

// add adds y to x and reports whether the sum overflowed 256 bits.
func (x *u256) add(y *u256) bool {
	var carry uint64
	for i := range x {
		x[i], carry = bits.Add64(x[i], y[i], carry)
	}
	return carry != 0
}

// sub subtracts y from x. The caller ensures y is at most x.
func (x *u256) sub(y *u256) {
	var borrow uint64
	for i := range x {
		x[i], borrow = bits.Sub64(x[i], y[i], borrow)
	}
}

// less reports whether x is smaller than y.
func (x *u256) less(y *u256) bool {
	for i := len(x) - 1; i >= 0; i-- {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return false
}

// mul64 multiplies x by k and reports whether the product overflowed.
func (x *u256) mul64(k uint64) bool {
	var carry uint64
	for i := range x {
		hi, lo := bits.Mul64(x[i], k)
		var c uint64
		x[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
	return carry != 0
}

// div64 divides x by k, which is not zero, and drops the remainder.
func (x *u256) div64(k uint64) {
	var rem uint64
	for i := len(x) - 1; i >= 0; i-- {
		x[i], rem = bits.Div64(rem, x[i], k)
	}
}

// bitLen returns the number of bits needed to represent x.
func (x *u256) bitLen() int {
	for i := len(x) - 1; i >= 0; i-- {
		if x[i] != 0 {
			return 64*i + bits.Len64(x[i])
		}
	}
	return 0
}

// shr shifts x right by n bits, for n below 256.
func (x *u256) shr(n uint) {
	limbs, rest := int(n/64), n%64
	for i := range x {
		var v uint64
		if i+limbs < len(x) {
			v = x[i+limbs] >> rest
			if rest != 0 && i+limbs+1 < len(x) {
				v |= x[i+limbs+1] << (64 - rest)
			}
		}
		x[i] = v
	}
}

// compact encodes x as a compact target the way Bitcoin Core's
// arith_uint256::GetCompact does for a non-negative value: a byte length and
// the top three bytes, shifted down one byte when the top bit would read as
// a sign.
func (x *u256) compact() uint32 {
	size := uint32(x.bitLen()+7) / 8
	var mantissa uint32
	if size <= 3 {
		mantissa = uint32(x[0]) << (8 * (3 - size))
	} else {
		shifted := *x
		shifted.shr(uint(8 * (size - 3)))
		mantissa = uint32(shifted[0])
	}
	if mantissa&0x00800000 != 0 {
		mantissa >>= 8
		size++
	}
	return size<<24 | mantissa
}

// blockWork returns the chainwork one block at this target adds,
// floor(2^256 / (target + 1)). Bitcoin Core computes the same value as
// ~target / (target + 1) + 1, which avoids representing 2^256. The target is
// at most powLimit, so target + 1 does not overflow and the running
// remainder stays below 2^225.
func blockWork(target *u256) u256 {
	divisor := *target
	one := u256{1}
	divisor.add(&one)
	var numerator, quotient, rem u256
	for i := range numerator {
		numerator[i] = ^target[i]
	}
	for i := 255; i >= 0; i-- {
		rem[3] = rem[3]<<1 | rem[2]>>63
		rem[2] = rem[2]<<1 | rem[1]>>63
		rem[1] = rem[1]<<1 | rem[0]>>63
		rem[0] = rem[0]<<1 | numerator[i/64]>>(i%64)&1
		if !rem.less(&divisor) {
			rem.sub(&divisor)
			quotient[i/64] |= 1 << (i % 64)
		}
	}
	quotient.add(&one)
	return quotient
}
