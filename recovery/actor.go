package recovery

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/lightninglabs/neutrino/protofsm"
	lndactor "github.com/lightningnetwork/lnd/actor"
	"github.com/lightningnetwork/lnd/fn/v2"
)

const mailboxSize = 32

var actorSessions atomic.Uint64

// Actor runs the recovery transitions in a serialized lnd actor mailbox. The
// caller dispatches returned effects and orders tip changes with wallet use
// of any verified filter.
type Actor struct {
	machine *protofsm.StateMachine[Event, Effect, struct{}]
	mailbox *lndactor.Actor[applyEvent, []Effect]
	ref     lndactor.ActorRef[applyEvent, []Effect]
}

// NewActor starts a recovery mailbox at the caller's observed chain tip.
func NewActor(tip Tip) (*Actor, error) {
	session := actorSessions.Add(1)
	machine, err := protofsm.NewStateMachine(protofsm.StateMachineCfg[
		Event, Effect, struct{},
	]{
		InitialState: machineState{State: InitialState(tip, session)},
	})
	if err != nil {
		return nil, err
	}

	mailbox, err := lndactor.NewActor(lndactor.ActorConfig[applyEvent, []Effect]{
		ID:          fmt.Sprintf("filter-recovery-%d", session),
		Behavior:    behavior{machine: machine},
		MailboxSize: mailboxSize,
	})
	if err != nil {
		return nil, err
	}

	machine.Start(context.Background())
	mailbox.Start()

	return &Actor{
		machine: machine,
		mailbox: mailbox,
		ref:     mailbox.Ref(),
	}, nil
}

// Apply submits an event and returns the effects produced by its mailbox turn.
// Cancellation before enqueue prevents the transition. An enqueued event
// finishes its bounded turn so the caller receives any committed effects.
// Reply data may be reused after Apply returns.
func (a *Actor) Apply(ctx context.Context, event Event) ([]Effect, error) {
	return a.ref.Ask(ctx, applyEvent{event: event}).
		Await(context.WithoutCancel(ctx)).Unpack()
}

// Stop closes the mailbox and waits for its last turn to finish. The caller
// cancels any outstanding transport work it started for the actor.
func (a *Actor) Stop() {
	a.mailbox.Stop()
	<-a.mailbox.Done()
	a.machine.Stop()
}

type applyEvent struct {
	lndactor.BaseMessage

	event Event
}

func (applyEvent) MessageType() string { return "apply_filter_recovery_event" }

type behavior struct {
	machine *protofsm.StateMachine[Event, Effect, struct{}]
}

func (b behavior) Receive(ctx context.Context,
	msg applyEvent) fn.Result[[]Effect] {

	return fn.NewResult(b.machine.ProcessEvent(ctx, msg.event))
}
