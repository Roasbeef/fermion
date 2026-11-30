package hashbench

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"math/rand/v2"
	"os"
	"testing"

	"github.com/roasbeef/fermion/filterproof"
)

// counting returns the bytes 0, 1, 2 and so on.
func counting(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(i)
	}

	return out
}

// sip13Vectors are the CPython values that TestSipHash explains.
var sip13Vectors = map[int]uint64{
	1: 0x68a914128e01e473, 7: 0x2f098ab0c751325a, 8: 0xead411e67ebe2eea,
	9: 0x75927f9d95124362, 22: 0xf8aeb1066236ccfe, 36: 0xac77921fcc642bd3,
}

// TestSipHash checks the vector in the paper's appendix for SipHash-2-4.
// The SipHash-1-3 values are what CPython returns for hash(bytes(range(n)))
// with PYTHONHASHSEED=0, which makes its key zero.
func TestSipHash(t *testing.T) {
	key := [32]byte(counting(32))
	if got := NewKeys(&key).sip24(counting(15)); got != 0xa129ca6149be45e5 {
		t.Errorf("SipHash-2-4 gives %x", got)
	}
	zero := NewKeys(&[32]byte{})
	for n, want := range sip13Vectors {
		if got := zero.sip13(counting(n)); got != want {
			t.Errorf("SipHash-1-3 of %d bytes gives %x, not %x", n, got, want)
		}
	}
}

// TestHalfSipHash checks values from vectors_hsip64 in the authors'
// vectors.h at 32d067603b93b47828700880649198e0bfbbcffa. The key is the
// bytes 0 to 7.
func TestHalfSipHash(t *testing.T) {
	key := [32]byte(counting(32))
	k := NewKeys(&key)
	for n, want := range map[int]string{
		0: "218d1f59b9b83cc8", 1: "be552412f8387315", 3: "ce0f1a45f7060679",
		4: "d5e78a175be52ea1", 22: "e20103fa1ba776ef",
		36: "86d67a40ec4276dc", 63: "2ea63c71bf326087",
	} {
		var got [8]byte
		binary.LittleEndian.PutUint64(got[:], k.halfSip24(counting(n)))
		if hex.EncodeToString(got[:]) != want {
			t.Errorf("%d bytes give %x, not %s", n, got, want)
		}
	}
}

// TestPoseidon2 checks the values in RISC Zero's own guest test,
// risc0/zkvm/methods/guest/src/bin/multi_test.rs, at 2da8bf6dff33.
func TestPoseidon2(t *testing.T) {
	short := [8]uint32{
		1749308481, 879447913, 499502012, 1842374203, 1869354733,
		71489094, 19273002, 690566044,
	}
	if got := absorbWords([]uint32{
		0x10000, 0x30002, 0x50004, 0x70006, 0x90008, 0xB000A, 0xD000C,
		0xF000E,
	}); got != short {
		t.Errorf("Poseidon2Short gives %v", got)
	}

	// This test gives 32 field elements in two blocks of 16.
	var s [cells]uint32
	for block := range uint32(2) {
		for i := range uint32(rate) {
			s[i] = block*rate + i
		}
		permute(&s)
	}
	if got := [8]uint32(s[:8]); got != [8]uint32{
		1257374621, 1235708219, 1590109606, 1571950965, 936452277,
		615799448, 844422484, 1109152478,
	} {
		t.Errorf("Poseidon2Long gives %v", got)
	}
}

// TestMultilinear compares with the formula in big integers.
func TestMultilinear(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	hash := [32]byte{5}
	k := NewKeys(&hash)
	for n := 0; n <= 4*linearWords; n++ {
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(rng.Uint32())
		}
		padded := append(bytes.Clone(data), 0, 0, 0)
		var want uint64
		for lane := range k.linear {
			keys := k.linear[lane][:]
			term := func(key, value uint64) *big.Int {
				return new(big.Int).Mul(
					new(big.Int).SetUint64(key), new(big.Int).SetUint64(value),
				)
			}
			sum := term(keys[linearWords], 1)
			sum.Add(sum, term(keys[linearWords+1], uint64(n)))
			for i := range (n + 3) / 4 {
				w := binary.LittleEndian.Uint32(padded[4*i:])
				sum.Add(sum, term(keys[i], uint64(w)))
			}
			sum.Rsh(sum, 32)
			want = want<<32 | sum.Uint64()&0xffffffff
		}
		if got := k.multilinear(data); got != want {
			t.Fatalf("%d bytes give %x, not %x", n, got, want)
		}
	}
	long := counting(4*linearWords + 1)
	if k.multilinear(long) != k.midstate.sum(long) {
		t.Error("a long element does not go to SHA-256")
	}
}

// TestSum checks that each method depends on the key and on every byte,
// for lengths on each side of a word and a block, and that it does not
// keep anything from the element before.
func TestSum(t *testing.T) {
	first, second := [32]byte(counting(32)), [32]byte{1}
	a, b := NewKeys(&first), NewKeys(&second)
	for m := SipHash24; m < NumMethods; m++ {
		seen := map[uint64]int{}
		for n := 0; n <= 200; n++ {
			data := counting(n)
			one := a.Sum(m, [][]byte{data})
			if other, ok := seen[one]; ok {
				t.Errorf("%v: %d and %d bytes collide", m, other, n)
			}
			seen[one] = n
			if b.Sum(m, [][]byte{data}) == one {
				t.Errorf("%v: the key does not change %d bytes", m, n)
			}
			for i := range data {
				data[i] ^= 0x80
				if a.Sum(m, [][]byte{data}) == one {
					t.Errorf("%v: byte %d of %d does not count", m, i, n)
				}
				data[i] ^= 0x80
			}
			long := a.Sum(m, [][]byte{bytes.Repeat([]byte{0xff}, 150)})
			if a.Sum(m, [][]byte{
				bytes.Repeat([]byte{0xff}, 150), data,
			}) != long+one {
				t.Errorf("%v: %d bytes depend on the element before", m, n)
			}
		}
	}
	if got := a.Sum(Nothing, [][]byte{{1}, {2, 3}}); got != 3 {
		t.Errorf("the empty loop gives %d", got)
	}
}

// TestMerkle compares both folds for every size up to 40, and on lists
// with an equal pair at each place and level.
func TestMerkle(t *testing.T) {
	direct := func(txids [][32]byte) ([32]byte, bool) {
		nodes := make([]Node, len(txids))
		for i := range txids {
			for j := range nodes[i] {
				nodes[i][j] = binary.LittleEndian.Uint32(txids[i][4*j:])
			}
		}
		root, ok := MerkleDirect(nodes)
		var out [32]byte
		for i, w := range root {
			binary.LittleEndian.PutUint32(out[4*i:], w)
		}

		return out, ok
	}
	var txids [][32]byte
	for n := range 40 {
		txids = append(txids, sumSHA256([]byte{byte(n)}))
		want, ok := MerklePackage(txids)
		if got, fine := direct(txids); !ok || !fine || got != want {
			t.Fatalf("the roots of %d txids differ", len(txids))
		}
		// Repeating the end of the list, from a pair that starts at an
		// even place, can make an equal pair on any level.
		for size := 1; size <= len(txids); size *= 2 {
			bad := append(txids[:len(txids):len(txids)], txids[len(txids)-size:]...)
			_, ok := MerklePackage(bad)
			if _, fine := direct(bad); fine != ok {
				t.Errorf("%d txids and %d again: %v and %v",
					len(txids), size, ok, fine)
			}
		}
		for i := 0; i+1 < len(txids); i += 2 {
			bad := append([][32]byte{}, txids...)
			bad[i+1] = bad[i]
			if _, ok := direct(bad); ok {
				t.Errorf("accepted an equal pair at %d of %d", i, len(bad))
			}
		}
	}

	// The block's own header gives the root of a real tree.
	raw, err := os.ReadFile("../testdata/small.block")
	if err != nil {
		t.Fatal(err)
	}
	b, ok := filterproof.ParseBlock(raw)
	if !ok {
		t.Fatal("the small block is not valid")
	}
	if root, ok := direct(b.Txids); !ok || !bytes.Equal(root[:], raw[36:68]) {
		t.Fatal("another root for the small block")
	}
}
