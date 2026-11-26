package checkpoint

import (
	"encoding/hex"
	"testing"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

func TestCatalogEvidence(t *testing.T) {
	var block chainhash.Hash
	for i := range block {
		block[i] = byte(i)
	}
	filter, _ := hex.DecodeString("030000012345000000")
	var builder Builder
	if err := builder.Add(block, filter); err != nil {
		t.Fatal(err)
	}
	raw, root, err := builder.Encode(wire.TestNet)
	if err != nil {
		t.Fatal(err)
	}
	if root.String() != "a57c2e23ce5fa4b78d932e218bdb2008641b6baa4ea484dce5728c859b614d96" {
		t.Fatalf("wrong root %s", root)
	}
	cat, err := Open(wire.TestNet, root, raw)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	if _, err := Open(wire.TestNet, root, raw); err == nil {
		t.Fatal("modified catalog accepted")
	}
	if _, err := Open(wire.SimNet, catalogRoot(raw), raw); err == nil {
		t.Fatal("wrong network accepted")
	}
	basic, prefix, ok := cat.Stage0Commitment(block)
	if !ok || basic != chainhash.DoubleHashH(filter) ||
		hex.EncodeToString(prefix[:]) != "b5fa176166ffa3612c8b3df71401671a61a7e73a7d45126aaec24e05a3cf9aad" {
		t.Fatal("lookup did not preserve authenticated evidence")
	}
	if _, _, ok := cat.Stage0Commitment(chainhash.Hash{}); ok {
		t.Fatal("uncovered block returned evidence")
	}
	if err := builder.Add(block, filter); err != nil {
		t.Fatal(err)
	}
	if _, _, err := builder.Encode(wire.TestNet); err == nil {
		t.Fatal("duplicate block accepted")
	}
}

func FuzzOpen(f *testing.F) {
	f.Add([]byte("FC01"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxSize {
			return
		}
		c, err := Open(wire.TestNet, catalogRoot(data), data)
		if err == nil && (c == nil || len(c.records) == 0) {
			t.Fatal("accepted empty catalog")
		}
	})
}
