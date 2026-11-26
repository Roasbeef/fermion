// Command fermion-pir demonstrates authenticated, fixed-shape private reads
// of locator pages using two in-process XOR replicas.
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"sync/atomic"

	"github.com/roasbeef/fermion/archive"
)

const (
	demoDirectories = 17
	demoPageRounds  = 4
	demoEventCount  = 2*archive.EventsPerPage + 2
)

// This known fixture root represents the pin that a wallet obtains outside
// the two serving replicas. The handlers cannot replace it.
var demoPin = archive.Hash{
	0x7a, 0x7b, 0x6a, 0x56, 0xf9, 0x00, 0xed, 0xb0,
	0x7a, 0x09, 0xd1, 0x24, 0x44, 0xe5, 0x09, 0xa4,
	0x42, 0x17, 0xff, 0x78, 0xce, 0x0d, 0x17, 0x9d,
	0x09, 0x4e, 0x03, 0x71, 0x3b, 0xe6, 0x71, 0xdb,
}

type result struct {
	Case     string   `json:"case"`
	Status   string   `json:"status"`
	Locators []string `json:"locators,omitempty"`
	Error    string   `json:"error,omitempty"`
	Budget   budget   `json:"budget"`
}

type report struct {
	Transport       string   `json:"transport"`
	Privacy         string   `json:"privacy_assumption"`
	TrustedRoot     string   `json:"trusted_root"`
	Directories     uint32   `json:"directory_rows"`
	Rows            uint32   `json:"replica_rows"`
	ArchiveRowBytes int      `json:"archive_row_bytes"`
	ProofDepth      int      `json:"proof_siblings_per_row"`
	PrivateRowBytes uint32   `json:"private_row_bytes"`
	ReplicaBytes    uint64   `json:"image_bytes_per_replica"`
	DirectoryRounds int      `json:"directory_rounds"`
	PageRounds      uint32   `json:"page_rounds"`
	Results         []result `json:"results"`
}

func main() {
	if err := demonstrate(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "fermion-pir:", err)
		os.Exit(1)
	}
}

func demonstrate(out io.Writer) error {
	snapshot, present, absent, err := fixture(demoDirectories)
	if err != nil {
		return err
	}
	manifest := snapshot.Manifest()
	if err := archive.VerifyManifest(manifest, demoPin); err != nil {
		return fmt.Errorf("fixture root %x: %w", snapshot.Root(), err)
	}
	domain, peers, err := replicaTable(snapshot)
	if err != nil {
		return err
	}
	directoryRounds := bits.Len32(manifest.DirectoryCount)
	r := report{
		Transport:       "two separate in-process binary handlers",
		Privacy:         "non-colluding operators and separate logs",
		TrustedRoot:     hex.EncodeToString(demoPin[:]),
		Directories:     manifest.DirectoryCount,
		Rows:            domain.Shape.RowCount,
		ArchiveRowBytes: archive.RowSize,
		ProofDepth:      manifest.ProofDepth(),
		PrivateRowBytes: domain.Shape.RowSize,
		ReplicaBytes: uint64(domain.Shape.RowCount) *
			uint64(domain.Shape.RowSize),
		DirectoryRounds: directoryRounds,
		PageRounds:      demoPageRounds,
	}
	for _, sample := range []struct {
		label  string
		script []byte
		want   string
	}{
		{"present", present, "verified"},
		{"absent", absent, "absent"},
		{"corrupt", present, "rejected"},
	} {
		t := transport{domain: domain, peers: peers}
		if sample.label == "corrupt" {
			// Flip a proof byte of the second page.
			round := directoryRounds + 1
			proofOffset := archive.RowSize
			t.peers[0] = flipAnswer(peers[0], round, proofOffset)
		}
		events, found, err := restore(&t, manifest, demoPin,
			sample.script, demoPageRounds)
		res := result{
			Case: sample.label, Status: "absent", Budget: t.budget,
		}
		switch {
		case err != nil:
			if sample.label != "corrupt" ||
				!errors.Is(err, archive.ErrProof) {

				return fmt.Errorf("%s: %w", sample.label, err)
			}
			res.Status = "rejected"
			res.Error = err.Error()
		case found:
			res.Status = "verified"
			for _, event := range events {
				locator := event.Locator.Bytes()
				encoded := hex.EncodeToString(locator[:])
				res.Locators = append(res.Locators, encoded)
			}
		}
		if res.Status != sample.want {
			return fmt.Errorf("%s: got %s, want %s", sample.label,
				res.Status, sample.want)
		}
		r.Results = append(r.Results, res)
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(r)
}

func flipAnswer(peer handler, round, payloadOffset int) handler {
	var calls atomic.Int64
	return func(request []byte) ([]byte, error) {
		invocation := calls.Add(1) - 1
		response, err := peer(request)
		if err == nil && invocation == int64(round) {
			response[frameHeader+payloadOffset] ^= 0x80
		}
		return response, err
	}
}

// fixture uses synthetic scope and transaction identifiers. All even keys
// are present. The absent key falls between two neighbors in the demo.
func fixture(directories int) (*archive.Snapshot, []byte, []byte, error) {
	scope := archive.Scope{
		GenesisHash:    sha256.Sum256([]byte("demo genesis")),
		StopHash:       sha256.Sum256([]byte("demo stop")),
		PriorStateRoot: sha256.Sum256([]byte("demo prior state")),
		HeadersRoot:    sha256.Sum256([]byte("demo headers")),
		StartHeight:    100,
		StopHeight:     200,
	}
	target := directories / 3
	var records []archive.Record
	for i := range directories {
		script := fixtureScript(uint32(2*i + 2))
		count := 1
		if i == target {
			count = demoEventCount
		}
		for j := range count {
			height := scope.StartHeight + uint32(max(0, j-1))
			position := uint64(i) + 1
			locator, err := archive.NewLocator(uint64(height),
				position)
			if err != nil {
				return nil, nil, nil, err
			}
			id := fmt.Sprintf("demo outpoint %d/%d", i, j)
			txID := sha256.Sum256([]byte(id))
			event := archive.Event{
				Locator:  locator,
				Kind:     archive.Receive,
				Outpoint: archive.Outpoint{TxID: txID},
				Value:    1000,
			}
			if j == 1 {
				event.Kind, event.Value = archive.Spend, 0
			}
			records = append(records, archive.Record{
				Script: script, Event: event,
			})
		}
	}
	snapshot, err := archive.Build(scope, records)
	if err != nil {
		return nil, nil, nil, err
	}
	return snapshot, fixtureScript(uint32(2*target + 2)),
		fixtureScript(uint32(2*target + 3)), nil
}

func fixtureScript(key uint32) []byte {
	script := make([]byte, 22)
	script[1] = 20
	binary.BigEndian.PutUint32(script[18:], key)
	return script
}
