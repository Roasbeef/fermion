// The provechain command proves mainnet's header chain from genesis to the
// pinned tip. It proves one step per epoch, and each step verifies the
// receipt before it. The last receipt covers the whole chain.
//
// A run can stop at any point and continue later. Each receipt is verified
// and written to disk, and then its step is logged. A resumed run verifies
// the last logged receipt again before it continues from it.
//
// With -tree it proves the epochs on their own and joins the receipts in a
// tree instead, so workers can run in parallel. See tree.go.
//
// With -verify it checks a final receipt the way a client would, against
// the pinned image IDs and the genesis state. A tree's receipt also needs
// -join-image. If the tree does not cover the whole chain, give the same
// -first-epoch and -epochs as when it was proved.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/roasbeef/fermion/chainproof"
	"github.com/roasbeef/fermion/chainproof/join"
	"github.com/roasbeef/go-zkvm/host"
)

// fileHeaders is the number of headers in one bulk header file.
const fileHeaders = 100_000

// step is one line of the log.
type step struct {
	Step          int
	FirstHeight   uint32
	LastHeight    uint32
	JournalBytes  int
	UserCycles    uint64
	Segments      uint32
	ProveSeconds  float64
	StepSeconds   float64
	ReceiptBytes  int
	ReceiptSHA256 string
	Finished      time.Time
}

// pins is the part of chain.json that the final state has to equal. The
// chain command computed it natively.
type pins struct {
	GenesisHash   string `json:"genesis_hash"`
	HeadersSHA256 string `json:"headers_sha256"`
	TipHeight     uint32 `json:"tip_height"`
	TipHash       string `json:"tip_hash"`
	Work          string `json:"chainwork"`
	StateDigest   string `json:"state_digest"`
}

// planned is the input and the expected journal of one step.
type planned struct {
	first, last uint32
	headers     []byte
	journal     []byte
}

func main() {
	lib := flag.String("lib", "", "go-zkvm host library")
	guestPath := flag.String("guest", "", "packaged step guest")
	data := flag.String("data", "", "directory of bulk header files")
	chain := flag.String("chain", "chain.json", "receipt of the native run")
	image := flag.String("image", "", "pinned image ID")
	out := flag.String("out", "", "directory for the receipts and the log")
	limit := flag.Int("steps", 0, "stop after this many steps in total, or 0 for all")
	verifyPath := flag.String("verify", "", "verify a final receipt and exit")
	tree := flag.Bool("tree", false, "prove the epochs in parallel and join them")
	joinGuestPath := flag.String("join-guest", "", "packaged join guest, for -tree")
	joinImage := flag.String("join-image", "", "pinned image ID of the join guest")
	worker := flag.Int("worker", 0, "this worker's number, from 0, for -tree")
	workers := flag.Int("workers", 1, "number of workers, for -tree")
	firstEpoch := flag.Int("first-epoch", 0, "first epoch of the tree")
	epochs := flag.Int("epochs", 0, "number of epochs in the tree, or 0 for all")
	badJoins := flag.Bool("reject", false, "after -tree, try joins without their receipts")
	flag.Parse()

	// A development-mode receipt carries no proof. Refuse to make or
	// accept one.
	if mode := os.Getenv("RISC0_DEV_MODE"); mode != "" && mode != "0" {
		log.Fatal("RISC0_DEV_MODE is set: unset it or set it to 0")
	}
	raw, err := hex.DecodeString(*image)
	if err != nil || len(raw) != 32 {
		log.Fatal("-image has to be a 32-byte image ID in hex")
	}
	id := [32]byte(raw)
	images := join.Images{Step: id}
	if *joinImage != "" {
		raw, err := hex.DecodeString(*joinImage)
		if err != nil || len(raw) != 32 {
			log.Fatal("-join-image has to be a 32-byte image ID in hex")
		}
		images.Join = [32]byte(raw)
	}
	var pinned pins
	encoded, err := os.ReadFile(*chain)
	check(err)
	check(json.Unmarshal(encoded, &pinned))
	headers := load(*data, &pinned)
	start, ok := chainproof.Genesis(headers[:chainproof.HeaderSize])
	if !ok || display(start.Tip) != pinned.GenesisHash {
		log.Fatal("the first header is not mainnet genesis")
	}
	client, err := host.New(host.WithLibraryPath(*lib))
	check(err)
	defer client.Close()

	if *verifyPath != "" {
		receipt, err := os.ReadFile(*verifyPath)
		check(err)
		root := *image
		if *joinImage != "" {
			root = *joinImage
		}
		began := time.Now()
		journal := verify(client, root, receipt)
		elapsed := time.Since(began)
		var end chainproof.State
		if *joinImage != "" {
			// The native run gives the state that the tree starts from
			// and the journal its root has to hold.
			total := int(pinned.TipHeight)/chainproof.EpochBlocks + 1
			if *epochs == 0 {
				*epochs = total - *firstEpoch
			}
			if *epochs < 2 || *firstEpoch < 0 || *firstEpoch+*epochs > total {
				log.Fatalf("the chain has %d epochs, and a tree needs two", total)
			}
			nodes, first := planTree(
				images, &start, headers, pinned.TipHeight, *firstEpoch, *epochs,
			)
			// This is enough. The checks after it are the ones that a
			// client without the headers would make.
			if !bytes.Equal(journal, nodes[len(nodes)-1].journal) {
				log.Fatal("the journal is not the one the native run gives")
			}
			end, ok = join.Verify(journal, images, first)
			if !ok {
				log.Fatal("the journal does not name the pinned images and start")
			}
			if *firstEpoch == 0 && *epochs == total {
				checkEnd(&end, &pinned)
			}
		} else {
			end = checkFinal(journal, id, start.Digest(), &pinned)
		}
		fmt.Printf("verified image=%s height=%d tip=%s work=%x bytes=%d verify_seconds=%.6f\n",
			root, end.Height, display(end.Tip), end.Work, len(receipt), elapsed.Seconds())
		return
	}

	guest, err := os.ReadFile(*guestPath)
	check(err)
	computed, err := client.ComputeImageID(guest)
	check(err)
	if computed != *image {
		log.Fatalf("the guest has image ID %s, not %s", computed, *image)
	}

	if *tree {
		runTree(client, guest, *joinGuestPath, images, *image, *joinImage,
			&start, headers, &pinned, *out, *worker, *workers,
			*firstEpoch, *epochs, *badJoins)
		return
	}

	// Run the whole chain natively first, so nothing is proved for a chain
	// the rules reject.
	steps := plan(id, &start, headers, pinned.TipHeight)
	checkFinal(steps[len(steps)-1].journal, id, start.Digest(), &pinned)
	check(os.MkdirAll(*out, 0o755))
	logPath := filepath.Join(*out, "steps.jsonl")
	done := resume(client, *image, *out, logPath, steps)
	count := len(steps)
	if *limit > 0 {
		count = min(count, *limit)
	}
	log.Printf("%d steps planned, %d already proved, stopping after %d",
		len(steps), done, count)

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	check(err)
	defer logFile.Close()
	for n := done; n < count; n++ {
		began := time.Now()
		next := &steps[n]
		prior, mode := start.Encode(nil), uint32(0)
		var assumptions []host.AssumptionReceipt
		if n > 0 {
			prior, mode = steps[n-1].journal, 1
			previous, err := os.ReadFile(receiptPath(*out, n-1))
			check(err)
			assumptions = []host.AssumptionReceipt{previous}
		}
		stdin := input(mode, id, prior, next.headers)
		run, err := client.Execute(host.ExecuteRequest{
			GuestBinary: guest, Stdin: stdin, Assumptions: assumptions,
		})
		check(err)
		if !bytes.Equal(run.Journal, next.journal) {
			log.Fatalf("step %d: the guest's journal differs from the native one", n)
		}
		proveBegan := time.Now()
		proof, err := client.Prove(host.ProveRequest{
			GuestBinary: guest, Stdin: stdin, Assumptions: assumptions,
		}, host.WithReceiptKind(host.ReceiptKindSuccinct))
		check(err)
		proved := time.Since(proveBegan)
		if !bytes.Equal(verify(client, *image, proof.Receipt), next.journal) {
			log.Fatalf("step %d: the receipt holds another journal", n)
		}
		writeFile(receiptPath(*out, n), proof.Receipt)
		sum := sha256.Sum256(proof.Receipt)
		line, err := json.Marshal(step{
			Step: n, FirstHeight: next.first, LastHeight: next.last,
			JournalBytes: len(next.journal),
			UserCycles:   run.SessionRows, Segments: run.SegmentCount,
			ProveSeconds: proved.Seconds(), StepSeconds: time.Since(began).Seconds(),
			ReceiptBytes: len(proof.Receipt), ReceiptSHA256: hex.EncodeToString(sum[:]),
			Finished: time.Now().UTC(),
		})
		check(err)
		_, err = logFile.Write(append(line, '\n'))
		check(err)
		check(logFile.Sync())
		// A resumed run reads only the last logged receipt.
		if n > 0 {
			check(os.Remove(receiptPath(*out, n-1)))
		}
		if n%10 == 0 || n == count-1 {
			log.Printf("step %d of %d: height %d, proved in %.2f s",
				n+1, len(steps), next.last, proved.Seconds())
		}
	}
	if count == len(steps) {
		receipt, err := os.ReadFile(receiptPath(*out, count-1))
		check(err)
		checkFinal(verify(client, *image, receipt), id, start.Digest(), &pinned)
		log.Printf("the whole chain is proved: %s", receiptPath(*out, count-1))
	}
}

// plan computes every step's input and journal natively. The first step
// ends with the first epoch, so it has one header fewer: genesis is the
// starting state.
func plan(id [32]byte, start *chainproof.State, headers []byte, tip uint32) []planned {
	var steps []planned
	for first := uint32(1); first <= tip; {
		last := min(first-first%chainproof.EpochBlocks+chainproof.EpochBlocks-1, tip)
		run := headers[int(first)*chainproof.HeaderSize : int(last+1)*chainproof.HeaderSize]
		var journal []byte
		var ok bool
		if len(steps) == 0 {
			journal, ok = chainproof.CheckFirst(id, start.Encode(nil), run)
		} else {
			journal, ok = chainproof.CheckNext(id, steps[len(steps)-1].journal, run)
		}
		if !ok {
			log.Fatalf("the native statement rejects heights %d to %d", first, last)
		}
		steps = append(steps, planned{first, last, run, journal})
		first = last + 1
	}
	return steps
}

// resume returns how many steps are already proved. It verifies the last
// logged receipt. A torn last line, from a crash during a write, is dropped
// and its step is proved again.
func resume(
	client *host.Client, image, out, logPath string, steps []planned,
) int {

	contents, err := os.ReadFile(logPath)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	check(err)
	whole := contents[:bytes.LastIndexByte(contents, '\n')+1]
	if len(whole) != len(contents) {
		log.Printf("dropping a torn line of %d bytes", len(contents)-len(whole))
		check(os.Truncate(logPath, int64(len(whole))))
	}
	done := 0
	var last step
	for lines := bufio.NewScanner(bytes.NewReader(whole)); lines.Scan(); done++ {
		var entry step
		check(json.Unmarshal(lines.Bytes(), &entry))
		if done >= len(steps) || entry.Step != done ||
			entry.FirstHeight != steps[done].first ||
			entry.LastHeight != steps[done].last {

			log.Fatalf("log line %d does not match the plan", done)
		}
		last = entry
	}
	if done == 0 {
		return 0
	}
	receipt, err := os.ReadFile(receiptPath(out, done-1))
	check(err)
	sum := sha256.Sum256(receipt)
	if hex.EncodeToString(sum[:]) != last.ReceiptSHA256 {
		log.Fatal("the last receipt is not the one the log records")
	}
	if !bytes.Equal(verify(client, image, receipt), steps[done-1].journal) {
		log.Fatal("the last receipt holds another journal")
	}
	return done
}

// checkFinal checks a final journal against the pinned image and genesis
// state, then its ending state against the native run.
func checkFinal(
	journal []byte, image, start [32]byte, pinned *pins,
) chainproof.State {

	end, ok := chainproof.VerifyStepJournal(journal, image, start)
	if !ok {
		log.Fatal("the journal does not name the pinned image and genesis")
	}
	checkEnd(&end, pinned)
	return end
}

// checkEnd compares an ending state with the native run's.
func checkEnd(end *chainproof.State, pinned *pins) {
	digest := end.Digest()
	if end.Height != pinned.TipHeight || display(end.Tip) != pinned.TipHash ||
		hex.EncodeToString(end.Work[:]) != pinned.Work ||
		hex.EncodeToString(digest[:]) != pinned.StateDigest {

		log.Fatalf("the journal ends at %d, %s", end.Height, display(end.Tip))
	}
}

// runTree checks the inputs of a tree run, proves this worker's share and,
// for the worker that proves the root, checks the root.
func runTree(
	client *host.Client, guest []byte, joinGuestPath string,
	images join.Images, stepImage, joinImage string,
	genesis *chainproof.State, headers []byte, pinned *pins, out string,
	worker, workers, firstEpoch, epochs int, badJoins bool,
) {

	if worker < 0 || worker >= workers {
		log.Fatal("-worker has to be from 0 to -workers less one")
	}
	if firstEpoch < 0 {
		log.Fatal("-first-epoch cannot be negative")
	}
	joinGuest, err := os.ReadFile(joinGuestPath)
	check(err)
	computed, err := client.ComputeImageID(joinGuest)
	check(err)
	if computed != joinImage {
		log.Fatalf("the join guest has image ID %s, not %s", computed, joinImage)
	}
	total := int(pinned.TipHeight)/chainproof.EpochBlocks + 1
	if epochs == 0 {
		epochs = total - firstEpoch
	}
	if epochs < 1 || firstEpoch+epochs > total {
		log.Fatalf("the chain has only %d epochs", total)
	}
	nodes, start := planTree(
		images, genesis, headers, pinned.TipHeight, firstEpoch, epochs,
	)
	c := &treeConfig{
		client: client, stepGuest: guest, joinGuest: joinGuest,
		images: images, stepImage: stepImage, joinImage: joinImage,
		out: out, worker: worker, workers: workers,
		childTimeoutSeconds: 3600,
	}
	log.Printf("worker %d of %d: %d epochs and %d joins in the tree",
		worker, workers, epochs, len(nodes)-epochs)
	root := proveTree(c, nodes)
	if root.index%workers != worker {
		return
	}
	journal := verify(client, c.image(root), c.readChild(root))
	if root.left == nil {
		log.Print("one epoch needs no join")
		return
	}
	end, ok := join.Verify(journal, images, start)
	if !ok {
		log.Fatal("the root does not name the pinned images and start")
	}
	if firstEpoch == 0 && epochs == total {
		checkEnd(&end, pinned)
		log.Print("the whole chain is proved as a tree")
	}
	if badJoins {
		rejectBadJoins(c, root)
	}
	log.Printf("root: %s, height %d", c.path(root), end.Height)
}

// verify checks a succinct receipt and returns the journal it holds.
func verify(client *host.Client, image string, receipt []byte) []byte {
	result, err := client.Verify(host.VerifyRequest{ImageID: image, Receipt: receipt})
	check(err)
	if !result.Verified || result.ReceiptKind != host.ReceiptKindSuccinct {
		log.Fatalf("unexpected verification result: %+v", result)
	}
	return result.Journal
}

// input encodes what the step guest reads. Mode zero is a first step and
// mode one continues from an earlier journal.
func input(mode uint32, image [32]byte, prior, headers []byte) []byte {
	data := binary.LittleEndian.AppendUint32(nil, mode)
	data = binary.LittleEndian.AppendUint32(data, uint32(len(prior)))
	data = binary.LittleEndian.AppendUint32(
		data, uint32(len(headers)/chainproof.HeaderSize),
	)
	return slices.Concat(data, image[:], prior, headers)
}

// load reads the headers from genesis to the tip and checks their hash.
func load(dir string, pinned *pins) []byte {
	need := (int(pinned.TipHeight) + 1) * chainproof.HeaderSize
	headers := make([]byte, 0, need)
	for first := 0; len(headers) < need; first += fileHeaders {
		raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("headers-%d.bin", first)))
		check(err)
		want := min(fileHeaders*chainproof.HeaderSize, need-len(headers))
		if len(raw) < want {
			log.Fatalf("headers-%d.bin is too short", first)
		}
		headers = append(headers, raw[:want]...)
	}
	sum := sha256.Sum256(headers)
	if hex.EncodeToString(sum[:]) != pinned.HeadersSHA256 {
		log.Fatal("the header files differ from the native run's")
	}
	return headers
}

func receiptPath(out string, n int) string {
	return filepath.Join(out, fmt.Sprintf("step-%03d.receipt", n))
}

// writeFile replaces a file so that a crash leaves the old one or the new
// one, never a partial one.
func writeFile(path string, data []byte) {
	f, err := os.Create(path + ".tmp")
	check(err)
	_, err = f.Write(data)
	check(err)
	check(f.Sync())
	check(f.Close())
	check(os.Rename(path+".tmp", path))
	dir, err := os.Open(filepath.Dir(path))
	check(err)
	check(dir.Sync())
	check(dir.Close())
}

// display returns a hash in the byte order block explorers print.
func display(hash [32]byte) string {
	slices.Reverse(hash[:])
	return hex.EncodeToString(hash[:])
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
