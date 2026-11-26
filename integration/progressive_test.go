//go:build integration

package integration_test

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/rpcclient"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/progressive"
	"github.com/roasbeef/fermion/recovery"
)

// TestProgressiveRecoverySimnet drives recovery actors with real staged P2P
// replies from btcd. Full coinbase-only blocks supply independent reference
// filter bytes and commitments used to authenticate the replies.
func TestProgressiveRecoverySimnet(t *testing.T) {
	client, p2p := startNode(t)

	const blocks = 2
	blockHashes, err := client.Generate(blocks)
	if err != nil {
		t.Fatalf("mine simnet blocks: %v", err)
	}
	if len(blockHashes) != blocks {
		t.Fatalf("mined %d blocks, want %d", len(blockHashes), blocks)
	}
	tip := recovery.Tip{
		Hash:   *blockHashes[blocks-1],
		Height: blocks,
		Epoch:  1,
	}

	var hashes [blocks]chainhash.Hash
	var scans [blocks]blockScan
	for i, blockHash := range blockHashes {
		hashes[i] = *blockHash
		scans[i] = newBlockScan(t, client, recovery.Anchor{
			Tip:       tip,
			BlockHash: *blockHash,
			Height:    uint32(i + 1),
		})
	}

	peer := connectPeer(t, p2p, blocks)
	var requests [blocks]recovery.Request
	for i, scan := range scans {
		requests[i] = stageRequest(t, scan.apply(t, scan.begin), 0)
	}
	for stage := range progressive.StageCount {
		peer.write(wire.NewMsgGetCFStages(hashes[:], uint8(stage)))
		for i, scan := range scans {
			request := requests[i]
			response := scan.stageReply(t, peer, request)
			effect := scan.apply(t, response)
			if stage == progressive.StageCount-1 {
				scan.assertRecovered(t, effect, request.Attempt)
				continue
			}
			requests[i] = stageRequest(t, effect, progressive.Stage(stage+1))
		}
	}

	// Fetch the prefix individually on a fresh attempt, simulate a timeout
	// for the next stage, then use BIP157 over the same connection.
	scan := scans[0]
	request := stageRequest(t, scan.apply(t, scan.begin), 0)
	peer.write(wire.NewMsgGetCFStage(&hashes[0], uint8(request.Stage)))
	stage := scan.stageReply(t, peer, request)
	next := stageRequest(t, scan.apply(t, stage), 1)
	effect := scan.apply(t, recovery.RequestFailed{Request: next})
	fallback, ok := effect.(recovery.FetchBasic)
	if !ok || fallback.Request.Attempt != request.Attempt {
		t.Fatalf("expected standard basic-filter fallback, got %+v", effect)
	}
	peer.write(wire.NewMsgGetCFilters(
		wire.GCSFilterRegular, scan.begin.Anchor.Height, &hashes[0],
	))
	basic := readPeer[*wire.MsgCFilter](peer)
	if basic.FilterType != wire.GCSFilterRegular || basic.BlockHash != hashes[0] {
		t.Fatalf("unexpected BIP157 response: %+v", basic)
	}
	effect = scan.apply(t, recovery.BasicReply{
		Request:   fallback.Request,
		BlockHash: basic.BlockHash,
		Data:      basic.Data,
	})
	scan.assertRecovered(t, effect, request.Attempt)
}

type blockScan struct {
	actor *recovery.Actor
	begin recovery.Begin
	basic []byte
}

func newBlockScan(t *testing.T, client *rpcclient.Client,
	anchor recovery.Anchor) blockScan {

	t.Helper()
	block, err := client.GetBlock(&anchor.BlockHash)
	if err != nil {
		t.Fatalf("get block %s: %v", anchor.BlockHash, err)
	}
	if len(block.Transactions) != 1 {
		t.Fatal("expected a coinbase-only simnet block")
	}
	filter, err := builder.BuildBasicFilter(block, nil)
	if err != nil {
		t.Fatalf("build independent basic filter: %v", err)
	}
	basic, err := filter.NBytes()
	if err != nil {
		t.Fatalf("encode independent basic filter: %v", err)
	}

	actor, err := recovery.NewActor(anchor.Tip)
	if err != nil {
		t.Fatalf("start recovery actor: %v", err)
	}
	t.Cleanup(actor.Stop)
	return blockScan{
		actor: actor,
		begin: recovery.Begin{
			Anchor:       anchor,
			ExpectedHash: chainhash.DoubleHashH(basic),
			Progressive:  true,
		},
		basic: basic,
	}
}

func (s blockScan) apply(t *testing.T, event recovery.Event) recovery.Effect {
	t.Helper()
	effects, err := s.actor.Apply(t.Context(), event)
	if err != nil {
		t.Fatalf("apply %T: %v", event, err)
	}
	if len(effects) != 1 {
		t.Fatalf("apply %T produced %d effects, want 1", event, len(effects))
	}
	return effects[0]
}

func stageRequest(t *testing.T, effect recovery.Effect,
	stage progressive.Stage) recovery.Request {

	t.Helper()
	fetch, ok := effect.(recovery.FetchStage)
	if !ok || fetch.Request.Stage != stage {
		t.Fatalf("got %+v, want fetch stage %d", effect, stage)
	}
	return fetch.Request
}

func (s blockScan) stageReply(t *testing.T, peer testPeer,
	request recovery.Request) recovery.StageReply {

	t.Helper()
	response := readPeer[*wire.MsgCFStage](peer)
	if response.BlockHash != s.begin.Anchor.BlockHash ||
		response.Stage != uint8(request.Stage) {

		t.Fatalf("got block %s stage %d, want block %s stage %d",
			response.BlockHash, response.Stage, s.begin.Anchor.BlockHash,
			request.Stage)
	}
	return recovery.StageReply{
		Request:   request,
		BlockHash: response.BlockHash,
		Stage:     progressive.Stage(response.Stage),
		Count:     response.N,
		Data:      response.Data,
	}
}

func (s blockScan) assertRecovered(t *testing.T, effect recovery.Effect,
	attempt recovery.Attempt) {

	t.Helper()
	result, ok := effect.(recovery.Recovered)
	if !ok || result.Attempt != attempt {
		t.Fatalf("expected recovery for %+v, got %+v", attempt, effect)
	}
	if got := result.Filter.Bytes(); !bytes.Equal(got, s.basic) {
		t.Fatalf("block %s recovered %x, want %x", s.begin.Anchor.BlockHash,
			got, s.basic)
	}
}

type testPeer struct {
	t    *testing.T
	conn net.Conn
}

func connectPeer(t *testing.T, address string, height int32) testPeer {
	t.Helper()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("dial simnet peer: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	peer := testPeer{t: t, conn: conn}
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	nonce, err := wire.RandomUint64()
	if err != nil {
		t.Fatal(err)
	}
	local := wire.NewNetAddress(conn.LocalAddr().(*net.TCPAddr), 0)
	remote := wire.NewNetAddress(conn.RemoteAddr().(*net.TCPAddr), 0)
	peer.write(wire.NewMsgVersion(local, remote, nonce, height))
	version := readPeer[*wire.MsgVersion](peer)
	if version.Services&wire.SFNodeCF == 0 {
		t.Fatal("simnet peer did not advertise basic compact filters")
	}
	peer.write(wire.NewMsgVerAck())
	readPeer[*wire.MsgVerAck](peer)
	return peer
}

func (p testPeer) write(message wire.Message) {
	p.t.Helper()
	if err := wire.WriteMessage(p.conn, message, wire.ProtocolVersion,
		wire.SimNet); err != nil {

		p.t.Fatalf("write %s: %v", message.Command(), err)
	}
}

func readPeer[M wire.Message](peer testPeer) M {
	peer.t.Helper()
	for {
		message, _, err := wire.ReadMessage(peer.conn, wire.ProtocolVersion,
			wire.SimNet)
		if err != nil {
			var expected M
			peer.t.Fatalf("read %T: %v", expected, err)
		}
		if response, ok := message.(M); ok {
			return response
		}
		if ping, ok := message.(*wire.MsgPing); ok {
			peer.write(wire.NewMsgPong(ping.Nonce))
		}
	}
}
