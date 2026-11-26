package recovery_test

import (
	"errors"
	"testing"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/roasbeef/fermion/progressive"
	"github.com/roasbeef/fermion/recovery"
	"pgregory.net/rapid"
)

// TestRecoveryRequestBinding generates adversarial envelopes around each
// valid request. The same pre-event state is reused to check that discarded
// responses leave the subsequent honest transcript intact.
func TestRecoveryRequestBinding(t *testing.T) {
	tip := recovery.Tip{Hash: chainhash.Hash{12}, Height: 35, Epoch: 9}
	honest := newFilter(t, []byte("relevant input"), []byte("other output"))
	forged := newFilter(t)

	rapid.Check(t, func(t *rapid.T) {
		state := recovery.InitialState(tip, 100)
		step := func(event recovery.Event) []recovery.Effect {
			next, effects, err := recovery.Step(state, event)
			if err != nil {
				t.Fatalf("step %T: %v", event, err)
			}
			state = next
			return effects
		}

		staged := rapid.Bool().Draw(t, "staged")
		lie := rapid.Bool().Draw(t, "different complete filter")
		source := honest
		if lie {
			source = forged
		}
		effects := step(beginFor(tip, honest, staged))
		if staged {
			for range progressive.StageCount {
				request := effectOf[recovery.FetchStage](t, effects).Request
				reply := source.stageReply(request)
				for range rapid.IntRange(0, 10).Draw(t, "noise length") {
					bad := reply
					switch rapid.IntRange(0, 7).Draw(t, "changed field") {
					case 0:
						bad.Request.Attempt.Session++
					case 1:
						bad.Request.Attempt.Sequence++
					case 2:
						bad.Request.Attempt.Anchor.Tip.Epoch--
					case 3:
						bad.Request.Attempt.Anchor.BlockHash[0] ^= 1
					case 4:
						bad.Request.Stage ^= 1
					case 5:
						bad.Request.Kind = recovery.BasicRequest
					case 6:
						bad.Stage ^= 1
					case 7:
						bad.BlockHash[0] ^= 1
					}
					noEffects(t, step(bad))
				}

				effects = step(reply)
				noEffects(t, step(reply))
				if request.Stage == progressive.StageCount-1 && !lie {
					assertRecovered(t, effects, honest, request.Attempt)
					return
				}
			}
		}

		fallback := effectOf[recovery.FetchBasic](t, effects)
		if staged && !errors.Is(fallback.Cause, progressive.ErrHashMismatch) {
			t.Fatalf("complete replacement did not trigger fallback: %v", fallback)
		}
		reply := honest.basicReply(fallback.Request)
		wrongMode := reply
		wrongMode.Request.Kind = recovery.StageRequest
		noEffects(t, step(wrongMode))
		wrongEpoch := reply
		wrongEpoch.Request.Attempt.Anchor.Tip.Epoch--
		noEffects(t, step(wrongEpoch))

		if rapid.Bool().Draw(t, "wrong basic filter") {
			failure := effectOf[recovery.Failed](t,
				step(forged.basicReply(fallback.Request)))
			if !errors.Is(failure.Err, progressive.ErrHashMismatch) {
				t.Fatalf("forged basic filter ended with %v", failure.Err)
			}
			noEffects(t, step(reply))
			return
		}

		assertRecovered(t, step(reply), honest, fallback.Request.Attempt)
	})
}

func TestRecoverySnapshotsCanBranch(t *testing.T) {
	tip := recovery.Tip{Hash: chainhash.Hash{13}, Height: 30, Epoch: 1}
	fixture := newFilter(t, []byte("active script"))
	state := recovery.InitialState(tip, 101)
	state, effects, err := recovery.Step(state, beginFor(tip, fixture, true))
	if err != nil {
		t.Fatal(err)
	}
	first := effectOf[recovery.FetchStage](t, effects).Request
	state, effects, err = recovery.Step(state, fixture.stageReply(first))
	if err != nil {
		t.Fatal(err)
	}
	second := effectOf[recovery.FetchStage](t, effects).Request

	// Advancing the branch through all remaining stages leaves the saved
	// state waiting for exactly the same stage as before.
	advanced := state
	request := second
	for stage := 1; stage < progressive.StageCount; stage++ {
		advanced, effects, err = recovery.Step(advanced, fixture.stageReply(request))
		if err != nil {
			t.Fatal(err)
		}
		if stage < progressive.StageCount-1 {
			request = effectOf[recovery.FetchStage](t, effects).Request
		}
	}
	assertRecovered(t, effects, fixture, first.Attempt)

	_, effects, err = recovery.Step(state, fixture.stageReply(second))
	if err != nil {
		t.Fatal(err)
	}
	request = effectOf[recovery.FetchStage](t, effects).Request
	if request.Stage != 2 {
		t.Fatalf("saved state produced unexpected next request %v", request)
	}
}
