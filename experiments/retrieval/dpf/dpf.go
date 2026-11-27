package dpf

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
)

const (
	// SeedSize is the PRG seed and security parameter in bytes.
	SeedSize = 16

	// leafBits is the number of selector bits one leaf seed expands to.
	leafBits = 8 * SeedSize

	// leafShift is log2(leafBits), the number of tree levels saved by
	// early termination.
	leafShift = 7

	// MaxRows bounds full-domain expansion at a 256 MiB selector.
	MaxRows = 1 << 31

	// correctionSize is one serialized tree level: a seed and two control
	// bits packed into one byte.
	correctionSize = SeedSize + 1
)

var (
	// ErrRows indicates a row count of zero or above MaxRows.
	ErrRows = errors.New("dpf: row count out of range")

	// ErrIndex indicates a target outside the table.
	ErrIndex = errors.New("dpf: index out of range")

	// ErrKey indicates a malformed serialized key.
	ErrKey = errors.New("dpf: malformed key")
)

// block is one AES block interpreted as a seed.
type block [SeedSize]byte

// prg is the fixed-key length-doubling generator and leaf converter. The
// keys are public constants. Every party uses the same three ciphers.
type prg struct {
	left, right, leaf cipher.Block
}

func newPRG() prg {
	mk := func(tag byte) cipher.Block {
		var key [16]byte
		copy(key[:], "fermion/dpf/v1")
		key[15] = tag

		// A 16-byte key is always valid.
		c, _ := aes.NewCipher(key[:])
		return c
	}

	return prg{left: mk(0), right: mk(1), leaf: mk(2)}
}

func xorBlock(dst *block, a, b *block) {
	x := binary.LittleEndian.Uint64(a[:8]) ^
		binary.LittleEndian.Uint64(b[:8])
	y := binary.LittleEndian.Uint64(a[8:]) ^
		binary.LittleEndian.Uint64(b[8:])
	binary.LittleEndian.PutUint64(dst[:8], x)
	binary.LittleEndian.PutUint64(dst[8:], y)
}

// expand derives both children of a seed. The low bit of the first byte of
// each child becomes its control bit and is cleared from the seed.
func (g prg) expand(seed *block) (l, r block, tl, tr byte) {
	g.left.Encrypt(l[:], seed[:])
	g.right.Encrypt(r[:], seed[:])
	xorBlock(&l, &l, seed)
	xorBlock(&r, &r, seed)
	tl, tr = l[0]&1, r[0]&1
	l[0] &^= 1
	r[0] &^= 1

	return l, r, tl, tr
}

// convert maps a leaf seed to 128 selector bits.
func (g prg) convert(seed *block) (out block) {
	g.leaf.Encrypt(out[:], seed[:])
	xorBlock(&out, &out, seed)

	return out
}

// correction is the public per-level adjustment both parties apply when
// their control bit is set.
type correction struct {
	seed   block
	tl, tr byte
}

// Key is one party's share of a point function over Rows selector bits.
type Key struct {
	rows  uint32
	party byte
	seed  block
	cw    []correction
	final block
}

// depth returns the number of tree levels for a table of the given size.
func depth(rows uint32) int {
	leaves := (uint64(rows) + leafBits - 1) >> leafShift

	return bits.Len64(leaves - 1)
}

// KeySize returns the serialized size in bytes of one key for a table with
// the given number of rows. The layout is a big-endian uint32 row count, one
// party byte, the root seed, one correction per level and the leaf
// correction.
func KeySize(rows uint32) (int, error) {
	if rows == 0 || rows > MaxRows {
		return 0, ErrRows
	}

	return 4 + 1 + SeedSize + depth(rows)*correctionSize + SeedSize, nil
}

// Gen draws a fresh key pair whose expanded selectors differ exactly at
// index. Randomness comes from rng, normally crypto/rand.Reader.
func Gen(rng io.Reader, rows, index uint32) ([2]Key, error) {
	if rows == 0 || rows > MaxRows {
		return [2]Key{}, ErrRows
	}
	if index >= rows {
		return [2]Key{}, ErrIndex
	}

	var seeds [2]block
	for i := range seeds {
		if _, err := io.ReadFull(rng, seeds[i][:]); err != nil {
			return [2]Key{}, err
		}
		seeds[i][0] &^= 1
	}

	g := newPRG()
	levels := depth(rows)
	keys := [2]Key{
		{rows: rows, party: 0, seed: seeds[0]},
		{rows: rows, party: 1, seed: seeds[1]},
	}

	// The parties start with control bits zero and one. The invariant is
	// that seeds and control bits agree off the target path and the
	// control bits differ on it.
	s, t := seeds, [2]byte{0, 1}
	leaf := index >> leafShift
	cws := make([]correction, levels)
	for level := range levels {
		l0, r0, tl0, tr0 := g.expand(&s[0])
		l1, r1, tl1, tr1 := g.expand(&s[1])
		bit := byte(leaf>>(levels-1-level)) & 1

		// Correct the child that leaves the path so both parties
		// derive the same seed there.
		var cw correction
		if bit == 0 {
			xorBlock(&cw.seed, &r0, &r1)
		} else {
			xorBlock(&cw.seed, &l0, &l1)
		}
		cw.tl = tl0 ^ tl1 ^ bit ^ 1
		cw.tr = tr0 ^ tr1 ^ bit
		cws[level] = cw

		keep := [2]block{l0, l1}
		keepT := [2]byte{tl0, tl1}
		keepCW := cw.tl
		if bit == 1 {
			keep = [2]block{r0, r1}
			keepT = [2]byte{tr0, tr1}
			keepCW = cw.tr
		}
		for p := range s {
			s[p] = keep[p]
			if t[p] == 1 {
				xorBlock(&s[p], &s[p], &cw.seed)
			}
			t[p] = keepT[p] ^ (t[p] & keepCW)
		}
	}

	// The leaf correction turns the two converted seeds into shares of
	// the unit vector for the target bit within its leaf.
	c0, c1 := g.convert(&s[0]), g.convert(&s[1])
	var final block
	xorBlock(&final, &c0, &c1)
	within := index & (leafBits - 1)
	final[within/8] ^= 1 << (within % 8)

	for p := range keys {
		keys[p].cw = cws
		keys[p].final = final
	}

	return keys, nil
}

// Rows returns the table size the key was generated for.
func (k Key) Rows() uint32 {
	return k.rows
}

// MarshalBinary serializes the key in the layout KeySize describes.
func (k Key) MarshalBinary() ([]byte, error) {
	size, err := KeySize(k.rows)
	if err != nil {
		return nil, err
	}
	if len(k.cw) != depth(k.rows) || k.party > 1 {
		return nil, ErrKey
	}

	out := make([]byte, 0, size)
	out = binary.BigEndian.AppendUint32(out, k.rows)
	out = append(out, k.party)
	out = append(out, k.seed[:]...)
	for _, cw := range k.cw {
		out = append(out, cw.seed[:]...)
		out = append(out, cw.tl|cw.tr<<1)
	}

	return append(out, k.final[:]...), nil
}

// UnmarshalBinary parses a key and rejects any noncanonical encoding. The
// row count is bounded before anything is allocated.
func (k *Key) UnmarshalBinary(data []byte) error {
	if len(data) < 5 {
		return ErrKey
	}
	rows := binary.BigEndian.Uint32(data)
	size, err := KeySize(rows)
	if err != nil || len(data) != size || data[4] > 1 {
		return ErrKey
	}

	parsed := Key{rows: rows, party: data[4]}
	data = data[5:]
	copy(parsed.seed[:], data)
	if parsed.seed[0]&1 != 0 {
		return ErrKey
	}
	data = data[SeedSize:]

	parsed.cw = make([]correction, depth(rows))
	for i := range parsed.cw {
		copy(parsed.cw[i].seed[:], data)
		flags := data[SeedSize]
		if flags > 3 {
			return ErrKey
		}
		parsed.cw[i].tl, parsed.cw[i].tr = flags&1, flags>>1
		data = data[correctionSize:]
	}
	copy(parsed.final[:], data)
	*k = parsed

	return nil
}

// Selector expands the key into one selector bit per row. Bit i is the
// low-to-high bit i % 8 of byte i / 8 and the unused high bits of the last
// byte are zero, matching xor.Query. The result is ceil(rows/8) bytes. The
// work is two AES calls per internal tree node and one per leaf.
func (k Key) Selector() ([]byte, error) {
	if k.rows == 0 || k.rows > MaxRows {
		return nil, ErrRows
	}
	levels := depth(k.rows)
	if len(k.cw) != levels || k.party > 1 {
		return nil, ErrKey
	}

	g := newPRG()
	out := make([]byte, (uint64(k.rows)+7)/8)
	leaves := (uint64(k.rows) + leafBits - 1) >> leafShift

	// A depth-first walk keeps one seed per level on the stack instead
	// of materializing every level.
	var walk func(seed block, t byte, level int, node uint64)
	walk = func(seed block, t byte, level int, node uint64) {
		if level == levels {
			if node >= leaves {
				return
			}
			word := g.convert(&seed)
			if t == 1 {
				xorBlock(&word, &word, &k.final)
			}
			copy(out[node*SeedSize:], word[:])

			return
		}

		// Skip subtrees that lie entirely beyond the last row.
		if node<<(levels-level) >= leaves {
			return
		}

		l, r, tl, tr := g.expand(&seed)
		if t == 1 {
			cw := &k.cw[level]
			xorBlock(&l, &l, &cw.seed)
			xorBlock(&r, &r, &cw.seed)
			tl ^= cw.tl
			tr ^= cw.tr
		}
		walk(l, tl, level+1, node<<1)
		walk(r, tr, level+1, node<<1|1)
	}
	walk(k.seed, k.party, 0, 0)

	if used := k.rows % 8; used != 0 {
		out[len(out)-1] &= 1<<used - 1
	}

	return out, nil
}
