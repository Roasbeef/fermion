package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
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

func main() {
	if len(os.Args) == 5 && os.Args[1] == "verify" {
		client, err := host.New(host.WithLibraryPath(os.Args[2]))
		check(err)
		defer client.Close()
		receipt, err := os.ReadFile(os.Args[4])
		check(err)
		expected, err := hex.DecodeString(expectedJournal)
		check(err)
		start := time.Now()
		result := verify(client, os.Args[3], receipt, expected)
		elapsed := time.Since(start)
		checkClaimBinding(client, os.Args[3], receipt, expected)
		fmt.Printf("verified kind=%s bytes=%d verify_elapsed=%s\n",
			result.ReceiptKind, len(receipt), elapsed)
		return
	}
	if len(os.Args) != 5 {
		log.Fatal("usage: headerproof HOST_LIBRARY GUEST_BINARY HEX_FIXTURE RECEIPT; " +
			"headerproof verify HOST_LIBRARY EXPECTED_IMAGE_ID RECEIPT")
	}
	client, err := host.New(host.WithLibraryPath(os.Args[1]))
	check(err)
	defer client.Close()
	guest, err := os.ReadFile(os.Args[2])
	check(err)
	fixture, err := os.ReadFile(os.Args[3])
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
	if result.ImageID != image || !bytes.Equal(result.Journal, expected) {
		log.Fatalf("guest execution mismatch: %+v", result)
	}
	fmt.Printf("image=%s cycles=%d segments=%d execute_elapsed=%s\n",
		image, result.SessionRows, result.SegmentCount, time.Since(start))
	fmt.Printf("journal=%x work=%d bits=%08x\n", expected,
		binary.LittleEndian.Uint64(expected[96:104]),
		binary.LittleEndian.Uint32(expected[104:108]))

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
		result, err := client.Execute(host.ExecuteRequest{GuestBinary: guest, Stdin: invalid})
		check(err)
		if len(result.Journal) != 0 || result.ExitCode != "Halted(1)" {
			log.Fatalf("guest execution failed to reject %s: %+v", change.name, result)
		}
		fmt.Printf("execution rejected %s: %s\n", change.name, result.ExitCode)
	}

	start = time.Now()
	proof, err := client.Prove(host.ProveRequest{GuestBinary: guest, Stdin: witness},
		host.WithReceiptKind(host.ReceiptKindSuccinct))
	check(err)
	proveElapsed := time.Since(start)

	start = time.Now()
	verify(client, image, proof.Receipt, expected)
	verifyElapsed := time.Since(start)
	checkClaimBinding(client, image, proof.Receipt, expected)
	check(os.WriteFile(os.Args[4], proof.Receipt, 0600))
	var usage syscall.Rusage
	check(syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	fmt.Printf(
		"receipt_kind=%s receipt_encoding=%s backend=%s receipt_bytes=%d seal_bytes=%d journal_bytes=%d receipt_plus_journal_bytes=%d raw_headers_bytes=%d peak_rss_kib=%d prove_elapsed=%s verify_elapsed=%s\n",
		proof.ReceiptKind, proof.ReceiptEncoding, proof.ProverName,
		len(proof.Receipt), proof.SealBytes, len(expected), len(proof.Receipt)+len(expected),
		headerproof.Count*headerproof.HeaderSize, usage.Maxrss, proveElapsed, verifyElapsed,
	)
}

func checkClaimBinding(client *host.Client, image string, receipt, expected []byte) {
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

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
