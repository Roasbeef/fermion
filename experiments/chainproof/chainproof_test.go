package chainproof

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"slices"
	"testing"
)

// The last block of epoch 484, height 977,759, in display order. The filter
// floor experiment pins the same hash.
const epochLastHash = "000000000000000000014c898e899640328b6cfc5df246cda690e84cedb3ddbf"

const epochRoot = "4c092bd05a140c61b1b7cef9a21e3f326c38b8fb4e924b32cd7a0c41cc12db17"

func fixture(t *testing.T) []byte {
	t.Helper()
	headers, err := os.ReadFile("testdata/epoch-484-headers.bin")
	if err != nil {
		t.Fatal(err)
	}
	return headers
}

// reference computes the root by recursion on the largest power of two
// below the leaf count, a different shape of code from Root.
func reference(leaves [][32]byte) [32]byte {
	if len(leaves) == 1 {
		return leaves[0]
	}
	width := 1
	for width*2 < len(leaves) {
		width *= 2
	}
	left, right := reference(leaves[:width]), reference(leaves[width:])
	return sha256.Sum256(append(left[:], right[:]...))
}

func TestEpochRun(t *testing.T) {
	headers := fixture(t)
	journal, ok := CheckRun(headers)
	if !ok {
		t.Fatal("epoch 484 was rejected")
	}
	last := slices.Clone(journal[32:64])
	slices.Reverse(last)
	if got := hex.EncodeToString(last); got != epochLastHash {
		t.Fatalf("last hash %s", got)
	}
	if got := binary.LittleEndian.Uint32(journal[68:72]); got != EpochBlocks {
		t.Fatalf("count %d", got)
	}
	if [32]byte(journal[:32]) != [32]byte(headers[4:36]) {
		t.Fatal("journal does not carry the parent hash")
	}

	hashes := make([][32]byte, EpochBlocks)
	if _, ok := LinkedHashes(headers, hashes); !ok {
		t.Fatal("hashes rejected")
	}
	want := reference(hashes)
	if [32]byte(journal[72:]) != want {
		t.Fatal("root differs from the reference tree")
	}
	if got := hex.EncodeToString(want[:]); got != epochRoot {
		t.Fatalf("root %s", got)
	}
}

func TestRejectsBrokenRuns(t *testing.T) {
	headers := fixture(t)
	cases := map[string]func([]byte) []byte{
		"proof of work": func(h []byte) []byte {
			h[len(h)-1] ^= 1
			return h
		},
		"link": func(h []byte) []byte {
			h[5*HeaderSize+4] ^= 1
			return h
		},
		"target": func(h []byte) []byte {
			h[7*HeaderSize+72] ^= 1
			return h
		},
		"easier target on every header": func(h []byte) []byte {
			for i := 0; i < len(h); i += HeaderSize {
				h[i+75]++
			}
			return h
		},
		"length": func(h []byte) []byte { return h[:len(h)-1] },
		"empty":  func(h []byte) []byte { return nil },
	}
	for name, mutate := range cases {
		if _, ok := CheckRun(mutate(slices.Clone(headers))); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCompactTargets(t *testing.T) {
	cases := []struct {
		bits uint32
		ok   bool
	}{
		{0x1d00ffff, true},
		{0x17020000, true},
		{0x20000001, true},
		{0x1d800000, false},
		{0x1d000000, false},
		{0x21000001, false},
		{0x02000001, false},
	}
	for _, c := range cases {
		if _, ok := expand(c.bits); ok != c.ok {
			t.Errorf("%08x: ok=%v", c.bits, ok)
		}
	}
	target, _ := expand(0x1d00ffff)
	var hash [32]byte
	for i := range hash {
		hash[31-i] = target[i]
	}
	if !meets(&hash, &target) {
		t.Fatal("a hash equal to the target was rejected")
	}
	hash[0]++
	if meets(&hash, &target) {
		t.Fatal("a hash above the target was accepted")
	}
}

func TestOpenings(t *testing.T) {
	headers := fixture(t)
	all := make([][32]byte, EpochBlocks)
	if _, ok := LinkedHashes(headers, all); !ok {
		t.Fatal("hashes rejected")
	}
	longest := 0
	for _, count := range []int{1, 2, 3, 5, 7, 11, 1000, EpochBlocks} {
		leaves := all[:count]
		root := Root(slices.Clone(leaves))
		if root != reference(leaves) {
			t.Fatalf("%d leaves: root differs from the reference", count)
		}
		for index, leaf := range leaves {
			path := Open(leaves, index)
			longest = max(longest, len(path))
			if !VerifyOpening(root, leaf, index, count, path) {
				t.Fatalf("%d leaves: index %d rejected", count, index)
			}
			if count > 1 && VerifyOpening(root, leaf, (index+1)%count, count, path) {
				t.Fatalf("%d leaves: index %d verified at another index", count, index)
			}
			if len(path) > 0 {
				path[0][0] ^= 1
				if VerifyOpening(root, leaf, index, count, path) {
					t.Fatalf("%d leaves: index %d verified a changed path", count, index)
				}
				if VerifyOpening(root, leaf, index, count, path[1:]) {
					t.Fatalf("%d leaves: index %d verified a short path", count, index)
				}
			}
		}
	}
	// An epoch opening is at most eleven siblings, 352 bytes.
	if longest != 11 {
		t.Fatalf("longest path %d", longest)
	}
}
