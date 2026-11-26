package discovery_test

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/discovery"
	"github.com/roasbeef/fermion/pir/xor"
)

func snapshot(t *testing.T, stop uint32, branch byte) *archive.Snapshot {
	t.Helper()
	scope := archive.Scope{
		GenesisHash: archive.Hash{1},
		StartHeight: 100,
		StopHeight:  stop,
		StopHash:    archive.Hash{branch},
	}
	locator, err := archive.NewLocator(100, 0)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := archive.Build(scope, []archive.Record{{
		Script: []byte{0x51},
		Event: archive.Event{
			Locator:  locator,
			Kind:     archive.Receive,
			Outpoint: archive.Outpoint{TxID: archive.Hash{3}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func observations(s *archive.Snapshot, at time.Time) []discovery.Observation {
	m := s.Manifest()
	advert := discovery.Advertisement{
		Version:     discovery.Version,
		Suite:       discovery.XORRowsWithProofs,
		Manifest:    m,
		RetainUntil: at.Add(time.Hour),
		Domain: xor.Domain{
			SnapshotID: s.Root(),
			TableID:    sha256.Sum256([]byte("fermion-pir/rows-and-proofs/v1")),
			Shape:      xor.Shape{RowCount: m.RowCount, RowSize: archive.RowSize + 32},
		},
	}
	return []discovery.Observation{
		{Endpoint: "alpha", ObservedAt: at, Advert: advert},
		{Endpoint: "beta", ObservedAt: at, Advert: advert},
	}
}

func policy(s *archive.Snapshot) (discovery.Request, discovery.View) {
	now := time.Unix(100000, 0)
	scope := s.Manifest().Scope
	return discovery.Request{
			Scope: scope, Suite: discovery.XORRowsWithProofs,
			FinishBy: now.Add(30 * time.Minute),
		}, discovery.View{
			Now:         now,
			MaxAge:      time.Hour,
			ActiveRoots: map[archive.Scope]archive.Hash{scope: s.Root()},
			Controls: map[discovery.Endpoint]discovery.Control{
				"alpha": {Operator: "operator-a", Domains: []discovery.Authority{"relay-a"}},
				"beta":  {Operator: "operator-b", Domains: []discovery.Authority{"relay-b"}},
			},
		}
}

func TestRequireIndependentReplicas(t *testing.T) {
	s := snapshot(t, 110, 10)
	request, view := policy(s)
	ads := observations(s, view.Now)
	result := discovery.Select(request, view, ads, discovery.Lease{})
	if result.Scan() || result.KeepCurrent() || !result.New().Valid(view) ||
		result.New().Endpoints() != [2]discovery.Endpoint{"alpha", "beta"} ||
		result.New().Manifest() != s.Manifest() || result.New().Domain() != ads[0].Advert.Domain {

		t.Fatalf("wrong admission: %+v", result)
	}
	for _, control := range []discovery.Control{
		{},
		{Operator: "operator-a"},
		{Operator: "operator-b", Domains: []discovery.Authority{"relay-a"}},
		{Operator: "operator-b", Domains: []discovery.Authority{"operator-a"}},
		{Operator: "relay-a"},
	} {
		view.Controls["beta"] = control
		if result.New().Valid(view) {
			t.Errorf("lease survived control change to %+v", control)
		}
		if decision := discovery.Select(request, view, ads, result.New()); !decision.Scan() ||
			decision.KeepCurrent() || decision.New().Valid(view) {

			t.Errorf("overlapping or unknown control %+v: %+v", control, decision)
		}
	}
}

func TestRejectAdvertisements(t *testing.T) {
	s := snapshot(t, 110, 10)
	fork := snapshot(t, 110, 11)
	tests := map[string]func(*discovery.Request, *discovery.View, *[]discovery.Observation){
		"unknown version": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.Version++
		},
		"unsupported advertised suite": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.Suite++
		},
		"unsupported requested suite": func(r *discovery.Request, _ *discovery.View, _ *[]discovery.Observation) {
			r.Suite++
		},
		"wrong manifest root": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.Manifest.RowsRoot[0] ^= 1
			(*ads)[0].Advert.Domain.SnapshotID = (*ads)[0].Advert.Manifest.Root()
		},
		"wrong branch": func(_ *discovery.Request, v *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0] = observations(fork, v.Now)[0]
		},
		"missing pin": func(r *discovery.Request, v *discovery.View, _ *[]discovery.Observation) {
			delete(v.ActiveRoots, r.Scope)
		},
		"wrong table": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.Domain.TableID[0] ^= 1
		},
		"oversized manifest": func(r *discovery.Request, v *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.Manifest.RowCount = archive.MaxRows + 1
			v.ActiveRoots[r.Scope] = (*ads)[0].Advert.Manifest.Root()
		},
		"wrong dimensions": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.Domain.Shape.RowSize++
		},
		"older than freshness limit": func(_ *discovery.Request, v *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].ObservedAt = v.Now.Add(-v.MaxAge)
		},
		"future observation": func(_ *discovery.Request, v *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].ObservedAt = v.Now.Add(time.Second)
		},
		"insufficient retention": func(r *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			(*ads)[0].Advert.RetainUntil = r.FinishBy.Add(-time.Second)
		},
		"conflicting advertisements": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			conflict := (*ads)[0]
			conflict.Advert.Domain.Shape.RowCount++
			*ads = append(*ads, conflict)
		},
		"too many advertisements": func(_ *discovery.Request, _ *discovery.View, ads *[]discovery.Observation) {
			*ads = append(*ads, make([]discovery.Observation, discovery.MaxAdvertisements)...)
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			request, view := policy(s)
			ads := observations(s, view.Now)
			mutate(&request, &view, &ads)
			decision := discovery.Select(request, view, ads, discovery.Lease{})
			if !decision.Scan() || decision.New().Valid(view) || decision.KeepCurrent() {
				t.Fatalf("unsafe admission: %+v", decision)
			}
		})
	}
}

func TestRollover(t *testing.T) {
	old := snapshot(t, 110, 10)
	fresh := snapshot(t, 120, 20)
	request, view := policy(old)
	ads := observations(old, view.Now)
	initial := discovery.Select(request, view, ads, discovery.Lease{}).New()
	if !initial.Valid(view) {
		t.Fatal("old pair was not admitted")
	}

	view.Now = view.Now.Add(20 * time.Minute)
	request.Scope = fresh.Manifest().Scope
	request.FinishBy = view.Now.Add(20 * time.Minute)
	view.ActiveRoots[request.Scope] = fresh.Root()
	freshAds := observations(fresh, view.Now)
	both := append(ads, freshAds[0])
	decision := discovery.Select(request, view, both, initial)
	if !decision.KeepCurrent() || !decision.Scan() || decision.New().Valid(view) {
		t.Fatalf("one new replica replaced old session: %+v", decision)
	}

	both = append(both, freshAds[1])
	decision = discovery.Select(request, view, both, initial)
	if !decision.KeepCurrent() || decision.Scan() || !decision.New().Valid(view) ||
		decision.New().Domain().SnapshotID != fresh.Root() {

		t.Fatalf("wrong overlapping rollover: %+v", decision)
	}

	reorgView := view
	reorgView.ActiveRoots = map[archive.Scope]archive.Hash{}
	reorg := discovery.Select(request, reorgView, both, initial)
	if reorg.KeepCurrent() || !reorg.Scan() || decision.New().Valid(reorgView) {
		t.Fatalf("an orphaned session survived reorg: %+v", reorg)
	}

	view.Now = view.Now.Add(10 * time.Minute)
	expired := discovery.Select(request, view, both, initial)
	if expired.KeepCurrent() || expired.Scan() || !expired.New().Valid(view) {
		t.Fatalf("wrong retention boundary: %+v", expired)
	}
}

func TestLeaseExpiresAtEitherReplicaLimit(t *testing.T) {
	s := snapshot(t, 110, 10)
	for limitingReplica := range 2 {
		t.Run([]string{"alpha", "beta"}[limitingReplica], func(t *testing.T) {
			request, view := policy(s)
			ads := observations(s, view.Now)
			ads[limitingReplica].Advert.RetainUntil = request.FinishBy
			ads[1-limitingReplica].ObservedAt = request.FinishBy.Add(-view.MaxAge)

			decision := discovery.Select(request, view, ads, discovery.Lease{})
			if decision.Scan() {
				t.Fatal("exclusive deadlines should be eligible at equality")
			}
			view.Now = request.FinishBy.Add(-time.Nanosecond)
			if !decision.New().Valid(view) {
				t.Fatal("lease expired before the replica limits")
			}
			view.Now = request.FinishBy
			if decision.New().Valid(view) {
				t.Fatal("lease survived an exclusive replica limit")
			}
		})
	}
}
