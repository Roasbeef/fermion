package main

import (
	"bytes"
	"os"
	"testing"
)

func TestPinnedBootstrap(t *testing.T) {
	raw, err := os.ReadFile("../../extract/testdata/mainnet-0-171.dat")
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := load(raw, 171)
	if err != nil {
		t.Fatal(err)
	}
	if got := blocks[171].hash.String(); got != "00000000c9ec538cab7f38ef9c67a95742f56ab07b0a37c5be6b02808dbfb4e0" {
		t.Fatalf("stop hash %s", got)
	}
	spent := blocks[170].projection.SpentPrevOutputs
	funding := blocks[9].projection.Outputs
	if len(spent) != 1 || len(funding) != 1 || !bytes.Equal(spent[0], funding[0]) {
		t.Fatal("historical predecessor spend not resolved")
	}
	for stage, hit := range candidacies(blocks[170], funding) {
		if !hit {
			t.Fatalf("stage %d missed the funding script", stage)
		}
	}

	rows, err := compare(blocks[156:], blocks[155].chainFilterHeader)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 8 {
		t.Fatalf("got %d matrix rows", len(rows))
	}
	first := rows[0]
	if first.Classic != (Transfer{61, 997}) || first.ColdMetadata != (Transfer{118, 660}) ||
		first.Singleton != (Transfer{912, 966}) || first.Grouped != (Transfer{538, 966}) ||
		first.Range != (Transfer{60, 186}) || first.RangeRefineFilters != 0 {
		t.Fatalf("empty watch replay changed: %+v", first)
	}
	if rows[1].TrueBlocks != 1 || rows[1].RangeRefineFilters != 16 ||
		rows[1].RangeBlockBytes != rows[1].BlockBytes {
		t.Fatalf("planted watch replay changed: %+v", rows[1])
	}
	if _, err := load(raw[:len(raw)-1], 171); err == nil {
		t.Fatal("truncated block import accepted")
	}
	corrupt := bytes.Clone(raw)
	corrupt[12] ^= 1
	if _, err := load(corrupt, 171); err == nil {
		t.Fatal("wrong genesis accepted")
	}
}

func TestUnknownFixture(t *testing.T) {
	path := t.TempDir() + "/wrong.dat"
	if err := os.WriteFile(path, []byte{1}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(path, 171, &bytes.Buffer{}); err == nil {
		t.Fatal("unpinned fixture accepted")
	}
}

func TestDecodeMappedRejectsTruncation(t *testing.T) {
	if _, err := decodeMapped([]byte{1, 0}, 1); err == nil {
		t.Fatal("truncated filter accepted")
	}
}
