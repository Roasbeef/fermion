package recovery_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/roasbeef/fermion/progressive"
	"github.com/roasbeef/fermion/recovery"
)

type packet struct {
	due   int
	event recovery.Event
}

// recoveryNetwork simulates a peer delivering old responses at later ticks.
// Calls to deliver are the canonical chain's choices, while the delayed
// queue injects duplicated responses and callbacks from previous requests.
type recoveryNetwork struct {
	t     *testing.T
	rng   *rand.Rand
	apply func(recovery.Event) []recovery.Effect
	tick  int
	late  []packet
}

func (n *recoveryNetwork) delay(event recovery.Event) {
	n.late = append(n.late, packet{
		due:   n.tick + 1 + n.rng.IntN(13),
		event: event,
	})
}

func (n *recoveryNetwork) deliver(event recovery.Event) []recovery.Effect {
	n.t.Helper()
	n.tick++

	// Break ties in the queue deterministically for the current seed.
	n.rng.Shuffle(len(n.late), func(i, j int) {
		n.late[i], n.late[j] = n.late[j], n.late[i]
	})
	remaining := n.late[:0]
	for _, packet := range n.late {
		if packet.due > n.tick {
			remaining = append(remaining, packet)
			continue
		}

		if effects := n.apply(packet.event); len(effects) != 0 {
			n.t.Fatalf("tick %d: late %T produced %v", n.tick, packet.event,
				effects)
		}
	}
	n.late = remaining

	if event == nil {
		return nil
	}
	return n.apply(event)
}

// TestRecoveryNetworkSimulation runs a real mailbox under deterministic
// adversarial traffic. Each seed drains every delayed packet and achieves
// recovery whenever the active attempt has an honest responder.
func TestRecoveryNetworkSimulation(t *testing.T) {
	for _, seed := range []uint64{0, 1, 42, 411, 5701, 381902005} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()

			networkSimulation(t, seed)
		})
	}
}

func networkSimulation(t *testing.T, seed uint64) {
	t.Helper()

	honest := newFilter(t, []byte("watched output"), []byte("second output"))
	forged := newFilter(t)
	tip := recovery.Tip{Hash: chainhash.Hash{10}, Height: 50, Epoch: 1}
	net := recoveryNetwork{
		t:     t,
		rng:   rand.New(rand.NewPCG(seed, seed+1)),
		apply: applyWith(t, tip),
	}

	var recovered int
	for round := range 40 {
		request := effectOf[recovery.FetchStage](t,
			net.deliver(beginFor(tip, honest, true))).Request
		attempt := request.Attempt

		// A reply from a future phase reaches the active peer transport
		// before that stage has been requested.
		futureRequest := request
		futureRequest.Stage = 1
		noEffects(t, net.deliver(honest.stageReply(futureRequest)))

		if round%5 == 0 {
			// The original response remains in flight through a
			// same-height branch change and a stale tip observation.
			oldTip := tip
			tip.Hash[0] ^= 1
			tip.Epoch++
			invalidated := effectOf[recovery.Invalidated](t,
				net.deliver(recovery.TipChanged{Tip: tip}))
			if invalidated.Attempt != attempt {
				t.Fatal("reorg invalidated a different attempt")
			}
			net.delay(honest.stageReply(request))
			net.delay(recovery.TipChanged{Tip: oldTip})
			request = effectOf[recovery.FetchStage](t,
				net.deliver(beginFor(tip, honest, true))).Request
			attempt = request.Attempt
		}

		var effects []recovery.Effect
		switch round % 5 {
		case 0, 1:
			effects = net.stages(request, honest)
			assertRecovered(t, effects, honest, attempt)
			recovered++
			continue

		case 2:
			// The peer sends a complete apparently empty filter.
			effects = net.stages(request, forged)

		case 3:
			// A valid stage wins a race with its timeout. The second
			// stage times out and arrives after BIP157 fallback.
			first := honest.stageReply(request)
			next := effectOf[recovery.FetchStage](t, net.deliver(first)).Request
			net.delay(recovery.RequestFailed{Request: request})
			effects = net.deliver(recovery.RequestFailed{Request: next})
			net.delay(honest.stageReply(next))

		case 4:
			malformed := honest.stageReply(request)
			malformed.Count = progressive.MaxElements + 1
			effects = net.deliver(malformed)
		}

		basic := effectOf[recovery.FetchBasic](t, effects)
		if basic.Cause == nil || basic.Request.Attempt != attempt {
			t.Fatalf("unexpected fallback: %+v", basic)
		}
		if round%5 == 2 {
			failure := effectOf[recovery.Failed](t,
				net.deliver(forged.basicReply(basic.Request)))
			if !errors.Is(failure.Err, progressive.ErrHashMismatch) {
				t.Fatalf("untrusted basic reply ended with %v", failure.Err)
			}
			net.delay(honest.basicReply(basic.Request))
			basic = effectOf[recovery.FetchBasic](t,
				net.deliver(beginFor(tip, honest, false)))
		}
		reply := honest.basicReply(basic.Request)
		assertRecovered(t, net.deliver(reply), honest, basic.Request.Attempt)
		net.delay(reply)
		recovered++
	}

	for len(net.late) > 0 {
		net.deliver(nil)
	}
	if recovered != 40 {
		t.Fatalf("got %d successful recoveries, want 40", recovered)
	}
}

func (n *recoveryNetwork) stages(request recovery.Request,
	fixture filterFixture) []recovery.Effect {

	n.t.Helper()

	for stage := range progressive.StageCount {
		if request.Stage != progressive.Stage(stage) {
			n.t.Fatalf("expected stage %d, got %v", stage, request)
		}
		reply := fixture.stageReply(request)
		effects := n.deliver(reply)
		n.delay(reply)
		if stage == progressive.StageCount-1 {
			return effects
		}
		request = effectOf[recovery.FetchStage](n.t, effects).Request
	}
	panic("unreachable stage count")
}
