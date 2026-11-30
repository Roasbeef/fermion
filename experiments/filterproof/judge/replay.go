package main

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"

	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

// event is a receive or a spend of one output, in one block.
type event struct {
	block int
	at    wire.OutPoint
	spend bool
}

// wallet is a set of scripts taken from the chain, plus some that appear
// nowhere.
type wallet struct {
	profile string
	scripts map[scriptID][]byte
	absent  [][]byte

	// old are the outputs the wallet already had before the window. An
	// earlier scan would have found them.
	old map[wire.OutPoint]scriptID

	// truth is every receive and spend, from btcd's parse of the full
	// blocks. It does not use a filter.
	truth map[event]struct{}

	// late, if it is not zero, is imported after block lateAt.
	late   scriptID
	lateAt int
}

// result is what one wallet did with one filter.
type result struct {
	found map[event]struct{}

	// scanned counts filters tested, so a second pass counts again.
	scanned     int
	filterBytes int

	// blocks counts each block the wallet fetched once, even when a
	// later pass used it again. falseBlocks held none of its events. Of
	// those, linked blocks spent another output of a transaction that
	// paid the wallet, so the match was no accident.
	blocks, falseBlocks, linkedBlocks int
	falseBytes                        int
}

// missed counts events the wallet did not find. It fails if the wallet
// found one that is not there.
func (w *wallet) missed(r *result) (receives, spends int, err error) {
	for e := range w.truth {
		if _, ok := r.found[e]; ok {
			continue
		}
		if e.spend {
			spends++
		} else {
			receives++
		}
	}
	for e := range r.found {
		if _, ok := w.truth[e]; !ok {
			return 0, 0, fmt.Errorf("%w: found %v in block %d",
				errMismatch, e.at, e.block)
		}
	}

	return receives, spends, nil
}

// source returns the filter a wallet gets for a block. Tests use it to
// serve one that leaves an element out.
type source func(i int, f filter) []byte

func honest(blocks []*block) source {
	return func(i int, f filter) []byte { return blocks[i].filters[f] }
}

// scan is a wallet's state as it goes through the blocks in order.
type scan struct {
	blocks []*block
	serve  source
	filter filter

	scripts map[scriptID][]byte
	unspent map[wire.OutPoint]scriptID
	fetched map[int]struct{}
	out     result
}

// pass tests the filters of the blocks in a range and scans each block
// that matches.
func (s *scan) pass(from, to int, absent [][]byte) error {
	for i := from; i < to; i++ {
		b := s.blocks[i]
		raw := s.serve(i, s.filter)
		s.out.scanned++
		s.out.filterBytes += len(raw)
		f, err := gcs.FromNBytes(builder.DefaultP, builder.DefaultM, raw)
		if err != nil {
			return err
		}
		items := slices.Concat(absent, slices.Collect(maps.Values(s.scripts)))
		for at := range s.unspent {
			switch s.filter {
			case outpoints:
				items = append(items, binary.LittleEndian.AppendUint32(
					bytes.Clone(at.Hash[:]), at.Index,
				))
			case txids, outsideTxids:
				items = append(items, bytes.Clone(at.Hash[:]))
			}
		}
		hit, err := f.MatchAny(builder.DeriveKey(&b.hash), items)
		if err != nil {
			return err
		}
		if hit {
			s.read(i)
		}
	}

	return nil
}

// read scans a full block. It follows the outputs it finds, so it sees
// one that is spent later in the same block.
func (s *scan) read(i int) {
	s.fetched[i] = struct{}{}
	for _, r := range s.blocks[i].records {
		if r.spend {
			if _, ok := s.unspent[r.at]; ok {
				delete(s.unspent, r.at)
				s.out.found[event{i, r.at, true}] = struct{}{}
			}
		} else if _, ok := s.scripts[r.script]; ok {
			s.unspent[r.at] = r.script
			s.out.found[event{i, r.at, false}] = struct{}{}
		}
	}
}

// run scans the window in order. If a script is imported late, a second
// pass over the earlier blocks looks for that script and the spends of its
// outputs before the scan goes on.
func (w *wallet) run(blocks []*block, f filter, serve source) (*result, error) {
	fetched := map[int]struct{}{}
	start := func(has func(scriptID) bool) *scan {
		s := &scan{
			blocks: blocks, serve: serve, filter: f,
			scripts: map[scriptID][]byte{},
			unspent: map[wire.OutPoint]scriptID{}, fetched: fetched,
			out: result{found: map[event]struct{}{}},
		}
		for id, script := range w.scripts {
			if has(id) {
				s.scripts[id] = script
			}
		}
		for at, id := range w.old {
			if has(id) {
				s.unspent[at] = id
			}
		}

		return s
	}
	main := start(func(id scriptID) bool { return w.late == 0 || id != w.late })
	rest := 0
	if w.late != 0 {
		rest = w.lateAt + 1
		if err := main.pass(0, rest, w.absent); err != nil {
			return nil, err
		}
		second := start(func(id scriptID) bool { return id == w.late })
		if err := second.pass(0, rest, nil); err != nil {
			return nil, err
		}
		maps.Copy(main.scripts, second.scripts)
		maps.Copy(main.unspent, second.unspent)
		maps.Copy(main.out.found, second.out.found)
		main.out.scanned += second.out.scanned
		main.out.filterBytes += second.out.filterBytes
	}
	if err := main.pass(rest, len(blocks), w.absent); err != nil {
		return nil, err
	}
	out := &main.out
	w.classify(blocks, f, fetched, out)

	return out, nil
}

// classify sorts the fetched blocks into ones with the wallet's events,
// ones that matched a txid which paid the wallet, and accidents.
func (w *wallet) classify(
	blocks []*block, f filter, fetched map[int]struct{}, out *result,
) {

	real := map[int]bool{}
	for e := range w.truth {
		real[e.block] = true
	}
	paid := map[chainhash.Hash]bool{}
	for at := range w.old {
		paid[at.Hash] = true
	}
	for e := range out.found {
		if !e.spend {
			paid[e.at.Hash] = true
		}
	}
	for i := range fetched {
		out.blocks++
		if real[i] {
			continue
		}
		out.falseBlocks++
		out.falseBytes += blocks[i].bytes
		if f != txids && f != outsideTxids {
			continue
		}
		for _, r := range blocks[i].records {
			if r.spend && paid[r.at.Hash] {
				out.linkedBlocks++
				break
			}
		}
	}
}

// history is what the window shows about one script.
type history struct {
	receives, spends uint32

	// batch is set if a batch payment paid it. sameBlock is set if an
	// output to it was created and spent in one block. quietSpend is set
	// if a block spends from it and does not pay it. early is set if it is
	// paid by the block after which late imports happen.
	batch, sameBlock, quietSpend, early bool
}

// census finds every script's history.
func census(blocks []*block) map[scriptID]history {
	all := map[scriptID]history{}
	for i, b := range blocks {
		made := map[wire.OutPoint]struct{}{}
		pays := map[scriptID]struct{}{}
		for _, r := range b.records {
			if !r.spend {
				made[r.at] = struct{}{}
				pays[r.script] = struct{}{}
			}
		}
		for _, r := range b.records {
			h := all[r.script]
			if r.spend {
				h.spends++
				_, inside := made[r.at]
				_, paid := pays[r.script]
				h.sameBlock = h.sameBlock || inside
				h.quietSpend = h.quietSpend || !paid
			} else {
				h.receives++
				h.batch = h.batch || r.batch
				h.early = h.early || i <= importAfter(len(blocks))
			}
			all[r.script] = h
		}
	}

	return all
}

// profiles are the kinds of wallet in the replay. Each picks scripts whose
// history fits. A busy wallet's scripts each have many events.
var profiles = []struct {
	name string
	fits func(h history) bool
	late bool
}{
	{"ordinary", func(h history) bool { return few(h) && h.receives > 0 }, false},
	{"sweep", func(h history) bool { return few(h) && h.receives > 0 && h.quietSpend }, false},
	{"same block", func(h history) bool { return few(h) && h.sameBlock }, false},
	{"batch", func(h history) bool { return few(h) && h.batch }, false},
	{"late import", func(h history) bool { return few(h) && h.early && h.quietSpend }, true},
	{"busy", func(h history) bool {
		n := h.receives + h.spends
		return h.receives > 0 && n > 20 && n <= 200
	}, false},
}

// importAfter is the index of the block after which late imports happen.
func importAfter(blocks int) int { return blocks / 2 }

func few(h history) bool { return h.receives+h.spends <= 20 }

const (
	walletsEach   = 20
	activeScripts = 20
	absentScripts = 21
)

// pick makes the wallets. The same seed and blocks give the same wallets.
func pick(seed uint64, all map[scriptID]history, blocks int) ([]*wallet, error) {
	ids := slices.SortedFunc(maps.Keys(all), cmp.Compare[scriptID])
	rng := rand.New(rand.NewPCG(seed, 484))
	var out []*wallet
	for _, p := range profiles {
		var fit []scriptID
		for _, id := range ids {
			if p.fits(all[id]) {
				fit = append(fit, id)
			}
		}
		if len(fit) < walletsEach*activeScripts {
			return nil, fmt.Errorf("%w: only %d scripts fit %q",
				errMismatch, len(fit), p.name)
		}
		// A shuffle gives each wallet its own scripts.
		rng.Shuffle(len(fit), func(i, j int) { fit[i], fit[j] = fit[j], fit[i] })
		for n := range walletsEach {
			w := &wallet{
				profile: p.name, scripts: map[scriptID][]byte{},
				old:   map[wire.OutPoint]scriptID{},
				truth: map[event]struct{}{},
			}
			chosen := fit[n*activeScripts : (n+1)*activeScripts]
			for _, id := range chosen {
				w.scripts[id] = nil
			}
			w.absent = randomScripts(rng, absentScripts)
			if p.late {
				w.late, w.lateAt = chosen[0], importAfter(blocks)
			}
			out = append(out, w)
		}
	}

	return out, nil
}

// fill finds each wallet's events and old outputs in the full blocks.
func fill(wallets []*wallet, blocks []*block) {
	owners := map[scriptID][]*wallet{}
	for _, w := range wallets {
		for id := range w.scripts {
			owners[id] = append(owners[id], w)
		}
	}
	for i, b := range blocks {
		for _, r := range b.records {
			for _, w := range owners[r.script] {
				if r.spend {
					made := false
					for j := i; j >= 0 && !made; j-- {
						_, made = w.truth[event{j, r.at, false}]
					}
					if !made {
						w.old[r.at] = r.script
					}
				}
				w.truth[event{i, r.at, r.spend}] = struct{}{}
			}
		}
	}
}
