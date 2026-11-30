package directsha

import (
	"crypto/sha256"
	"testing"
)

func double(data []byte) [32]byte {
	first := sha256.Sum256(data)

	return sha256.Sum256(first[:])
}

// TestNative checks the native versions against crypto/sha256. A guest's
// SelfTest has to equal the native one.
func TestNative(t *testing.T) {
	data := make([]byte, 300)
	for i := range data {
		data[i] = byte(i * 5)
	}
	var nodes [2]Node
	for n := range data {
		Double(&nodes[0], data[:n])
		if Views(nodes[:])[0] != double(data[:n]) {
			t.Fatalf("wrong hash for %d bytes", n)
		}
	}
	Double(&nodes[1], []byte("right"))
	for out := range nodes {
		pair := nodes
		views := Views(pair[:])
		want := double(append(append([]byte{}, views[0][:]...), views[1][:]...))
		Pair(&pair[out], &pair)
		if Views(pair[:])[out] != want {
			t.Errorf("wrong pair hash into node %d", out)
		}
	}
	if Views(nil) != nil {
		t.Error("no nodes have views")
	}
}

// TestSelfTest checks that SelfTest always does the same work. Its value is
// compared with the guest's, so it needs no expected value here.
func TestSelfTest(t *testing.T) {
	if first := SelfTest(); first != SelfTest() || first == (Node{}) {
		t.Error("the self test changes or does nothing")
	}
}
