//go:build integration

package integration_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/rangefilter"
)

// TestRangeFilterSimnet authenticates an object from a real btcd peer against
// a local projection derived from the canonical simnet genesis block.
func TestRangeFilterSimnet(t *testing.T) {
	genesis := chaincfg.SimNetParams.GenesisBlock
	genesisHash := *chaincfg.SimNetParams.GenesisHash
	if genesis.BlockHash() != genesisHash || len(genesis.Transactions) != 1 {
		t.Fatal("expected the canonical coinbase-only simnet genesis block")
	}

	// Genesis has no spent prevouts. Its transaction outputs are the
	// independent source for construction and client-side verification.
	var scripts [][]byte
	for _, output := range genesis.Transactions[0].TxOut {
		scripts = append(scripts, bytes.Clone(output.PkScript))
	}
	source := []rangefilter.Block{{
		Height:   0,
		Hash:     genesisHash,
		PrevHash: genesis.Header.PrevBlock,
		Outputs:  scripts,
	}}
	const network = uint32(wire.SimNet)
	want, err := rangefilter.Build(network, source)
	if err != nil {
		t.Fatalf("build genesis range: %v", err)
	}
	path := filepath.Join(t.TempDir(), "genesis.frc")
	if err := os.WriteFile(path, want, 0600); err != nil {
		t.Fatalf("write genesis range: %v", err)
	}

	client, p2p := startNode(t, "--experimentalrangecfilter="+path)
	activeHash, err := client.GetBlockHash(0)
	if err != nil || activeHash == nil || *activeHash != genesisHash {
		t.Fatalf("active genesis = %v, err = %v, want %s",
			activeHash, err, genesisHash)
	}
	peer := connectPeer(t, p2p, 0)
	peer.write(&rangeQuery{first: genesisHash, last: genesisHash})
	received := readRangeReply(peer)
	if !bytes.Equal(received, want) {
		t.Fatalf("peer served %x, want exact precomputed object %x", received, want)
	}

	verified, err := rangefilter.Verify(received, network, source)
	if err != nil {
		t.Fatalf("verify against local genesis: %v", err)
	}
	descriptor, ok := verified.Descriptor()
	if !ok || descriptor != (rangefilter.Descriptor{
		Network: network, FirstHash: genesisHash, LastHash: genesisHash,
	}) {
		t.Fatalf("unexpected authenticated scope: %+v, ok = %v", descriptor, ok)
	}
	if match, err := verified.MatchAny(scripts); err != nil || !match {
		t.Fatalf("genesis output query has match = %v, err = %v", match, err)
	}

	wrongBranch := append([]rangefilter.Block(nil), source...)
	wrongBranch[0].Hash[0] ^= 1
	omittedOutputs := append([]rangefilter.Block(nil), source...)
	omittedOutputs[0].Outputs = nil
	for _, test := range []struct {
		name   string
		net    uint32
		source []rangefilter.Block
	}{
		{"wrong network", network + 1, source},
		{"wrong branch", network, wrongBranch},
		{"omitted outputs", network, omittedOutputs},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := rangefilter.Verify(received, test.net, test.source)
			if !errors.Is(err, rangefilter.ErrMismatch) {
				t.Fatalf("Verify error = %v, want ErrMismatch", err)
			}
			match, err := result.MatchAny(scripts)
			if !match || !errors.Is(err, rangefilter.ErrUnverified) {
				t.Fatalf("unverified query has match = %v, err = %v", match, err)
			}
		})
	}
}

// rangeQuery lets this test exercise the range protocol with the existing
// stage-only wire dependency. The shared wire package writes the envelope.
type rangeQuery struct {
	first chainhash.Hash
	last  chainhash.Hash
}

func (q *rangeQuery) BtcEncode(w io.Writer, _ uint32, _ wire.MessageEncoding) error {
	var payload [2 * chainhash.HashSize]byte
	copy(payload[:chainhash.HashSize], q.first[:])
	copy(payload[chainhash.HashSize:], q.last[:])
	_, err := w.Write(payload[:])
	return err
}

func (q *rangeQuery) BtcDecode(r io.Reader, _ uint32, _ wire.MessageEncoding) error {
	if _, err := io.ReadFull(r, q.first[:]); err != nil {
		return err
	}
	_, err := io.ReadFull(r, q.last[:])
	return err
}

func (*rangeQuery) Command() string                { return "getcfrange" }
func (*rangeQuery) MaxPayloadLength(uint32) uint32 { return 2 * chainhash.HashSize }

func readRangeReply(peer testPeer) []byte {
	peer.t.Helper()
	reader := bufio.NewReader(peer.conn)
	for {
		header, err := reader.Peek(wire.MessageHeaderSize)
		if err != nil {
			peer.t.Fatalf("read range reply header: %v", err)
		}
		if string(bytes.TrimRight(header[4:16], "\x00")) == "cfrange" {
			return readRangePayload(peer.t, reader)
		}

		// Decode ordinary peer traffic with the shared wire reader and
		// answer pings while waiting for the experimental reply.
		message, _, err := wire.ReadMessage(reader, wire.ProtocolVersion, wire.SimNet)
		if err != nil {
			peer.t.Fatalf("read ordinary traffic while awaiting range reply: %v", err)
		}
		if ping, ok := message.(*wire.MsgPing); ok {
			peer.write(wire.NewMsgPong(ping.Nonce))
		}
	}
}

func readRangePayload(t *testing.T, reader io.Reader) []byte {
	t.Helper()
	var header [wire.MessageHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		t.Fatalf("consume range reply header: %v", err)
	}
	if magic := binary.LittleEndian.Uint32(header[:4]); magic != uint32(wire.SimNet) {
		t.Fatalf("range reply network = %08x, want simnet", magic)
	}
	length := binary.LittleEndian.Uint32(header[16:20])
	maxLength := uint32(wire.VarIntSerializeSize(rangefilter.MaxObjectSize)) +
		rangefilter.MaxObjectSize
	if length > maxLength {
		t.Fatalf("range reply payload is too large: %d", length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(reader, payload); err != nil {
		t.Fatalf("read range reply payload: %v", err)
	}
	checksum := chainhash.DoubleHashH(payload)
	if !bytes.Equal(header[20:24], checksum[:4]) {
		t.Fatal("invalid Bitcoin message checksum for range reply")
	}

	body := bytes.NewReader(payload)
	object, err := wire.ReadVarBytes(body, wire.ProtocolVersion,
		rangefilter.MaxObjectSize, "range object")
	if err != nil || body.Len() != 0 {
		t.Fatalf("decode range object: %v (%d trailing bytes)", err, body.Len())
	}
	return object
}
