// The compose command proves two header steps and joins them. It proves
// epoch 483 from a pinned anchor, then epoch 484 with the first receipt as
// its predecessor, and records both. It also proves epoch 484 from the same
// state without a predecessor, as the control for what joining costs.
//
// With -verify it checks the joined receipt in a fresh process the way a
// client would: against a pinned image ID and anchor, with no expected
// journal. It also changes each journal field inside the receipt, in every
// place it appears, and confirms that the proof no longer verifies.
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
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/roasbeef/fermion/chainproof"
	"github.com/roasbeef/go-zkvm/host"
)

// The guest's two input modes.
const (
	modeFirst = 0
	modeNext  = 1
)

// proofRun records one proof.
type proofRun struct {
	Name           string
	Predecessor    bool
	FirstHeight    uint32
	LastHeight     uint32
	Journal        string
	JournalBytes   int
	UserCycles     uint64
	Segments       uint32
	ExecuteSeconds float64
	ProveSeconds   float64
	VerifySeconds  float64
	ReceiptKind    string
	ReceiptBytes   int
	SealBytes      uint64
	ReceiptSHA256  string
}

// measurement is the receipt of one run of this command. The script that
// calls it supplies the fields this process cannot observe.
type measurement struct {
	Statement   string
	ImageID     string
	GuestSHA256 string
	AnchorHash  string
	StartDigest string
	Proofs      []proofRun
	// JoinSeconds is the joined proof's time less the control's. Both
	// prove epoch 484 from the same state.
	JoinSeconds float64
	// PeakRSSBytes covers the whole process, so all three proofs.
	PeakRSSBytes int64
	Prover       string
	Device       string
	Machine      string
	OS           string
	Threads      int
	// DevMode is always false: the command refuses to run in development
	// mode and requires succinct receipts.
	DevMode           bool
	GoZKVM            string
	RISCZero          string
	TinyGo            string
	HostLibrarySHA256 string
	// RejectedRuns lists each bad predecessor and how it was refused.
	RejectedRuns   []rejection
	RejectedClaims []string
}

type rejection struct {
	Input  string
	Result string
}

// pins is the part of chain.json a verifier trusts or compares with.
type pins struct {
	TipHeight uint32 `json:"tip_height"`
	TipHash   string `json:"tip_hash"`
	Work      string `json:"chainwork"`
	First     struct {
		Height    uint32 `json:"height"`
		Hash      string `json:"hash"`
		Work      string `json:"chainwork"`
		EpochTime uint32 `json:"epoch_first_timestamp"`
	} `json:"epoch_483_anchor"`
}

func main() {
	lib := flag.String("lib", "", "go-zkvm host library")
	guestPath := flag.String("guest", "", "packaged step guest")
	dir := flag.String("data", ".", "directory holding chain.json and testdata")
	out := flag.String("out", "", "directory for receipts and the measurement")
	verifyOnly := flag.Bool("verify", false, "verify a joined receipt and exit")
	receiptPath := flag.String("receipt", "", "joined receipt, for -verify")
	image := flag.String("image", "", "pinned image ID, for -verify")
	device := flag.String("device", "", "device the prover ran on")
	machine := flag.String("machine", "", "machine description")
	osName := flag.String("os", "", "operating system description")
	zkvm := flag.String("go-zkvm", "", "go-zkvm revision")
	risc0 := flag.String("risc0", "", "RISC Zero fork revision")
	tinygo := flag.String("tinygo", "", "TinyGo version")
	flag.Parse()

	// A development-mode receipt carries no proof. Refuse to make or
	// accept one.
	if mode := os.Getenv("RISC0_DEV_MODE"); mode != "" && mode != "0" {
		log.Fatal("RISC0_DEV_MODE is set: unset it or set it to 0")
	}
	var pinned pins
	check(json.Unmarshal(read(*dir, "chain.json"), &pinned))
	anchor := anchorState(*dir, &pinned)
	client, err := host.New(host.WithLibraryPath(*lib))
	check(err)
	defer client.Close()

	if *verifyOnly {
		receipt, err := os.ReadFile(*receiptPath)
		check(err)
		start := time.Now()
		end := verifyJoined(client, *image, receipt, anchor.Digest(), &pinned)
		elapsed := time.Since(start)
		rejectAltered(client, *image, receipt, anchor.Digest())
		rejectForged(client, *image, receipt)
		fmt.Printf("verified image=%s height=%d tip=%s bytes=%d verify_seconds=%.6f\n",
			*image, end.Height, display(end.Tip), len(receipt), elapsed.Seconds())
		return
	}

	guest, err := os.ReadFile(*guestPath)
	check(err)
	imageID, err := client.ComputeImageID(guest)
	check(err)
	raw, err := hex.DecodeString(imageID)
	check(err)
	id := [32]byte(raw)
	early := read(*dir, "testdata/epoch-483-headers.bin")
	late := read(*dir, "testdata/epoch-484-headers.bin")
	p := prover{client: client, guest: guest, imageID: imageID}

	// Epoch 483 is the first step.
	start := anchor.Encode(nil)
	journal483, ok := chainproof.CheckFirst(id, start, early)
	if !ok {
		log.Fatal("the native statement rejects epoch 483")
	}
	first := p.prove("epoch 483, first step", modeFirst, id, start, early,
		journal483, nil)
	check(os.WriteFile(filepath.Join(*out, "step-483.receipt"), first.receipt, 0o644))

	// Every bad predecessor has to fail before the joined proof starts.
	journal484, ok := chainproof.CheckNext(id, journal483, late)
	if !ok {
		log.Fatal("the native statement rejects epoch 484")
	}
	rejected := p.rejectPredecessors(id, journal483, late, first.receipt)

	// The control proves the same headers from the same state with no
	// predecessor. Its journal names that state as its start.
	middle, ok := chainproof.VerifyStepJournal(journal483, id, anchor.Digest())
	if !ok {
		log.Fatal("the epoch 483 journal does not verify")
	}
	middleStart := middle.Encode(nil)
	controlJournal, ok := chainproof.CheckFirst(id, middleStart, late)
	if !ok {
		log.Fatal("the native statement rejects the control")
	}
	control := p.prove("epoch 484, control without a predecessor", modeFirst,
		id, middleStart, late, controlJournal, nil)
	joined := p.prove("epoch 484, joined to epoch 483", modeNext, id,
		journal483, late, journal484, first.receipt)
	check(os.WriteFile(filepath.Join(*out, "step-484.receipt"), joined.receipt, 0o644))

	end := verifyJoined(client, imageID, joined.receipt, anchor.Digest(), &pinned)
	claims := rejectAltered(client, imageID, joined.receipt, anchor.Digest())

	// The control's receipt is real, but it starts from an unpinned state.
	if _, ok := chainproof.VerifyStepJournal(
		controlJournal, id, anchor.Digest(),
	); ok {
		log.Fatal("the control verified against the anchor")
	}

	var usage syscall.Rusage
	check(syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	peak := int64(usage.Maxrss)
	if runtime.GOOS != "darwin" {
		// Linux reports kibibytes where Darwin reports bytes.
		peak *= 1024
	}
	library, err := os.ReadFile(*lib)
	check(err)
	startDigest := anchor.Digest()
	result := measurement{
		Statement: "header steps joined by receipt verification: link, " +
			"version, retarget, median time past, proof of work, " +
			"chainwork and header commitment",
		ImageID:           imageID,
		GuestSHA256:       digest(guest),
		AnchorHash:        display(anchor.Tip),
		StartDigest:       hex.EncodeToString(startDigest[:]),
		Proofs:            []proofRun{first.run, control.run, joined.run},
		JoinSeconds:       joined.run.ProveSeconds - control.run.ProveSeconds,
		PeakRSSBytes:      peak,
		Prover:            joined.prover,
		Device:            *device,
		Machine:           *machine,
		OS:                *osName,
		Threads:           runtime.NumCPU(),
		GoZKVM:            *zkvm,
		RISCZero:          *risc0,
		TinyGo:            *tinygo,
		HostLibrarySHA256: digest(library),
		RejectedRuns:      rejected,
		RejectedClaims:    claims,
	}
	encoded, err := json.MarshalIndent(result, "", "  ")
	check(err)
	check(os.WriteFile(filepath.Join(*out, "compose.json"), append(encoded, '\n'), 0o644))
	fmt.Printf("image=%s height=%d join_seconds=%.1f\n",
		imageID, end.Height, result.JoinSeconds)
}

type prover struct {
	client  *host.Client
	guest   []byte
	imageID string
}

type proved struct {
	run     proofRun
	receipt []byte
	prover  string
}

// prove executes one input, compares its journal with the native one, then
// proves and verifies it.
func (p *prover) prove(
	name string, mode uint32, image [32]byte, prior, headers, journal,
	predecessor []byte,
) proved {

	stdin := input(mode, image, prior, headers)
	assumptions := receipts(predecessor)
	start := time.Now()
	run, err := p.client.Execute(host.ExecuteRequest{
		GuestBinary: p.guest, Stdin: stdin, Assumptions: assumptions,
	})
	check(err)
	executed := time.Since(start)
	if run.ImageID != p.imageID || !bytes.Equal(run.Journal, journal) {
		log.Fatalf("%s: execution differs from the native statement: %+v", name, run)
	}
	log.Printf("%s: %d user cycles, %d segments, proving", name,
		run.SessionRows, run.SegmentCount)

	start = time.Now()
	proof, err := p.client.Prove(host.ProveRequest{
		GuestBinary: p.guest, Stdin: stdin, Assumptions: assumptions,
	}, host.WithReceiptKind(host.ReceiptKindSuccinct))
	check(err)
	elapsed := time.Since(start)

	start = time.Now()
	got := verify(p.client, p.imageID, proof.Receipt)
	verified := time.Since(start)
	if !bytes.Equal(got, journal) {
		log.Fatalf("%s: the receipt holds another journal", name)
	}
	decoded, ok := chainproof.DecodeStepJournal(journal)
	if !ok {
		log.Fatalf("%s: the journal does not decode", name)
	}
	last := decoded.End.Height
	log.Printf("%s: proved in %.1f s, %d bytes", name, elapsed.Seconds(),
		len(proof.Receipt))
	return proved{
		run: proofRun{
			Name:           name,
			Predecessor:    predecessor != nil,
			FirstHeight:    last + 1 - uint32(len(headers)/chainproof.HeaderSize),
			LastHeight:     last,
			Journal:        hex.EncodeToString(journal),
			JournalBytes:   len(journal),
			UserCycles:     run.SessionRows,
			Segments:       run.SegmentCount,
			ExecuteSeconds: executed.Seconds(),
			ProveSeconds:   elapsed.Seconds(),
			VerifySeconds:  verified.Seconds(),
			ReceiptKind:    string(proof.ReceiptKind),
			ReceiptBytes:   len(proof.Receipt),
			SealBytes:      proof.SealBytes,
			ReceiptSHA256:  digest(proof.Receipt),
		},
		receipt: proof.Receipt,
		prover:  proof.ProverName,
	}
}

// rejectPredecessors executes the second step with predecessors it has to
// refuse. Where the native statement accepts the input, only the missing
// receipt can stop it, and the executor has to say so.
func (p *prover) rejectPredecessors(
	image [32]byte, journal, headers, receipt []byte,
) []rejection {

	const unresolved = "no receipt found to resolve assumption"
	other := image
	other[0] ^= 1
	edit := func(change func(j *chainproof.StepJournal)) []byte {
		j, ok := chainproof.DecodeStepJournal(journal)
		if !ok {
			log.Fatal("the predecessor journal does not decode")
		}
		change(&j)
		return j.Encode()
	}
	var results []rejection
	for _, c := range []struct {
		name     string
		image    [32]byte
		prior    []byte
		receipt  []byte
		headers  []byte
		accepted bool
	}{
		{"no predecessor receipt", image, journal, nil, headers, true},
		{"predecessor and input both name another image", other,
			edit(func(j *chainproof.StepJournal) { j.Image = other }),
			receipt, headers, true},
		{"predecessor with another start", image,
			edit(func(j *chainproof.StepJournal) { j.Start[0] ^= 1 }),
			receipt, headers, true},
		{"predecessor with more chainwork", image,
			edit(func(j *chainproof.StepJournal) { j.End.Work[0] ^= 1 }),
			receipt, headers, true},
		{"only the input names another image", other, journal, receipt,
			headers, false},
		{"headers that skip a block", image, journal, receipt,
			headers[chainproof.HeaderSize:], false},
	} {
		if _, ok := chainproof.CheckNext(c.image, c.prior, c.headers); ok != c.accepted {
			log.Fatalf("%s: the native statement returned %v", c.name, ok)
		}
		run, err := p.client.Execute(host.ExecuteRequest{
			GuestBinary: p.guest,
			Stdin:       input(modeNext, c.image, c.prior, c.headers),
			Assumptions: receipts(c.receipt),
		})
		if c.accepted {
			var hostErr *host.HostError
			if !errors.As(err, &hostErr) || hostErr.Code != "execute_failed" ||
				!strings.Contains(hostErr.Message, unresolved) {

				log.Fatalf("%s: want an unresolved assumption, got %+v, %v",
					c.name, run, err)
			}
			results = append(results, rejection{c.name, unresolved})
			continue
		}
		check(err)
		if len(run.Journal) != 0 || run.ExitCode != "Halted(1)" {
			log.Fatalf("%s: the guest did not halt: %+v", c.name, run)
		}
		results = append(results, rejection{c.name, run.ExitCode})
	}
	return results
}

// input encodes what the step guest reads.
func input(mode uint32, image [32]byte, prior, headers []byte) []byte {
	data := binary.LittleEndian.AppendUint32(nil, mode)
	data = binary.LittleEndian.AppendUint32(data, uint32(len(prior)))
	data = binary.LittleEndian.AppendUint32(
		data, uint32(len(headers)/chainproof.HeaderSize),
	)
	return slices.Concat(data, image[:], prior, headers)
}

func receipts(receipt []byte) []host.AssumptionReceipt {
	if receipt == nil {
		return nil
	}
	return []host.AssumptionReceipt{receipt}
}

// verify checks a succinct receipt against the image ID and returns the
// journal it holds.
func verify(client *host.Client, image string, receipt []byte) []byte {
	result, err := client.Verify(host.VerifyRequest{ImageID: image, Receipt: receipt})
	check(err)
	if !result.Verified || result.ReceiptKind != host.ReceiptKindSuccinct {
		log.Fatalf("unexpected verification result: %+v", result)
	}
	return result.Journal
}

// verifyJoined does what a client does. It verifies the receipt, pins the
// image and the start, and compares the ending state with the known tip.
func verifyJoined(
	client *host.Client, image string, receipt []byte, start [32]byte,
	pinned *pins,
) chainproof.State {

	raw, err := hex.DecodeString(image)
	check(err)
	if len(raw) != 32 {
		log.Fatal("the image ID is not 32 bytes")
	}
	end, ok := chainproof.VerifyStepJournal(
		verify(client, image, receipt), [32]byte(raw), start,
	)
	if !ok {
		log.Fatal("the journal does not name the pinned image and start")
	}
	if end.Height != pinned.TipHeight || display(end.Tip) != pinned.TipHash ||
		hex.EncodeToString(end.Work[:]) != pinned.Work ||
		end.Leaves != 2*chainproof.EpochBlocks {

		log.Fatalf("the journal ends at %d, %s", end.Height, display(end.Tip))
	}
	return end
}

// rejectAltered confirms that another image ID, another pinned start and an
// expected journal with any field changed are all rejected.
func rejectAltered(
	client *host.Client, image string, receipt []byte, start [32]byte,
) []string {

	journal := verify(client, image, receipt)
	raw, err := hex.DecodeString(image)
	check(err)
	other := [32]byte(raw)
	other[0] ^= 1
	var hostErr *host.HostError
	_, err = client.Verify(host.VerifyRequest{
		ImageID: hex.EncodeToString(other[:]), Receipt: receipt,
	})
	if !errors.As(err, &hostErr) || hostErr.Code != "verify_failed" {
		log.Fatalf("another image ID verified: %v", err)
	}
	start[0] ^= 1
	if _, ok := chainproof.VerifyStepJournal(journal, [32]byte(raw), start); ok {
		log.Fatal("another start verified")
	}
	names := []string{"receipt image ID", "pinned start"}
	for _, field := range journalFields(journal) {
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
	return names
}

type journalField struct {
	name   string
	offset int
}

// journalFields names the fields of a step journal and a byte of each.
func journalFields(journal []byte) []journalField {
	end := chainproof.JournalFixedSize
	return []journalField{
		{"journal tag", 0},
		{"journal image ID", len(chainproof.Tag)},
		{"journal starting digest", len(chainproof.Tag) + 32},
		{"tip hash", end},
		{"height", end + 32},
		{"chainwork", end + 36},
		{"last peak", len(journal) - 1},
	}
}

// rejectForged changes one journal field at a time inside the receipt. The
// receipt holds the journal twice, once as the journal and once in the
// claim. Changing both keeps them consistent with each other, but the claim
// then differs from the claim hash the proof outputs. The expected-journal
// checks above run after the proof is verified, so they do not test this.
func rejectForged(client *host.Client, image string, receipt []byte) {
	journal := verify(client, image, receipt)
	if bytes.Count(receipt, journal) != 2 {
		log.Fatalf("the receipt holds the journal %d times, not twice",
			bytes.Count(receipt, journal))
	}
	for _, field := range journalFields(journal) {
		altered := bytes.Clone(journal)
		altered[field.offset] ^= 1
		forged := bytes.ReplaceAll(receipt, journal, altered)
		_, err := client.Verify(host.VerifyRequest{ImageID: image, Receipt: forged})
		var hostErr *host.HostError
		if !errors.As(err, &hostErr) || hostErr.Code != "verify_failed" {
			log.Fatalf("a receipt with a forged %s verified: %v", field.name, err)
		}
		log.Printf("forged %s: %s", field.name, hostErr.Message)
	}
}

// anchorState builds the state before epoch 483 from the pinned values.
func anchorState(dir string, pinned *pins) chainproof.State {
	work, err := hex.DecodeString(pinned.First.Work)
	check(err)
	state, ok := chainproof.Anchor(
		read(dir, "testdata/epoch-483-context.bin"), pinned.First.Height,
		pinned.First.EpochTime, [32]byte(work),
	)
	if !ok || display(state.Tip) != pinned.First.Hash {
		log.Fatal("the context headers do not end at the pinned anchor")
	}
	return state
}

func read(dir, name string) []byte {
	data, err := os.ReadFile(filepath.Join(dir, name))
	check(err)
	return data
}

// display returns a hash in the byte order block explorers print.
func display(hash [32]byte) string {
	slices.Reverse(hash[:])
	return hex.EncodeToString(hash[:])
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
