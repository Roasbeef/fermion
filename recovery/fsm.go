package recovery

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/lightninglabs/neutrino/protofsm"
	"github.com/lightningnetwork/lnd/fn/v2"
	"github.com/roasbeef/fermion/progressive"
)

var (
	// ErrBusy indicates that an attempt is still active.
	ErrBusy = errors.New("filter recovery is already active")

	// ErrAnchor indicates that the block is outside the active tip context.
	ErrAnchor = errors.New("filter recovery anchor is outside active tip")

	// ErrRequestFailed indicates that the transport failed or timed out.
	ErrRequestFailed = errors.New("filter request failed")

	// ErrAttemptLimit indicates exhaustion of local attempt identities.
	ErrAttemptLimit = errors.New("filter recovery attempt sequence exhausted")
)

// State is an immutable, sealed recovery state. Use InitialState and Step to
// drive these states without a mailbox in a deterministic simulation.
type State interface {
	statePosition() position
	activeRequest() (Request, bool)
	String() string
}

// position survives attempt completion and branch changes so new attempts
// continue using fresh sequence numbers.
type position struct {
	tip      Tip
	session  uint64
	sequence uint64
}

func (p position) statePosition() position { return p }

type ready struct {
	position
}

func (ready) activeRequest() (Request, bool) { return Request{}, false }
func (ready) String() string                 { return "ready" }

type pending struct {
	position
	request      Request
	expectedHash chainhash.Hash
}

func (p pending) activeRequest() (Request, bool) { return p.request, true }

type fetchingStage struct {
	pending
	assembly progressive.Assembly
}

func (fetchingStage) String() string { return "fetching stage" }

type fetchingBasic struct {
	pending
}

func (fetchingBasic) String() string { return "fetching basic" }

// InitialState creates a ready state at the supplied tip. Callers running
// multiple standalone machines must give each session a distinct identity.
// NewActor allocates this identity for mailbox-backed machines.
func InitialState(tip Tip, session uint64) State {
	return ready{position: position{tip: tip, session: session}}
}

// Step processes one event with no I/O. An obsolete or unrelated reply emits
// no effects. Every state returned by Step can be retained as a snapshot.
func Step(state State, event Event) (State, []Effect, error) {
	if state == nil {
		return nil, nil, errors.New("nil filter recovery state")
	}

	current, active := state.activeRequest()
	switch event := event.(type) {
	case Begin:
		return begin(state, event)

	case TipChanged:
		position := state.statePosition()
		if event.Tip.Epoch <= position.tip.Epoch {
			break
		}
		position.tip = event.Tip
		next := ready{position: position}
		if active {
			return next, []Effect{Invalidated{current.Attempt}}, nil
		}
		return next, nil, nil

	case Cancel:
		if active && event.Attempt == current.Attempt {
			next := ready{position: state.statePosition()}
			return next, []Effect{Invalidated{current.Attempt}}, nil
		}

	case StageReply:
		stage, ok := state.(fetchingStage)
		if ok && event.Request == current &&
			event.Stage == current.Stage &&
			event.BlockHash == current.Attempt.Anchor.BlockHash {

			return stage.receive(event)
		}

	case BasicReply:
		basic, ok := state.(fetchingBasic)
		if ok && event.Request == current &&
			event.BlockHash == current.Attempt.Anchor.BlockHash {

			return basic.receive(event)
		}

	case RequestFailed:
		if !active || event.Request != current {
			break
		}
		switch state := state.(type) {
		case fetchingStage:
			next, effect := fallback(state.pending, ErrRequestFailed)
			return next, []Effect{effect}, nil

		case fetchingBasic:
			return fail(state.pending, ErrRequestFailed)
		}

	default:
		return state, nil, fmt.Errorf("unknown recovery event %T", event)
	}

	return state, nil, nil
}

// begin binds the selected block and trusted filter hash before producing
// any request. Invalid starts preserve the current state.
func begin(state State, event Begin) (State, []Effect, error) {
	if _, active := state.activeRequest(); active {
		return state, nil, ErrBusy
	}

	position := state.statePosition()
	anchor := event.Anchor
	if anchor.Tip != position.tip || anchor.Height > anchor.Tip.Height ||
		(anchor.Height == anchor.Tip.Height &&
			anchor.BlockHash != anchor.Tip.Hash) {

		return state, nil, ErrAnchor
	}
	if position.sequence == math.MaxUint64 {
		return state, nil, ErrAttemptLimit
	}
	position.sequence++

	pending := pending{
		position: position,
		request: Request{
			Attempt: Attempt{
				Session:  position.session,
				Sequence: position.sequence,
				Anchor:   anchor,
			},
			Kind: StageRequest,
		},
		expectedHash: event.ExpectedHash,
	}

	if event.Progressive {
		next := fetchingStage{pending: pending}
		return next, []Effect{FetchStage{Request: pending.request}}, nil
	}
	next, effect := fallback(pending, nil)
	return next, []Effect{effect}, nil
}

// fallback forgets the partial assembly and changes the request identity so
// a late stage cannot complete the basic-filter request.
func fallback(p pending, cause error) (fetchingBasic, FetchBasic) {
	p.request.Kind = BasicRequest
	p.request.Stage = 0
	return fetchingBasic{pending: p}, FetchBasic{
		Request: p.request,
		Cause:   cause,
	}
}

func (s fetchingStage) receive(event StageReply) (State, []Effect, error) {
	// The value receiver gives the transition its own assembly. Previously
	// validated stages share immutable decoded values with older states.
	if err := s.assembly.Add(event.Stage, event.Count, event.Data); err != nil {
		cause := fmt.Errorf("decode progressive stage %d: %w", event.Stage,
			err)
		next, effect := fallback(s.pending, cause)
		return next, []Effect{effect}, nil
	}

	if event.Stage < progressive.StageCount-1 {
		s.request.Stage++
		return s, []Effect{FetchStage{Request: s.request}}, nil
	}

	// A stage, including an apparently empty one, cannot authenticate a
	// negative. Wait for all stages and verify the reconstructed bytes.
	filter, err := s.assembly.Verify(s.expectedHash)
	if err != nil {
		cause := fmt.Errorf("verify reconstructed basic filter: %w", err)
		next, effect := fallback(s.pending, cause)
		return next, []Effect{effect}, nil
	}

	return recoverFilter(s.pending, filter)
}

func (s fetchingBasic) receive(event BasicReply) (State, []Effect, error) {
	filter, err := progressive.VerifyBasic(event.Data, s.expectedHash)
	if err != nil {
		return fail(s.pending, fmt.Errorf("verify basic filter: %w", err))
	}

	return recoverFilter(s.pending, filter)
}

func recoverFilter(p pending, filter progressive.VerifiedFilter) (
	State, []Effect, error) {

	return ready{position: p.position}, []Effect{Recovered{
		Attempt: p.request.Attempt,
		Filter:  filter,
	}}, nil
}

func fail(p pending, err error) (State, []Effect, error) {
	return ready{position: p.position}, []Effect{Failed{
		Attempt: p.request.Attempt,
		Err:     err,
	}}, nil
}

// machineState adapts the same pure Step used by tests and simulations to the
// shared protofsm runtime. The runtime owns state commits and returns effects
// to the actor after the transition succeeds.
type machineState struct {
	State
}

func (machineState) IsTerminal() bool { return false }

func (s machineState) ProcessEvent(_ context.Context, event Event, _ struct{}) (
	*protofsm.StateTransition[Event, Effect, struct{}], error) {

	next, effects, err := Step(s.State, event)
	if err != nil {
		return nil, err
	}

	transition := &protofsm.StateTransition[Event, Effect, struct{}]{
		NextState: machineState{State: next},
	}
	if len(effects) > 0 {
		transition.NewEvents = fn.Some(protofsm.EmittedEvent[Event, Effect]{
			Outbox: effects,
		})
	}

	return transition, nil
}
