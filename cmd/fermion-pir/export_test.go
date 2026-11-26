package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/roasbeef/fermion/archive"
)

// TestExportDemoFixture emits the synthetic, publicly reproducible table for
// comparing another PIR backend against the same authenticated input.
func TestExportDemoFixture(t *testing.T) {
	output := os.Getenv("FERMION_PIR_FIXTURE_DIR")
	if output == "" {
		t.Skip("set FERMION_PIR_FIXTURE_DIR to export the fixture")
	}
	snapshot, script, _, err := fixture(demoDirectories)
	if err != nil {
		t.Fatal(err)
	}
	m := snapshot.Manifest()
	if err := archive.VerifyManifest(m, demoPin); err != nil {
		t.Fatal(err)
	}
	index, found := snapshot.Lookup(script)
	if !found {
		t.Fatal("fixture script missing")
	}
	domain, image, err := proofTable(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	width := int(domain.Shape.RowSize)
	meta, err := json.MarshalIndent(struct {
		Manifest archive.Manifest `json:"manifest"`
		Pin      string           `json:"manifest_root_hex"`
		Script   string           `json:"script_hex"`
		Target   uint32           `json:"target_index"`
		Width    int              `json:"row_bytes"`
	}{
		Manifest: m, Pin: hex.EncodeToString(demoPin[:]),
		Script: hex.EncodeToString(script), Target: index, Width: width,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(output, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"rows.bin": image, "manifest.json": meta,
		"target.bin": image[int(index)*width : (int(index)+1)*width],
	} {
		path := filepath.Join(output, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
