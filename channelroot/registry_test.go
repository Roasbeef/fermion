package channelroot

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/btcsuite/btcd/chainhash/v2"

	"github.com/roasbeef/fermion/utxoproof"
)

func TestOpenClosedOmittedAndFork(t *testing.T) {
	f := newFixture(t)
	named := f.messages[:2]
	beforeScope := makeScope(t, f.previous, named)
	before := buildFixture(t, f, beforeScope, named, f.before)
	closedScope := makeScope(t, f.closing, named)
	closed := buildFixture(t, f, closedScope, named, f.after)
	forkScope := makeScope(t, f.fork, named)
	fork := buildFixture(t, f, forkScope, named, f.forkTree)
	completeScope := makeScope(t, f.closing, f.messages)
	complete := buildFixture(t, f, completeScope, f.messages, f.after)

	for _, step := range []struct {
		name     string
		reg      *Registry
		open     [3]bool
		wantRoot string
	}{
		{"before", before, [3]bool{true, true, false}, "3e7356e0bc37dff4c0dc21965fe6983d6454b3ab80f682379e83458dd0b6c3e9"},
		{"closed", closed, [3]bool{true, false, false}, "902166f3884873f940a1580d387bd15429cecb4294e2ae632e74b6a8c266796d"},
		{"fork", fork, [3]bool{true, true, false}, "b500b51ba0384094015579f95af0f9c9db1da1cd77cef5af881cd40cc3a57af5"},
		{"supplemented", complete, [3]bool{true, false, true}, "e1ea2d3a7b8951aa8f9f07f07e4dcdee8ccb15d285c683afa53ea23acdcaf0ef"},
	} {
		manifest := step.reg.Manifest()
		root := manifest.Root()
		if root != digest(t, step.wantRoot) {
			t.Fatalf("%s manifest root %x", step.name, root)
		}
		t.Logf("%s height=%d tip=%s corpus=%x utxo=%x root=%x", step.name, manifest.Scope.NextHeight-1,
			manifest.Scope.Tip, manifest.Scope.CorpusRoot, manifest.Scope.Root, root)
		for i, want := range step.open {
			proof, ok := step.reg.Prove(f.outpoints[i])
			if ok != want {
				t.Fatalf("%s: want openness %v for output %d, got %v", step.name, want, i, ok)
			}
			if !ok {
				continue
			}
			wireProof, err := proof.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := ParseMembership(wireProof)
			if err != nil {
				t.Fatal(err)
			}
			entry, err := Verify(manifest, root, f.outpoints[i], decoded)
			if err != nil || entry.Value != uint64(100_000+i) || entry.SCID != uint64(fundingHeight)<<40|1<<16|uint64(i) {
				t.Fatalf("%s: bad verified entry %v: %v", step.name, entry, err)
			}
		}
	}

	closedProof, err := f.after.Open(f.outpoints[1]).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	openProof, err := f.before.Open(f.outpoints[1]).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("funding UTXO membership=%d bytes, absence=%d bytes, close state transition=%d bytes",
		len(openProof), len(closedProof), f.transitionBytes)
	if _, err := Build(closedScope, named, f.source, f.evidence(f.forkTree)); !errors.Is(err, ErrFunding) {
		t.Fatalf("accepted same-height fork funding evidence: %v", err)
	}
	if _, err := Build(closedScope, f.messages, f.source, f.evidence(f.after)); !errors.Is(err, ErrScope) {
		t.Fatalf("accepted scope substitution: %v", err)
	}
	wrong, _ := fork.Prove(f.outpoints[0])
	if _, err := Verify(fork.Manifest(), closed.Manifest().Root(), f.outpoints[0], wrong); !errors.Is(err, ErrProof) {
		t.Fatalf("accepted proof on competing tip: %v", err)
	}
	reordered := [][]byte{named[1], named[0], named[0]}
	reg := buildFixture(t, f, beforeScope, reordered, f.before)
	if reg.Manifest().Root() != before.Manifest().Root() {
		t.Fatal("regossip duplicate or arrival order changed root")
	}
}

func TestRejectUnverifiedGossipAndFunding(t *testing.T) {
	f := newFixture(t)
	msg := bytes.Clone(f.messages[0])
	for i := range 4 {
		msg[2+64*i] ^= 1
		input := [][]byte{msg}
		if _, err := Build(makeScope(t, f.previous, input), input, f.source, f.evidence(f.before)); !errors.Is(err, ErrAnnouncement) {
			t.Fatalf("accepted invalid signature %d: %v", i, err)
		}
		msg[2+64*i] ^= 1
	}

	otherNodes := f.keys[2]
	otherNodes[2], otherNodes[3] = f.keys[0][2], f.keys[0][3]
	scid := uint64(fundingHeight)<<40 | 1<<16
	conflict := [][]byte{f.messages[0], signedAnnouncement(f.genesis, scid, otherNodes)}
	if _, err := Build(makeScope(t, f.previous, conflict), conflict, f.source, f.evidence(f.before)); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepted conflicting signed metadata: %v", err)
	}
	wrongScript := [][]byte{signedAnnouncement(f.genesis, scid, f.keys[2])}
	if _, err := Build(makeScope(t, f.previous, wrongScript), wrongScript, f.source, f.evidence(f.before)); !errors.Is(err, ErrFunding) {
		t.Fatalf("accepted nonmatching BOLT 3 script: %v", err)
	}

	corpus := f.messages[:2]
	scope := makeScope(t, f.previous, corpus)
	missing := func(uint64) (FundingEvidence, error) { return FundingEvidence{}, ErrFunding }
	if _, err := Build(scope, corpus, f.source, missing); !errors.Is(err, ErrFunding) {
		t.Fatalf("treated missing evidence as closed: %v", err)
	}
	badMetadata := func(tip chainhash.Hash, height uint32) (AcceptedBlock, error) {
		block, err := f.source(tip, height)
		block.TxCount++
		return block, err
	}
	if _, err := Build(scope, corpus, badMetadata, f.evidence(f.before)); !errors.Is(err, ErrFunding) {
		t.Fatalf("accepted substituted transaction count: %v", err)
	}
	scope.NextHeight--
	if _, err := Build(scope, corpus, f.source, f.evidence(f.before)); !errors.Is(err, ErrAnnouncement) {
		t.Fatalf("accepted fewer than six confirmations: %v", err)
	}
}

func TestMembershipRejectsMutations(t *testing.T) {
	f := newFixture(t)
	scope := makeScope(t, f.previous, f.messages)
	reg := buildFixture(t, f, scope, f.messages, f.before)
	for _, outpoint := range f.outpoints {
		proof, ok := reg.Prove(outpoint)
		if !ok || len(proof.Siblings) != 2 {
			t.Fatal("want two levels with one padding leaf")
		}
		manifest := reg.Manifest()
		pin := manifest.Root()
		if _, err := Verify(manifest, pin, outpoint, proof); err != nil {
			t.Fatal(err)
		}
		proof.Siblings[0][0] ^= 1
		if _, err := Verify(manifest, pin, outpoint, proof); !errors.Is(err, ErrProof) {
			t.Fatalf("accepted altered branch: %v", err)
		}
		data, err := proof.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseMembership(append(data, 0)); !errors.Is(err, ErrProof) {
			t.Fatalf("accepted trailing byte: %v", err)
		}
	}
}

func BenchmarkRootAfterClose(b *testing.B) {
	f := newFixture(b)
	named := f.messages[:2]
	scope := makeScope(b, f.closing, named)
	source := f.evidence(f.after)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Build(scope, named, f.source, source); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRegistryProofVerification(b *testing.B) {
	f := newFixture(b)
	scope := makeScope(b, f.previous, f.messages)
	reg := buildFixture(b, f, scope, f.messages, f.before)
	point := f.outpoints[0]
	proof, ok := reg.Prove(point)
	if !ok {
		b.Fatal("proof missing")
	}
	raw, err := proof.MarshalBinary()
	if err != nil {
		b.Fatal(err)
	}
	manifest := reg.Manifest()
	root := manifest.Root()
	b.ReportAllocs()
	for b.Loop() {
		proof, err := ParseMembership(raw)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := Verify(manifest, root, point, proof); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(raw)), "proof-bytes")
}

func BenchmarkFundingEvidenceVerification(b *testing.B) {
	f := newFixture(b)
	scope := makeScope(b, f.closing, f.messages[:2])
	ann, err := parseAnnouncement(f.messages[1], scope)
	if err != nil {
		b.Fatal(err)
	}
	evidence, err := f.evidence(f.after)(ann.scid)
	if err != nil {
		b.Fatal(err)
	}
	raw, err := evidence.UTXO.MarshalBinary()
	if err != nil {
		b.Fatal(err)
	}
	source := func(uint64) (FundingEvidence, error) { return evidence, nil }
	b.ReportAllocs()
	for b.Loop() {
		if _, open, err := confirmFunding(scope, ann, f.source, source); err != nil || open {
			b.Fatalf("funding check: open=%t err=%v", open, err)
		}
	}
	b.ReportMetric(float64(len(evidence.Body.Transaction)), "tx-bytes")
	b.ReportMetric(float64(32*len(evidence.Body.Siblings)), "branch-bytes")
	b.ReportMetric(float64(len(raw)), "utxo-proof-bytes")
}

func makeScope(t testing.TB, checkpoint utxoproof.Checkpoint, corpus [][]byte) Scope {
	t.Helper()
	root, err := CorpusCommitment(corpus)
	if err != nil {
		t.Fatal(err)
	}
	return Scope{Checkpoint: checkpoint, CorpusRoot: root}
}

func buildFixture(t testing.TB, f fixture, scope Scope, corpus [][]byte, tree utxoproof.Tree) *Registry {
	t.Helper()
	reg, err := Build(scope, corpus, f.source, f.evidence(tree))
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func digest(t testing.TB, text string) Hash {
	t.Helper()
	data, err := hex.DecodeString(text)
	if err != nil || len(data) != 32 {
		t.Fatalf("invalid fixture digest %q: %v", text, err)
	}
	return Hash(data)
}

func FuzzMembershipEncoding(f *testing.F) {
	encoded, err := (Membership{Index: 7, Siblings: []Hash{{1}, {2}}}).MarshalBinary()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(encoded)
	f.Add([]byte(nil))
	f.Fuzz(func(t *testing.T, raw []byte) {
		proof, err := ParseMembership(raw)
		if err != nil {
			return
		}
		reencoded, err := proof.MarshalBinary()
		if err != nil || !bytes.Equal(raw, reencoded) {
			t.Fatalf("successful parse did not preserve canonical bytes: %v", err)
		}
	})
}
