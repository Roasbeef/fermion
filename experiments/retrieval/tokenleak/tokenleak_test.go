package tokenleak

import (
	"encoding/binary"
	"math"
	"testing"
)

func scripts(prefix string, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = binary.BigEndian.AppendUint32([]byte(prefix), uint32(i))
	}

	return out
}

// TestDictionaryInvertsUsedScripts recovers every queried script that has
// history and links unused scripts once they appear.
func TestDictionaryInvertsUsedScripts(t *testing.T) {
	key := []byte("server-held key")
	public := scripts("chain", 50_000)
	server := NewDictionary(key, public)

	// The wallet queries three used scripts and twenty unused ones.
	used := [][]byte{public[10], public[20_000], public[49_999]}
	unused := scripts("lookahead", 20)
	var observed []Token
	for _, script := range append(used, unused...) {
		observed = append(observed, TokenFor(key, script))
	}

	if got := server.Recover(observed); got != len(used) {
		t.Fatalf("recovered %d tokens, want %d", got, len(used))
	}

	// Five lookahead scripts later receive payments.
	server.Extend(key, unused[:5])
	if got := server.Recover(observed); got != len(used)+5 {
		t.Fatalf("recovered %d tokens after use", got)
	}
}

// TestBucketFingerprint simulates the cluster test on a small population
// and compares it with the closed form.
func TestBucketFingerprint(t *testing.T) {
	const (
		bits        = 12
		clusters    = 20_000
		clusterSize = 2
		walletSize  = 41
	)
	key := []byte("public")
	wallet := scripts("wallet", walletSize)
	print := NewFingerprint(key, wallet, bits)

	// The wallet's own cluster always matches.
	if !print.Covers(key, wallet[:clusterSize], bits) {
		t.Fatal("the wallet's cluster is not covered")
	}

	falseMatches := 0
	for c := range clusters {
		other := scripts("other", clusterSize)
		for i := range other {
			other[i] = binary.BigEndian.AppendUint32(
				other[i], uint32(c),
			)
		}
		if print.Covers(key, other, bits) {
			falseMatches++
		}
	}

	want := ExpectedFalseClusters(clusters, clusterSize, len(print), bits)
	t.Logf("%d false clusters, expected %.2f", falseMatches, want)
	if math.Abs(float64(falseMatches)-want) > 5*math.Sqrt(want)+3 {
		t.Fatalf("%d false clusters, expected %.2f", falseMatches, want)
	}
}

// TestBucket checks the prefix extraction bounds.
func TestBucket(t *testing.T) {
	token := Token{0xab, 0xcd, 0xef, 0x12}
	for bits, want := range map[int]uint32{
		0: 0, 4: 0xa, 8: 0xab, 20: 0xabcde, 32: 0xabcdef12, 40: 0xabcdef12,
	} {
		if got := Bucket(token, bits); got != want {
			t.Fatalf("Bucket(%d) = %x, want %x", bits, got, want)
		}
	}
}
