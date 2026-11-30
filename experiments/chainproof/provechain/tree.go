package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// A tree run proves every epoch on its own, from a starting state computed
// natively, and joins the receipts in pairs. Level zero holds the epochs. A
// node without a partner moves up a level unchanged.
//
// Each worker runs this same plan and proves the nodes assigned to it. It
// waits for a child another worker is proving to appear as a file. The
// workers share only the output directory, so they can share one GPU or
// each have their own. Finished nodes are verified and skipped, so a
// stopped worker can run again.

// node is one proof in the tree. Its journal is known before it is proved.
type node struct {
	level, index int
	first, last  uint32
	journal      []byte
	start        []byte // The starting state of an epoch.
	headers      []byte // The headers of an epoch.
	left, right  *node  // The children of a join.
}

// nodeRun is one line of a worker's log.
type nodeRun struct {
	Level         int
	Index         int
	FirstHeight   uint32
	LastHeight    uint32
	UserCycles    uint64
	Segments      uint32
	WaitSeconds   float64
	ProveSeconds  float64
	NodeSeconds   float64
	ReceiptBytes  int
	ReceiptSHA256 string
	Started       time.Time
	Finished      time.Time
}

type treeConfig struct {
	client              *host.Client
	stepGuest           []byte
	joinGuest           []byte
	images              join.Images
	stepImage           string
	joinImage           string
	out                 string
	worker, workers     int
	childTimeoutSeconds int
}

// planTree computes every node's journal natively. It returns the nodes in
// order, level by level, with the root last, and the digest of the state
// the tree starts from.
func planTree(
	images join.Images, genesis *chainproof.State, headers []byte,
	tip uint32, firstEpoch, epochs int,
) ([]*node, [32]byte) {

	state := *genesis
	var start [32]byte
	var level, all []*node
	epoch := 0
	for first := uint32(1); first <= tip && epoch < firstEpoch+epochs; epoch++ {
		last := min(first-first%chainproof.EpochBlocks+chainproof.EpochBlocks-1, tip)
		run := headers[int(first)*chainproof.HeaderSize : int(last+1)*chainproof.HeaderSize]
		encoded := state.Encode(nil)
		if epoch == firstEpoch {
			start = state.Digest()
		}
		if epoch >= firstEpoch {
			journal, ok := chainproof.CheckFirst(images.Step, encoded, run)
			if !ok {
				log.Fatalf("the native statement rejects heights %d to %d", first, last)
			}
			level = append(level, &node{
				index: len(level), first: first, last: last,
				journal: journal, start: encoded, headers: run,
			})
		}
		if !state.Extend(run) {
			log.Fatalf("the native statement rejects heights %d to %d", first, last)
		}
		first = last + 1
	}
	if len(level) != epochs {
		log.Fatalf("the chain has %d of the %d epochs asked for", len(level), epochs)
	}
	all = append(all, level...)
	for depth := 1; len(level) > 1; depth++ {
		var up []*node
		for i := 0; i < len(level); i += 2 {
			if i+1 == len(level) {
				up = append(up, level[i])
				continue
			}
			left, right := level[i], level[i+1]
			journal, _, ok := join.Check(images, left.journal, right.journal)
			if !ok {
				log.Fatalf("heights %d to %d do not join", left.first, right.last)
			}
			n := &node{
				level: depth, index: i / 2, first: left.first, last: right.last,
				journal: journal, left: left, right: right,
			}
			up = append(up, n)
			all = append(all, n)
		}
		level = up
	}
	return all, start
}

// path is where a node's receipt goes.
func (c *treeConfig) path(n *node) string {
	return filepath.Join(c.out, fmt.Sprintf("node-%d-%03d.receipt", n.level, n.index))
}

// image is the guest whose receipt proves a node.
func (c *treeConfig) image(n *node) string {
	if n.left == nil {
		return c.stepImage
	}
	return c.joinImage
}

// readChild waits for a child's receipt. It verifies a receipt's journal
// before using it, since another worker made it.
func (c *treeConfig) readChild(n *node) []byte {
	deadline := time.Now().Add(time.Duration(c.childTimeoutSeconds) * time.Second)
	for {
		receipt, err := os.ReadFile(c.path(n))
		if err == nil {
			if !bytes.Equal(verify(c.client, c.image(n), receipt), n.journal) {
				log.Fatalf("%s holds another journal", c.path(n))
			}
			return receipt
		}
		if !errors.Is(err, fs.ErrNotExist) {
			check(err)
		}
		if time.Now().After(deadline) {
			log.Fatalf("no receipt appeared at %s", c.path(n))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// proveTree proves this worker's share of the nodes and returns the root.
func proveTree(c *treeConfig, nodes []*node) *node {
	check(os.MkdirAll(c.out, 0o755))
	logFile, err := os.OpenFile(
		filepath.Join(c.out, fmt.Sprintf("worker-%d.jsonl", c.worker)),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644,
	)
	check(err)
	defer logFile.Close()
	for _, n := range nodes {
		if n.index%c.workers != c.worker {
			continue
		}
		if _, err := os.Stat(c.path(n)); err == nil {
			c.readChild(n)
			continue
		}
		began := time.Now()
		guest, stdin := c.stepGuest, []byte(nil)
		var assumptions []host.AssumptionReceipt
		if n.left == nil {
			stdin = input(0, c.images.Step, n.start, n.headers)
		} else {
			guest = c.joinGuest
			stdin = joinInput(c.images, n.left.journal, n.right.journal)
			assumptions = []host.AssumptionReceipt{
				c.readChild(n.left), c.readChild(n.right),
			}
		}
		waited := time.Since(began)
		run, err := c.client.Execute(host.ExecuteRequest{
			GuestBinary: guest, Stdin: stdin, Assumptions: assumptions,
		})
		check(err)
		if !bytes.Equal(run.Journal, n.journal) {
			log.Fatalf("%s: the guest's journal differs from the native one", c.path(n))
		}
		proveBegan := time.Now()
		proof, err := c.client.Prove(host.ProveRequest{
			GuestBinary: guest, Stdin: stdin, Assumptions: assumptions,
		}, host.WithReceiptKind(host.ReceiptKindSuccinct))
		check(err)
		proved := time.Since(proveBegan)
		if !bytes.Equal(verify(c.client, c.image(n), proof.Receipt), n.journal) {
			log.Fatalf("%s: the receipt holds another journal", c.path(n))
		}
		writeFile(c.path(n), proof.Receipt)
		sum := sha256.Sum256(proof.Receipt)
		line, err := json.Marshal(nodeRun{
			Level: n.level, Index: n.index,
			FirstHeight: n.first, LastHeight: n.last,
			UserCycles: run.SessionRows, Segments: run.SegmentCount,
			WaitSeconds: waited.Seconds(), ProveSeconds: proved.Seconds(),
			NodeSeconds:  time.Since(began).Seconds(),
			ReceiptBytes: len(proof.Receipt), ReceiptSHA256: hex.EncodeToString(sum[:]),
			Started: began.UTC(), Finished: time.Now().UTC(),
		})
		check(err)
		_, err = logFile.Write(append(line, '\n'))
		check(err)
		check(logFile.Sync())
		log.Printf("level %d node %d: heights %d to %d, proved in %.2f s",
			n.level, n.index, n.first, n.last, proved.Seconds())
	}
	return nodes[len(nodes)-1]
}

// rejectBadJoins checks that a join cannot be proved without both of its
// children's receipts. Each input passes the native checks, so only a
// missing receipt can stop it.
func rejectBadJoins(c *treeConfig, n *node) {
	left, right := c.readChild(n.left), c.readChild(n.right)
	stdin := joinInput(c.images, n.left.journal, n.right.journal)
	for name, assumptions := range map[string][]host.AssumptionReceipt{
		"no receipts":         nil,
		"no right receipt":    {left},
		"no left receipt":     {right},
		"the left one twice":  {left, left},
		"the right one twice": {right, right},
	} {
		_, err := c.client.Execute(host.ExecuteRequest{
			GuestBinary: c.joinGuest, Stdin: stdin, Assumptions: assumptions,
		})
		var hostErr *host.HostError
		if !errors.As(err, &hostErr) || hostErr.Code != "execute_failed" ||
			!bytes.Contains([]byte(hostErr.Message),
				[]byte("no receipt found to resolve assumption")) {

			log.Fatalf("join with %s: want an unresolved assumption, got %v", name, err)
		}
		log.Printf("join with %s: refused", name)
	}
}

// joinInput encodes what the join guest reads.
func joinInput(images join.Images, left, right []byte) []byte {
	data := binary.LittleEndian.AppendUint32(nil, uint32(len(left)))
	data = binary.LittleEndian.AppendUint32(data, uint32(len(right)))
	return slices.Concat(data, images.Step[:], images.Join[:], left, right)
}
