// The prove command proves filter A, with the sort hint, for some blocks.
// Each proof is one succinct receipt. Nothing here joins receipts or ties
// a block to the header chain.
//
// With -verify it checks the receipts in a directory, as a client would
// that has the blocks: against a pinned image ID and the journals that the
// native code gives. It also changes each field of each journal, in every
// place it appears in the receipt, and requires the proof to fail.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/roasbeef/fermion/filterproof"
	"github.com/roasbeef/go-zkvm/host"
)

// The claim that this command proves.
const (
	kind   = filterproof.Outpoints
	method = filterproof.SortHint
)

type proof struct {
	Block          string
	StrippedBytes  int
	Journal        string
	UserCycles     uint64
	Segments       uint32
	ExecuteSeconds float64
	ProveSeconds   float64
	VerifySeconds  float64
	ReceiptBytes   int
	ReceiptSHA256  string
}

// measurement is what one run of this command writes. The script that
// calls it names the device and the guest.
type measurement struct {
	Guest             string
	GuestSHA256       string
	ImageID           string
	Filter, Method    string
	Device            string
	HostLibrarySHA256 string
	Started           time.Time
	Proofs            []proof
}

func main() {
	lib := flag.String("lib", "", "go-zkvm host library")
	guestPath := flag.String("guest", "", "packaged filter guest")
	label := flag.String("label", "", "name for the guest")
	blocks := flag.String("blocks", "", "directory of NAME.block files without witnesses")
	names := flag.String("names", "small,median,large", "blocks to prove, in order")
	out := flag.String("out", "", "directory for the receipts and proofs.json")
	device := flag.String("device", "", "device the prover runs on")
	verifyDir := flag.String("verify", "", "verify the receipts in this directory and exit")
	image := flag.String("image", "", "pinned image ID")
	flag.Parse()

	// A development-mode receipt carries no proof. Refuse to make or
	// accept one.
	if mode := os.Getenv("RISC0_DEV_MODE"); mode != "" && mode != "0" {
		log.Fatal("RISC0_DEV_MODE is set: unset it or set it to 0")
	}
	if len(*image) != 64 || *blocks == "" || flag.NArg() != 0 {
		log.Fatal("-image and -blocks are required")
	}
	client, err := host.New(host.WithLibraryPath(*lib))
	check(err)
	defer client.Close()
	if *verifyDir != "" {
		verifyAll(client, *verifyDir, *blocks, *image)
		return
	}

	guest, err := os.ReadFile(*guestPath)
	check(err)
	computed, err := client.ComputeImageID(guest)
	check(err)
	if computed != *image {
		log.Fatalf("the guest has image ID %s, not %s", computed, *image)
	}
	library, err := os.ReadFile(*lib)
	check(err)
	check(os.MkdirAll(*out, 0o755))
	m := measurement{
		Guest: *label, GuestSHA256: sum(guest), ImageID: computed,
		Filter: kind.String(), Method: method.String(), Device: *device,
		HostLibrarySHA256: sum(library), Started: time.Now().UTC(),
	}
	for _, name := range strings.Split(*names, ",") {
		p, receipt := prove(client, guest, *image, *blocks, name)
		check(os.WriteFile(
			filepath.Join(*out, name+".receipt"), receipt, 0o644,
		))
		m.Proofs = append(m.Proofs, p)
		log.Printf("%s, %s: %d cycles in %d segments, proved in %.2f s, %d bytes",
			*label, name, p.UserCycles, p.Segments, p.ProveSeconds,
			p.ReceiptBytes)
	}
	encoded, err := json.MarshalIndent(m, "", "  ")
	check(err)
	check(os.WriteFile(
		filepath.Join(*out, "proofs.json"), append(encoded, '\n'), 0o644,
	))
}

// native returns a block's claim and the journal that it has to give.
func native(dir, name string) (*filterproof.Claim, []byte) {
	raw, err := os.ReadFile(filepath.Join(dir, name+".block"))
	check(err)
	claim, ok := filterproof.NewClaim(raw, kind, method)
	if !ok {
		log.Fatalf("no claim for %s", name)
	}
	journal, ok := claim.Check()
	if !ok {
		log.Fatalf("the native check rejects %s", name)
	}

	return &claim, journal[:]
}

// prove runs the guest, stops if it gives another journal than the native
// code, and then proves it.
func prove(
	client *host.Client, guest []byte, image, dir, name string,
) (proof, []byte) {

	claim, journal := native(dir, name)
	input := claim.Input()
	began := time.Now()
	run, err := client.Execute(host.ExecuteRequest{
		GuestBinary: guest, Stdin: input,
	})
	check(err)
	executed := time.Since(began)
	if !bytes.Equal(run.Journal, journal) {
		log.Fatalf("%s: the guest's journal differs from the native one", name)
	}
	began = time.Now()
	result, err := client.Prove(
		host.ProveRequest{GuestBinary: guest, Stdin: input},
		host.WithReceiptKind(host.ReceiptKindSuccinct),
	)
	check(err)
	proved := time.Since(began)
	began = time.Now()
	if !bytes.Equal(verify(client, image, result.Receipt), journal) {
		log.Fatalf("%s: the receipt holds another journal", name)
	}

	return proof{
		Block: name, StrippedBytes: len(claim.Block),
		Journal:    hex.EncodeToString(journal),
		UserCycles: run.SessionRows, Segments: run.SegmentCount,
		ExecuteSeconds: executed.Seconds(), ProveSeconds: proved.Seconds(),
		VerifySeconds: time.Since(began).Seconds(),
		ReceiptBytes:  len(result.Receipt), ReceiptSHA256: sum(result.Receipt),
	}, result.Receipt
}

// verify checks a succinct receipt and returns the journal it holds.
func verify(client *host.Client, image string, receipt []byte) []byte {
	result, err := client.Verify(host.VerifyRequest{
		ImageID: image, Receipt: receipt,
	})
	check(err)
	if !result.Verified || result.ReceiptKind != host.ReceiptKindSuccinct {
		log.Fatalf("unexpected verification result: %+v", result)
	}

	return result.Journal
}

// verifyAll checks every receipt that proofs.json lists.
func verifyAll(client *host.Client, dir, blocks, image string) {
	var m measurement
	encoded, err := os.ReadFile(filepath.Join(dir, "proofs.json"))
	check(err)
	check(json.Unmarshal(encoded, &m))
	if m.ImageID != image || len(m.Proofs) == 0 {
		log.Fatalf("proofs.json has %d proofs for image %s", len(m.Proofs), m.ImageID)
	}
	for _, p := range m.Proofs {
		receipt, err := os.ReadFile(filepath.Join(dir, p.Block+".receipt"))
		check(err)
		_, journal := native(blocks, p.Block)
		if sum(receipt) != p.ReceiptSHA256 ||
			hex.EncodeToString(journal) != p.Journal {

			log.Fatalf("%s: proofs.json is for another receipt or journal", p.Block)
		}
		began := time.Now()
		if !bytes.Equal(verify(client, image, receipt), journal) {
			log.Fatalf("%s: the receipt holds another journal", p.Block)
		}
		elapsed := time.Since(began)
		forged := rejectForged(client, image, receipt, journal)
		fmt.Printf("verified %s, %s: image=%s bytes=%d verify_seconds=%.6f, %d forgeries rejected\n",
			m.Guest, p.Block, image, len(receipt), elapsed.Seconds(), forged)
	}
}

// rejectForged changes the image and each field of the journal. It changes
// every copy of the journal, so that the copies agree and only the proof
// can fail.
func rejectForged(
	client *host.Client, image string, receipt, journal []byte,
) int {

	fields := []struct {
		name string
		at   int
	}{
		{"tag", 0}, {"kind", 8}, {"method", 9}, {"block hash", 10},
		{"end of the block hash", 41}, {"filter hash", 42},
		{"end of the filter hash", filterproof.JournalSize - 1},
	}
	if bytes.Count(receipt, journal) == 0 {
		log.Fatal("the receipt does not hold the journal as bytes")
	}
	for _, field := range fields {
		altered := bytes.Clone(journal)
		altered[field.at] ^= 1
		mustFail(client, image, bytes.ReplaceAll(receipt, journal, altered), field.name)
	}
	first := "0"
	if image[0] == '0' {
		first = "1"
	}
	mustFail(client, first+image[1:], receipt, "image ID")

	return len(fields) + 1
}

// mustFail requires the library to reject the proof, not to fail in some
// other way.
func mustFail(client *host.Client, image string, receipt []byte, name string) {
	_, err := client.Verify(host.VerifyRequest{ImageID: image, Receipt: receipt})
	var hostErr *host.HostError
	if !errors.As(err, &hostErr) || hostErr.Code != "verify_failed" {
		log.Fatalf("a forged %s gives %v", name, err)
	}
}

func sum(data []byte) string {
	hash := sha256.Sum256(data)

	return hex.EncodeToString(hash[:])
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
