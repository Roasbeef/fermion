package recovery

import (
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/roasbeef/fermion/progressive"
)

// Tip identifies the validated chain tip observed by the caller. Epoch is a
// local monotonic sequence; another observation of a previous tip hash after
// a branch change has a greater epoch.
type Tip struct {
	Hash   chainhash.Hash
	Height uint32
	Epoch  uint64
}

// Anchor identifies a block selected by the caller from the chain ending at
// Tip. The caller is responsible for checking ancestry in its header chain.
type Anchor struct {
	Tip       Tip
	BlockHash chainhash.Hash
	Height    uint32
}

// Attempt identifies one recovery, including across actor instances and
// retries for the same block. Its fields are local metadata, separate from
// the fields carried by the peer protocol.
type Attempt struct {
	Session  uint64
	Sequence uint64
	Anchor   Anchor
}

// RequestKind distinguishes staged requests from standard BIP157 requests.
type RequestKind uint8

const (
	// StageRequest retrieves a single progressive stage.
	StageRequest RequestKind = iota + 1

	// BasicRequest retrieves a complete standard BIP157 basic filter.
	BasicRequest
)

// Request binds an event to the attempt, transport kind and stage that caused
// it. Stage is zero for a basic-filter request.
type Request struct {
	Attempt Attempt
	Kind    RequestKind
	Stage   progressive.Stage
}

// Event is a sealed input to the recovery state machine. Pass event values.
type Event interface {
	recoveryEvent()
}

// Begin starts recovery with a filter hash obtained from validated BIP157
// filter headers. A true Progressive selects a progressive-capable peer.
type Begin struct {
	Anchor       Anchor
	ExpectedHash chainhash.Hash
	Progressive  bool
}

// StageReply carries local Request metadata and the decoded wire fields of a
// staged response.
type StageReply struct {
	Request   Request
	BlockHash chainhash.Hash
	Stage     progressive.Stage
	Count     uint32
	Data      []byte
}

// BasicReply carries local Request metadata and a BIP157 cfilter response.
// The caller supplies replies for the basic filter type.
type BasicReply struct {
	Request   Request
	BlockHash chainhash.Hash
	Data      []byte
}

// RequestFailed reports a transport failure or timeout for one request.
type RequestFailed struct {
	Request Request
}

// TipChanged supplies a new validated tip observation. Older epochs and
// duplicates do not affect the state.
type TipChanged struct {
	Tip Tip
}

// Cancel invalidates one active attempt. A cancellation for a previous
// attempt does not cancel the current one.
type Cancel struct {
	Attempt Attempt
}

func (Begin) recoveryEvent()         {}
func (StageReply) recoveryEvent()    {}
func (BasicReply) recoveryEvent()    {}
func (RequestFailed) recoveryEvent() {}
func (TipChanged) recoveryEvent()    {}
func (Cancel) recoveryEvent()        {}

// Effect is a sealed output of the recovery state machine.
type Effect interface {
	recoveryEffect()
}

// FetchStage requests the next stage of a block's filter.
type FetchStage struct {
	Request Request
}

// FetchBasic requests a standard BIP157 basic filter. Cause records why a
// staged attempt fell back and is nil when starting directly with BIP157.
type FetchBasic struct {
	Request Request
	Cause   error
}

// Recovered carries the verified basic compact filter. The attempt's tip must
// still be current when the caller consumes this effect.
type Recovered struct {
	Attempt Attempt
	Filter  progressive.VerifiedFilter
}

// Invalidated tells the caller to cancel any transport work for the attempt.
type Invalidated struct {
	Attempt Attempt
}

// Failed ends an attempt without a verified filter. The caller can start
// another attempt with a fresh request identity.
type Failed struct {
	Attempt Attempt
	Err     error
}

func (FetchStage) recoveryEffect()  {}
func (FetchBasic) recoveryEffect()  {}
func (Recovered) recoveryEffect()   {}
func (Invalidated) recoveryEffect() {}
func (Failed) recoveryEffect()      {}
