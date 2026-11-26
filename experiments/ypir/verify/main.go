// Command verify checks one recovered directory row from the private-history
// demo against the fixture's independently configured manifest pin.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/roasbeef/fermion/archive"
)

const (
	demoManifestPin = "7a7b6a56f900edb07a09d12444e509a44217ff78ce0d179d094e03713be671db"
	pirRecordBytes  = 3584
)

type result struct {
	ManifestPin             string `json:"manifestPin"`
	DirectoryIndex          uint32 `json:"directoryIndex"`
	EventCount              uint32 `json:"eventCount"`
	FirstPageIndex          uint32 `json:"firstPageIndex"`
	PageCount               uint32 `json:"pageCount"`
	ProofSiblings           int    `json:"proofSiblings"`
	TamperedSiblingRejected bool   `json:"tamperedSiblingRejected"`
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: verify MANIFEST RECOVERED-ROW DIRECTORY-INDEX")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(manifestPath, rowPath, indexText string) error {
	index, err := strconv.ParseUint(indexText, 10, 32)
	if err != nil {
		return err
	}
	pinBytes, err := hex.DecodeString(demoManifestPin)
	if err != nil {
		return err
	}
	pin := archive.Hash(pinBytes)

	manifestFile, err := readBounded(manifestPath, 8192)
	if err != nil {
		return err
	}
	var fixture struct {
		Manifest archive.Manifest `json:"manifest"`
	}
	if err := json.Unmarshal(manifestFile, &fixture); err != nil {
		return err
	}
	manifest := fixture.Manifest
	if err := archive.VerifyManifest(manifest, pin); err != nil {
		return err
	}

	data, err := readBounded(rowPath, pirRecordBytes)
	if err != nil {
		return err
	}
	depth := manifest.ProofDepth()
	width := archive.RowSize + sha256.Size*depth
	if len(data) != pirRecordBytes ||
		!bytes.Equal(data[width:], make([]byte, pirRecordBytes-width)) {

		return errors.New("invalid padded PIR record")
	}
	proof := archive.Proof{
		Index:    uint32(index),
		Siblings: make([]archive.Hash, depth),
	}
	for i := range proof.Siblings {
		start := archive.RowSize + i*sha256.Size
		copy(proof.Siblings[i][:], data[start:start+sha256.Size])
	}
	row := archive.ProvenRow{Data: data[:archive.RowSize], Proof: proof}
	// The fixture's known present native witness program ends in 0x0c.
	var script [22]byte
	script[1], script[21] = 20, 12
	entry, err := archive.VerifyDirectory(manifest, pin, script[:], row)
	if err != nil {
		return err
	}

	row.Proof.Siblings[0][0] ^= 0x80
	_, err = archive.VerifyDirectory(manifest, pin, script[:], row)
	if !errors.Is(err, archive.ErrProof) {
		return fmt.Errorf("mutated proof did not return ErrProof: %v", err)
	}
	first, count := entry.PageRange()
	return json.NewEncoder(os.Stdout).Encode(result{
		ManifestPin:             demoManifestPin,
		DirectoryIndex:          uint32(index),
		EventCount:              entry.EventCount(),
		FirstPageIndex:          first,
		PageCount:               count,
		ProofSiblings:           depth,
		TamperedSiblingRejected: true,
	})
}

func readBounded(path string, maxSize int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("oversize fixture input %s", path)
	}
	return data, nil
}
