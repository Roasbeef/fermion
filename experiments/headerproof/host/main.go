package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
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

	"github.com/roasbeef/fermion/headerproof"
	"github.com/roasbeef/go-zkvm/host"
)

// Independent known-answer vector in public journal order.
const expectedJournal = "4254434d41494e31ff7d00000f7e0000" +
	"4b0360d834a330ec7833e30e1f523ee05a0793361e29a73421964f9800000000" +
	"b1512b4bf8173b4b007e007e007e0000" +
	"c95d90b989c2400f844c15c26057f1deb6b704af4eae479b7c3ffe9700000000" +
	"207b3b6b137e00006ad8001d" +
	"0e03136298549ff77ea4254ed62e3bd062c06870901de55cbb3a39bfc07f953f"

// measurement is the receipt of one proving run. The script that calls the
// host supplies the fields this process cannot observe.
type measurement struct {
	DateUTC          string   `json:"date_utc"`
	ImageID          string   `json:"image_id"`
	GuestSHA256      string   `json:"guest_r0bf_sha256"`
	ReceiptSHA256    string   `json:"receipt_sha256"`
	ReceiptEncoding  string   `json:"receipt_encoding"`
	ReceiptKind      string   `json:"receipt_kind"`
	ReceiptBytes     int      `json:"serialized_receipt_including_journal_bytes"`
	SealBytes        uint64   `json:"seal_bytes"`
	JournalBytes     int      `json:"embedded_journal_bytes"`
	WithJournalBytes int      `json:"receipt_with_separately_sent_journal_bytes"`
	RawHeaderBytes   int      `json:"raw_interval_header_bytes"`
	UserCycles       uint64   `json:"user_cycles"`
	Segments         uint32   `json:"segments"`
	ExecuteMS        float64  `json:"execute_ms"`
	ProveSeconds     float64  `json:"prove_seconds"`
	PeakRSSKiB       int64    `json:"prove_process_peak_rss_kib"`
	VerifyMS         float64  `json:"verify_ms"`
	CPU              string   `json:"cpu"`
	OS               string   `json:"os"`
	Threads          int      `json:"threads"`
	Device           string   `json:"device"`
	DevMode          bool     `json:"dev_mode"`
	Backend          string   `json:"prover_backend"`
	TinyGo           string   `json:"tinygo_version"`
	GoZKVM           string   `json:"go_zkvm_commit"`
	RISCZero         string   `json:"risc_zero_fork_commit"`
	LibrarySHA256    string   `json:"prover_library_sha256"`
	RejectedWitness  []string `json:"guest_rejected_invalid_witnesses"`
	RejectedClaims   []string `json:"verifier_rejected_modified_claims"`
}

func main() {
	out := flag.String("out", "", "measurement path")
	device := flag.String("device", "", "device the prover ran on")
	machine := flag.String("machine", "", "machine description")
	osName := flag.String("os", "", "operating system description")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	risc0 := flag.String("risc0", "", "RISC Zero fork revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	flag.Parse()
	args := flag.Args()

	// A development-mode receipt carries no proof. Refuse to measure one.
	if mode := os.Getenv("RISC0_DEV_MODE"); mode != "" && mode != "0" {
		log.Fatal("RISC0_DEV_MODE is set: unset it or set it to 0")
	}
	if len(args) == 4 && args[0] == "verify" {
		client, err := host.New(host.WithLibraryPath(args[1]))
		check(err)
		defer client.Close()
		receipt, err := os.ReadFile(args[3])
		check(err)
		expected, err := hex.DecodeString(expectedJournal)
		check(err)
		start := time.Now()
		result := verify(client, args[2], receipt, expected)
		elapsed := time.Since(start)
		checkClaimBinding(client, args[2], receipt, expected)
		fmt.Printf("verified kind=%s bytes=%d verify_elapsed=%s\n",
			result.ReceiptKind, len(receipt), elapsed)
		return
	}
	if len(args) != 4 {
		log.Fatal("usage: headerproof [flags] HOST_LIBRARY GUEST_BINARY HEX_FIXTURE RECEIPT; " +
			"headerproof verify HOST_LIBRARY EXPECTED_IMAGE_ID RECEIPT")
	}
	client, err := host.New(host.WithLibraryPath(args[0]))
	check(err)
	defer client.Close()
	guest, err := os.ReadFile(args[1])
	check(err)
	fixture, err := os.ReadFile(args[2])
	check(err)
	headers, err := hex.DecodeString(string(bytes.Join(bytes.Fields(fixture), nil)))
	check(err)
	if len(headers) != headerproof.WitnessSize-16 {
		log.Fatalf("unexpected header fixture size: %d", len(headers))
	}
	expected, err := hex.DecodeString(expectedJournal)
	check(err)
	witness := append(bytes.Clone(expected[48:64]), headers...)
	native, ok := headerproof.ProveInterval(witness)
	if !ok || !bytes.Equal(native[:], expected) {
		log.Fatalf("native journal mismatch: %x", native)
	}

	image, err := client.ComputeImageID(guest)
	check(err)
	request := host.ExecuteRequest{GuestBinary: guest, Stdin: witness}
	start := time.Now()
	result, err := client.Execute(request)
	check(err)
	executeElapsed := time.Since(start)
	if result.ImageID != image || !bytes.Equal(result.Journal, expected) {
		log.Fatalf("guest execution mismatch: %+v", result)
	}
	fmt.Printf("image=%s cycles=%d segments=%d execute_elapsed=%s\n",
		image, result.SessionRows, result.SegmentCount, executeElapsed)
	fmt.Printf("journal=%x work=%d bits=%08x\n", expected,
		binary.LittleEndian.Uint64(expected[96:104]),
		binary.LittleEndian.Uint32(expected[104:108]))

	var witnesses []string
	for _, change := range []struct {
		name   string
		offset int
		value  []byte
	}{
		{"parent substitution", 16 + 11*80 + 4, []byte{0xff}},
		{"retarget substitution", 16 + 11*80 + 72, []byte{0xff, 0xff}},
		{"median-time-past", 16 + 11*80 + 68, []byte{1, 0, 0, 0}},
		{"future timestamp", 4, []byte{1, 0, 0, 0}},
		{"invalid proof of work", 16 + 11*80 + 76, []byte{0, 0, 0, 0}},
		{"chainwork overflow", 8, []byte{255, 255, 255, 255, 255, 255, 255, 255}},
	} {
		invalid := bytes.Clone(witness)
		copy(invalid[change.offset:], change.value)
		if _, ok := headerproof.ProveInterval(invalid); ok {
			log.Fatalf("native execution accepted %s", change.name)
		}
		rejected, err := client.Execute(host.ExecuteRequest{GuestBinary: guest, Stdin: invalid})
		check(err)
		if len(rejected.Journal) != 0 || rejected.ExitCode != "Halted(1)" {
			log.Fatalf("guest execution failed to reject %s: %+v", change.name, rejected)
		}
		fmt.Printf("execution rejected %s: %s\n", change.name, rejected.ExitCode)
		witnesses = append(witnesses, change.name)
	}

	start = time.Now()
	proof, err := client.Prove(host.ProveRequest{GuestBinary: guest, Stdin: witness},
		host.WithReceiptKind(host.ReceiptKindSuccinct))
	check(err)
	proveElapsed := time.Since(start)

	start = time.Now()
	verify(client, image, proof.Receipt, expected)
	verifyElapsed := time.Since(start)
	claims := checkClaimBinding(client, image, proof.Receipt, expected)
	check(os.WriteFile(args[3], proof.Receipt, 0600))
	var usage syscall.Rusage
	check(syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	peak := int64(usage.Maxrss)
	if runtime.GOOS == "darwin" {
		// Darwin reports bytes where Linux reports kibibytes.
		peak /= 1024
	}
	fmt.Printf(
		"receipt_kind=%s receipt_encoding=%s backend=%s receipt_bytes=%d seal_bytes=%d journal_bytes=%d receipt_plus_journal_bytes=%d raw_headers_bytes=%d peak_rss_kib=%d prove_elapsed=%s verify_elapsed=%s\n",
		proof.ReceiptKind, proof.ReceiptEncoding, proof.ProverName,
		len(proof.Receipt), proof.SealBytes, len(expected), len(proof.Receipt)+len(expected),
		headerproof.Count*headerproof.HeaderSize, peak, proveElapsed, verifyElapsed,
	)
	if *out == "" {
		return
	}
	library, err := os.ReadFile(args[0])
	check(err)
	encoded, err := json.MarshalIndent(measurement{
		DateUTC:          time.Now().UTC().Format(time.DateOnly),
		ImageID:          image,
		GuestSHA256:      digest(guest),
		ReceiptSHA256:    digest(proof.Receipt),
		ReceiptEncoding:  proof.ReceiptEncoding,
		ReceiptKind:      string(proof.ReceiptKind),
		ReceiptBytes:     len(proof.Receipt),
		SealBytes:        proof.SealBytes,
		JournalBytes:     len(expected),
		WithJournalBytes: len(proof.Receipt) + len(expected),
		RawHeaderBytes:   headerproof.Count * headerproof.HeaderSize,
		UserCycles:       result.SessionRows,
		Segments:         result.SegmentCount,
		ExecuteMS:        float64(executeElapsed) / float64(time.Millisecond),
		ProveSeconds:     proveElapsed.Seconds(),
		PeakRSSKiB:       peak,
		VerifyMS:         float64(verifyElapsed) / float64(time.Millisecond),
		CPU:              *machine,
		OS:               *osName,
		Threads:          runtime.NumCPU(),
		Device:           *device,
		Backend:          proof.ProverName,
		TinyGo:           *tinygo,
		GoZKVM:           *zkvm,
		RISCZero:         *risc0,
		LibrarySHA256:    digest(library),
		RejectedWitness:  witnesses,
		RejectedClaims:   claims,
	}, "", "  ")
	check(err)
	check(os.WriteFile(*out, append(encoded, '\n'), 0o644))
}

// checkClaimBinding confirms that the verifier rejects an expected journal
// that differs in any field, and another image ID. It returns the names of
// the claims it altered.
func checkClaimBinding(client *host.Client, image string, receipt, expected []byte) []string {
	var names []string
	verifyRequest := host.VerifyRequest{
		ImageID: image, Receipt: receipt, ExpectedJournal: expected,
	}
	for _, change := range []struct {
		name   string
		offset int
	}{
		{"anchor hash", 16},
		{"prior epoch start time", 48},
		{"timestamp upper bound", 52},
		{"prior chainwork", 56},
		{"ending hash", 64},
		{"ending chainwork", 96},
		{"ordered commitment", 108},
	} {
		mutated := bytes.Clone(expected)
		mutated[change.offset] ^= 1
		verifyRequest.ExpectedJournal = mutated
		_, err := client.Verify(verifyRequest)
		var hostErr *host.HostError
		if !errors.As(err, &hostErr) || hostErr.Code != "journal_mismatch" {
			log.Fatalf("expected journal mismatch for altered %s, got %v", change.name, err)
		}
		fmt.Printf("verification rejected altered %s\n", change.name)
		names = append(names, change.name)
	}
	verifyRequest.ExpectedJournal = expected
	verifyRequest.ImageID = "00" + image[2:]
	if verifyRequest.ImageID == image {
		verifyRequest.ImageID = "01" + image[2:]
	}
	_, err := client.Verify(verifyRequest)
	var hostErr *host.HostError
	if !errors.As(err, &hostErr) || hostErr.Code != "verify_failed" {
		log.Fatalf("expected verification failure for wrong image, got %v", err)
	}
	fmt.Println("verification rejected alternate image")
	return append(names, "alternate image")
}

func verify(client *host.Client, image string, receipt, expected []byte) *host.VerifyResult {
	result, err := client.Verify(host.VerifyRequest{
		ImageID: image, Receipt: receipt, ExpectedJournal: expected,
	})
	check(err)
	if !result.Verified || result.ReceiptKind != host.ReceiptKindSuccinct ||
		!bytes.Equal(result.Journal, expected) {
		log.Fatalf("unexpected receipt verification result: %+v", result)
	}
	return result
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
