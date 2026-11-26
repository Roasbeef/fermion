//go:build integration

package integration_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/progressive"
)

// TestProgressiveV0Golden checks the same public vector against the Fermion
// codec and btcd wire implementations. Each expected byte string comes from
// the fixture.
func TestProgressiveV0Golden(t *testing.T) {
	t.Parallel()

	fixture, err := os.ReadFile("../testdata/progressive-v0.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		BlockRaw    string                         `json:"block_raw"`
		Values      []uint64                       `json:"values"`
		Basic       string                         `json:"basic"`
		BasicHash   string                         `json:"basic_hash_raw"`
		Stages      [progressive.StageCount]string `json:"stages"`
		GetCFStages string                         `json:"getcfstages"`
		CFStage     string                         `json:"cfstage"`
	}
	if err := json.Unmarshal(fixture, &golden); err != nil {
		t.Fatal(err)
	}

	basic := decodeHex(t, golden.Basic)
	digest := chainhash.DoubleHashH(basic)
	if want := decodeHex(t, golden.BasicHash); !bytes.Equal(digest[:], want) {
		t.Fatalf("basic filter hash %x, want %x", digest[:], want)
	}
	count, split, err := progressive.Split(basic)
	if err != nil {
		t.Fatal(err)
	}
	if count != uint32(len(golden.Values)) {
		t.Fatalf("split count %d, want %d", count, len(golden.Values))
	}

	var published [progressive.StageCount][]byte
	for i, stage := range golden.Stages {
		published[i] = decodeHex(t, stage)
		if !bytes.Equal(split[i], published[i]) {
			t.Fatalf("stage %d is %x, want %x", i, split[i], published[i])
		}
	}
	reconstructed, err := progressive.Reconstruct(count, published)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reconstructed, basic) {
		t.Fatalf("reconstructed %x, want %x", reconstructed, basic)
	}

	block, err := chainhash.NewHash(decodeHex(t, golden.BlockRaw))
	if err != nil {
		t.Fatal(err)
	}
	request := wire.NewMsgGetCFStages([]chainhash.Hash{*block}, 0)
	checkWirePayload(t, request, decodeHex(t, golden.GetCFStages))
	response := &wire.MsgCFStage{
		BlockHash: *block,
		Stage:     0,
		N:         count,
		Data:      published[0],
	}
	checkWirePayload(t, response, decodeHex(t, golden.CFStage))

	const version = wire.ProtocolVersion
	const encoding = wire.BaseEncoding
	var decodedRequest wire.MsgGetCFStages
	requestPayload := bytes.NewReader(decodeHex(t, golden.GetCFStages))
	if err := decodedRequest.BtcDecode(requestPayload, version, encoding); err != nil {
		t.Fatal(err)
	}
	if decodedRequest.Stage != 0 || len(decodedRequest.BlockHashes) != 1 ||
		decodedRequest.BlockHashes[0] != *block || requestPayload.Len() != 0 {

		t.Fatalf("decoded request differs from vector: %+v", decodedRequest)
	}
	var decodedResponse wire.MsgCFStage
	responsePayload := bytes.NewReader(decodeHex(t, golden.CFStage))
	err = decodedResponse.BtcDecode(responsePayload, version, encoding)
	if err != nil {
		t.Fatal(err)
	}
	if decodedResponse.BlockHash != *block || decodedResponse.Stage != 0 ||
		decodedResponse.N != count ||
		!bytes.Equal(decodedResponse.Data, published[0]) ||
		responsePayload.Len() != 0 {

		t.Fatalf("decoded response differs from vector: %+v", decodedResponse)
	}
}

func decodeHex(t *testing.T, value string) []byte {
	t.Helper()
	data, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkWirePayload(t *testing.T, message wire.Message, expected []byte) {
	t.Helper()
	var encoded bytes.Buffer
	err := message.BtcEncode(&encoded, wire.ProtocolVersion, wire.BaseEncoding)
	if err != nil {
		t.Fatal(err)
	}
	if actual := encoded.Bytes(); !bytes.Equal(actual, expected) {
		t.Fatalf("%s payload %x, want %x", message.Command(), actual, expected)
	}
}
