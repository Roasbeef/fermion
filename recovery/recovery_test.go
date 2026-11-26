package recovery_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/roasbeef/fermion/progressive"
	"github.com/roasbeef/fermion/recovery"
)

type filterFixture struct {
	basic  []byte
	count  uint32
	stages [progressive.StageCount][]byte
	hash   chainhash.Hash
}

func newFilter(t testing.TB, scripts ...[]byte) filterFixture {
	t.Helper()

	filter, err := gcs.BuildGCSFilter(
		builder.DefaultP, builder.DefaultM, [gcs.KeySize]byte{}, scripts,
	)
	if err != nil {
		t.Fatal(err)
	}
	basic, err := filter.NBytes()
	if err != nil {
		t.Fatal(err)
	}
	count, stages, err := progressive.Split(basic)
	if err != nil {
		t.Fatal(err)
	}

	return filterFixture{
		basic:  basic,
		count:  count,
		stages: stages,
		hash:   chainhash.DoubleHashH(basic),
	}
}

func (f filterFixture) stageReply(
	request recovery.Request) recovery.StageReply {

	return recovery.StageReply{
		Request:   request,
		BlockHash: request.Attempt.Anchor.BlockHash,
		Stage:     request.Stage,
		Count:     f.count,
		Data:      bytes.Clone(f.stages[request.Stage]),
	}
}

func (f filterFixture) basicReply(
	request recovery.Request) recovery.BasicReply {

	return recovery.BasicReply{
		Request:   request,
		BlockHash: request.Attempt.Anchor.BlockHash,
		Data:      bytes.Clone(f.basic),
	}
}

func anchorFor(tip recovery.Tip) recovery.Anchor {
	return recovery.Anchor{Tip: tip, BlockHash: tip.Hash, Height: tip.Height}
}

func beginFor(tip recovery.Tip, filter filterFixture,
	staged bool) recovery.Begin {

	return recovery.Begin{
		Anchor:       anchorFor(tip),
		ExpectedHash: filter.hash,
		Progressive:  staged,
	}
}

// reporter covers both testing.T and the property runner's testing facade.
type reporter interface {
	Helper()
	Fatalf(string, ...any)
}

func effectOf[E recovery.Effect](t reporter, effects []recovery.Effect) E {
	t.Helper()
	if len(effects) != 1 {
		t.Fatalf("expected one effect, got %v", effects)
	}
	effect, ok := effects[0].(E)
	if !ok {
		t.Fatalf("got effect %T, want %T", effects[0], effect)
	}
	return effect
}

func noEffects(t reporter, effects []recovery.Effect) {
	t.Helper()
	if len(effects) != 0 {
		t.Fatalf("unexpected effects: %v", effects)
	}
}

func assertRecovered(t reporter, effects []recovery.Effect, want filterFixture,
	attempt recovery.Attempt) {

	t.Helper()
	result := effectOf[recovery.Recovered](t, effects)
	if result.Attempt != attempt {
		t.Fatalf("recovered attempt %v, want %v", result.Attempt, attempt)
	}
	if actual := result.Filter.Bytes(); !bytes.Equal(actual, want.basic) {
		t.Fatalf("recovered filter %x, want %x", actual, want.basic)
	}
}

func applyWith(t testing.TB, tip recovery.Tip) func(
	recovery.Event) []recovery.Effect {

	t.Helper()
	actor, err := recovery.NewActor(tip)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(actor.Stop)

	return func(event recovery.Event) []recovery.Effect {
		t.Helper()
		effects, err := actor.Apply(t.Context(), event)
		if err != nil {
			t.Fatal(err)
		}
		return effects
	}
}

func TestActorRecoversOnlyAfterAllStages(t *testing.T) {
	t.Parallel()

	tip := recovery.Tip{Hash: chainhash.Hash{1}, Height: 42, Epoch: 1}
	filter := newFilter(t, []byte("watch script"), []byte("other script"))
	apply := applyWith(t, tip)

	request := effectOf[recovery.FetchStage](t, apply(beginFor(tip, filter,
		true))).Request
	if request.Stage != 0 || request.Kind != recovery.StageRequest {
		t.Fatalf("unexpected initial request %v", request)
	}
	attempt := request.Attempt

	// A future stage can arrive for the correct block, but only the
	// current request can contribute a layer to the assembly.
	future := request
	future.Stage = 1
	noEffects(t, apply(filter.stageReply(future)))
	wrongBlock := filter.stageReply(request)
	wrongBlock.BlockHash = chainhash.Hash{2}
	noEffects(t, apply(wrongBlock))

	for stage := range progressive.StageCount {
		if request.Stage != progressive.Stage(stage) ||
			request.Attempt != attempt {

			t.Fatalf("unexpected stage request at %d: %v", stage, request)
		}

		reply := filter.stageReply(request)
		effects := apply(reply)
		clear(reply.Data)
		noEffects(t, apply(reply))
		noEffects(t, apply(recovery.RequestFailed{Request: request}))
		if stage == progressive.StageCount-1 {
			assertRecovered(t, effects, filter, attempt)
			break
		}
		request = effectOf[recovery.FetchStage](t, effects).Request
	}
}

func TestFallbackVerifiesStandardBasicFilter(t *testing.T) {
	t.Parallel()

	tip := recovery.Tip{Hash: chainhash.Hash{2}, Height: 35, Epoch: 1}
	filter := newFilter(t, []byte("script omitted by forged filter"))
	empty := newFilter(t)
	apply := applyWith(t, tip)

	// A complete replacement can be well-formed, yet lacks the filter
	// hash supplied by the independent BIP157 header path.
	request := effectOf[recovery.FetchStage](t, apply(beginFor(tip, filter,
		true))).Request
	for range progressive.StageCount - 1 {
		effects := apply(empty.stageReply(request))
		request = effectOf[recovery.FetchStage](t, effects).Request
	}
	fallback := effectOf[recovery.FetchBasic](t, apply(empty.stageReply(request)))
	if !errors.Is(fallback.Cause, progressive.ErrHashMismatch) ||
		fallback.Request.Attempt != request.Attempt {

		t.Fatalf("unexpected fallback %+v", fallback)
	}
	noEffects(t, apply(empty.stageReply(request)))
	noEffects(t, apply(recovery.RequestFailed{Request: request}))

	wrongBlock := filter.basicReply(fallback.Request)
	wrongBlock.BlockHash = chainhash.Hash{3}
	noEffects(t, apply(wrongBlock))
	effects := apply(empty.basicReply(fallback.Request))
	failure := effectOf[recovery.Failed](t, effects)
	if !errors.Is(failure.Err, progressive.ErrHashMismatch) {
		t.Fatalf("expected a basic filter hash mismatch, got %v", failure.Err)
	}

	// A retry has a new identity even for an identical tip and block.
	retry := effectOf[recovery.FetchBasic](t, apply(beginFor(tip, filter, false)))
	if retry.Cause != nil || retry.Request.Attempt == fallback.Request.Attempt {
		t.Fatalf("unexpected retry %+v", retry)
	}
	noEffects(t, apply(filter.basicReply(fallback.Request)))
	assertRecovered(t, apply(filter.basicReply(retry.Request)), filter,
		retry.Request.Attempt)
}

func TestTipEpochInvalidatesBothTransports(t *testing.T) {
	t.Parallel()

	tip := recovery.Tip{Hash: chainhash.Hash{4}, Height: 35, Epoch: 5}
	filter := newFilter(t)
	apply := applyWith(t, tip)

	first := effectOf[recovery.FetchStage](t, apply(beginFor(tip, filter, true)))
	otherTip := recovery.Tip{Hash: chainhash.Hash{5}, Height: 35, Epoch: 6}
	invalidated := effectOf[recovery.Invalidated](t, apply(recovery.TipChanged{
		Tip: otherTip,
	}))
	if invalidated.Attempt != first.Request.Attempt {
		t.Fatal("the branch change did not invalidate the staged attempt")
	}
	noEffects(t, apply(filter.stageReply(first.Request)))
	noEffects(t, apply(recovery.TipChanged{Tip: tip}))

	basic := effectOf[recovery.FetchBasic](t, apply(beginFor(otherTip, filter,
		false)))
	tip.Epoch = 7
	invalidated = effectOf[recovery.Invalidated](t, apply(recovery.TipChanged{
		Tip: tip,
	}))
	if invalidated.Attempt != basic.Request.Attempt {
		t.Fatal("the branch change did not invalidate the basic attempt")
	}

	retry := effectOf[recovery.FetchBasic](t, apply(beginFor(tip, filter, false)))
	noEffects(t, apply(filter.basicReply(basic.Request)))
	noEffects(t, apply(recovery.Cancel{Attempt: first.Request.Attempt}))
	assertRecovered(t, apply(filter.basicReply(retry.Request)), filter,
		retry.Request.Attempt)
}

func TestActorCancelledSubmissionLeavesMachineReady(t *testing.T) {
	t.Parallel()

	tip := recovery.Tip{Hash: chainhash.Hash{8}, Height: 3, Epoch: 10}
	actor, err := recovery.NewActor(tip)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(actor.Stop)

	filter := newFilter(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = actor.Apply(ctx, beginFor(tip, filter, false))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancelled submission, got %v", err)
	}

	effects, err := actor.Apply(t.Context(), beginFor(tip, filter, false))
	if err != nil {
		t.Fatal(err)
	}
	request := effectOf[recovery.FetchBasic](t, effects).Request
	if request.Attempt.Sequence != 1 {
		t.Fatalf("cancelled submission changed attempt sequence: %v", request)
	}
}

func TestRecoveryRequiresCanonicalBasicEncoding(t *testing.T) {
	t.Parallel()

	tip := recovery.Tip{Hash: chainhash.Hash{9}, Height: 3, Epoch: 1}
	apply := applyWith(t, tip)
	// An empty BIP158 filter encodes to one byte. Extra padding changes
	// the digest, so supply the digest of this malformed input as well.
	malformed := []byte{0, 0}
	start := recovery.Begin{
		Anchor:       anchorFor(tip),
		ExpectedHash: chainhash.DoubleHashH(malformed),
	}
	request := effectOf[recovery.FetchBasic](t, apply(start)).Request
	effects := apply(recovery.BasicReply{
		Request:   request,
		BlockHash: tip.Hash,
		Data:      malformed,
	})
	failure := effectOf[recovery.Failed](t, effects)
	if !errors.Is(failure.Err, progressive.ErrInvalidFilter) {
		t.Fatalf("expected a basic filter encoding error, got %v", failure.Err)
	}
}

func TestRecoveryMailboxesUseDistinctIdentities(t *testing.T) {
	t.Parallel()

	tip := recovery.Tip{Hash: chainhash.Hash{10}, Height: 4, Epoch: 1}
	first, second := applyWith(t, tip), applyWith(t, tip)
	filter := newFilter(t, []byte("watched output"))
	begin := beginFor(tip, filter, false)
	old := effectOf[recovery.FetchBasic](t, first(begin)).Request
	current := effectOf[recovery.FetchBasic](t, second(begin)).Request
	noEffects(t, second(filter.basicReply(old)))
	assertRecovered(t, second(filter.basicReply(current)), filter,
		current.Attempt)
}
