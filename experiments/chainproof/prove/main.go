// The prover runs the epoch guest through go-zkvm's host library, writes a
// succinct receipt and records what the run cost. With -verify it checks a
// stored receipt against a pinned image ID in a fresh process, and confirms
// that an altered journal field or image ID is rejected.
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
	"runtime"
	"syscall"
	"time"

	"github.com/roasbeef/fermion/chainproof"
	"github.com/roasbeef/go-zkvm/host"
)

// measurement is the receipt of one proving run. The script that calls the
// prover supplies the fields this process cannot observe.
type measurement struct {
	Statement        string
	FirstHeight      int
	LastHeight       int
	Headers          int
	Journal          string
	ImageID          string
	GuestSHA256      string
	ReceiptSHA256    string
	ReceiptKind      string
	ReceiptEncoding  string
	ReceiptBytes     int
	SealBytes        uint64
	UserCycles       uint64
	Segments         uint32
	ExecuteSeconds   float64
	ProveSeconds     float64
	UserCyclesPerSec float64
	PeakRSSBytes     int64
	VerifySeconds    float64
	Prover           string
	Device           string
	Machine          string
	OS               string
	// Threads is the number of logical CPUs on the host.
	Threads int
	// DevMode is always false: the command refuses to run in development
	// mode and requires a succinct receipt.
	DevMode           bool
	GoZKVM            string
	RISCZero          string
	TinyGo            string
	HostLibrarySHA256 string
	RejectedClaims    []string
	// RejectedImageID is always true: the command exits before writing
	// a measurement if another image ID verifies.
	RejectedImageID    bool
	RejectedFixtureRun string
}

// claimFields names each journal field and its first byte.
var claimFields = []struct {
	name   string
	offset int
}{
	{"parent hash", 0},
	{"last block hash", 32},
	{"compact target", 64},
	{"header count", 68},
	{"block hash root", 72},
}

func main() {
	lib := flag.String("lib", "", "go-zkvm host library")
	guestPath := flag.String("guest", "", "packaged guest binary")
	fixture := flag.String("fixture", "testdata/epoch-484-headers.bin", "epoch headers")
	receiptPath := flag.String("receipt", "", "receipt path")
	out := flag.String("out", "", "measurement path")
	verifyOnly := flag.Bool("verify", false, "verify a stored receipt and exit")
	image := flag.String("image", "", "expected image ID, for -verify")
	device := flag.String("device", "", "device the prover ran on")
	machine := flag.String("machine", "", "machine description")
	osName := flag.String("os", "", "operating system description")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	risc0 := flag.String("risc0", "", "RISC Zero fork revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	flag.Parse()

	// A development-mode receipt carries no proof. Refuse to measure one.
	if mode := os.Getenv("RISC0_DEV_MODE"); mode != "" && mode != "0" {
		log.Fatal("RISC0_DEV_MODE is set: unset it or set it to 0")
	}
	headers, err := os.ReadFile(*fixture)
	check(err)
	native, ok := chainproof.CheckRun(headers)
	if !ok {
		log.Fatal("the native statement rejects the fixture")
	}
	journal := native[:]
	client, err := host.New(host.WithLibraryPath(*lib))
	check(err)
	defer client.Close()

	if *verifyOnly {
		receipt, err := os.ReadFile(*receiptPath)
		check(err)
		start := time.Now()
		verify(client, *image, receipt, journal)
		elapsed := time.Since(start)
		rejectAlteredClaims(client, *image, receipt, journal)
		fmt.Printf("verified image=%s bytes=%d verify_seconds=%.6f\n",
			*image, len(receipt), elapsed.Seconds())
		return
	}

	guest, err := os.ReadFile(*guestPath)
	check(err)
	imageID, err := client.ComputeImageID(guest)
	check(err)
	start := time.Now()
	run, err := client.Execute(host.ExecuteRequest{GuestBinary: guest, Stdin: headers})
	check(err)
	executed := time.Since(start)
	if run.ImageID != imageID || !bytes.Equal(run.Journal, journal) {
		log.Fatalf("guest execution differs from the native statement: %+v", run)
	}

	// The failure case: one changed nonce byte must halt the guest with
	// no journal before anything is proved.
	bad := bytes.Clone(headers)
	bad[1000*chainproof.HeaderSize+76] ^= 1
	rejected, err := client.Execute(host.ExecuteRequest{GuestBinary: guest, Stdin: bad})
	check(err)
	if len(rejected.Journal) != 0 || rejected.ExitCode != "Halted(1)" {
		log.Fatalf("the guest accepted a changed nonce: %+v", rejected)
	}

	start = time.Now()
	proof, err := client.Prove(host.ProveRequest{GuestBinary: guest, Stdin: headers},
		host.WithReceiptKind(host.ReceiptKindSuccinct))
	check(err)
	proved := time.Since(start)

	start = time.Now()
	verify(client, imageID, proof.Receipt, journal)
	verified := time.Since(start)
	claims := rejectAlteredClaims(client, imageID, proof.Receipt, journal)
	check(os.WriteFile(*receiptPath, proof.Receipt, 0o644))

	var usage syscall.Rusage
	check(syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	peak := int64(usage.Maxrss)
	if runtime.GOOS != "darwin" {
		// Linux reports kibibytes where Darwin reports bytes.
		peak *= 1024
	}
	library, err := os.ReadFile(*lib)
	check(err)
	result := measurement{
		Statement:          "linked headers at one compact target, with a Merkle root",
		FirstHeight:        975_744,
		LastHeight:         977_759,
		Headers:            len(headers) / chainproof.HeaderSize,
		Journal:            hex.EncodeToString(journal),
		ImageID:            imageID,
		GuestSHA256:        digest(guest),
		ReceiptSHA256:      digest(proof.Receipt),
		ReceiptKind:        string(proof.ReceiptKind),
		ReceiptEncoding:    proof.ReceiptEncoding,
		ReceiptBytes:       len(proof.Receipt),
		SealBytes:          proof.SealBytes,
		UserCycles:         run.SessionRows,
		Segments:           run.SegmentCount,
		ExecuteSeconds:     executed.Seconds(),
		ProveSeconds:       proved.Seconds(),
		UserCyclesPerSec:   float64(run.SessionRows) / proved.Seconds(),
		PeakRSSBytes:       peak,
		VerifySeconds:      verified.Seconds(),
		Prover:             proof.ProverName,
		Device:             *device,
		Machine:            *machine,
		OS:                 *osName,
		Threads:            runtime.NumCPU(),
		GoZKVM:             *zkvm,
		RISCZero:           *risc0,
		TinyGo:             *tinygo,
		HostLibrarySHA256:  digest(library),
		RejectedClaims:     claims,
		RejectedImageID:    true,
		RejectedFixtureRun: rejected.ExitCode,
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	check(os.WriteFile(*out, append(encoded, '\n'), 0o644))
	fmt.Printf("image=%s cycles=%d segments=%d prove_seconds=%.1f "+
		"cycles_per_second=%.0f receipt_bytes=%d verify_seconds=%.4f\n",
		imageID, run.SessionRows, run.SegmentCount, proved.Seconds(),
		result.UserCyclesPerSec, len(proof.Receipt), verified.Seconds())
}

// verify checks a succinct receipt against the image ID and the journal.
func verify(client *host.Client, image string, receipt, journal []byte) {
	result, err := client.Verify(host.VerifyRequest{
		ImageID: image, Receipt: receipt, ExpectedJournal: journal,
	})
	check(err)
	if !result.Verified || result.ReceiptKind != host.ReceiptKindSuccinct ||
		!bytes.Equal(result.Journal, journal) {
		log.Fatalf("unexpected verification result: %+v", result)
	}
}

// rejectAlteredClaims confirms that the verifier rejects an expected
// journal that differs in any field, and another image ID. It returns the
// names of the fields it altered.
func rejectAlteredClaims(client *host.Client, image string, receipt, journal []byte) []string {
	var names []string
	var hostErr *host.HostError
	for _, field := range claimFields {
		altered := bytes.Clone(journal)
		altered[field.offset] ^= 1
		_, err := client.Verify(host.VerifyRequest{
			ImageID: image, Receipt: receipt, ExpectedJournal: altered,
		})
		if !errors.As(err, &hostErr) || hostErr.Code != "journal_mismatch" {
			log.Fatalf("an altered %s verified: %v", field.name, err)
		}
		names = append(names, field.name)
	}
	other := "00" + image[2:]
	if other == image {
		other = "01" + image[2:]
	}
	_, err := client.Verify(host.VerifyRequest{
		ImageID: other, Receipt: receipt, ExpectedJournal: journal,
	})
	if !errors.As(err, &hostErr) || hostErr.Code != "verify_failed" {
		log.Fatalf("another image ID verified: %v", err)
	}
	return names
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
