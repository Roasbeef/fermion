package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/pir/xor"
)

// A demo frame carries version, snapshot ID, table ID, dimensions and a
// correlation token, followed by the selector share or answer share.
const (
	frameVersion = 1
	frameHeader  = 1 + 32 + 32 + 4 + 4 + 16
)

type handler func([]byte) ([]byte, error)

// Each replica processes only its own selector share.
func serve(db *xor.Database, selectorSize int) handler {
	domain := db.Domain()
	return func(packet []byte) ([]byte, error) {
		token, selector, err := decodeFrame(packet, domain,
			selectorSize)
		if err != nil {
			return nil, err
		}
		answer, err := db.Answer(xor.Query{
			Domain: domain, Token: token, Selector: selector,
		})
		if err != nil {
			return nil, err
		}
		encoded := encodeFrame(answer.Domain, answer.Token, answer.Data)
		return encoded, nil
	}
}

func encodeFrame(domain xor.Domain, token [16]byte, body []byte) []byte {
	frame := make([]byte, 1, frameHeader+len(body))
	frame[0] = frameVersion
	frame = append(frame, domain.SnapshotID[:]...)
	frame = append(frame, domain.TableID[:]...)
	frame = binary.BigEndian.AppendUint32(frame, domain.Shape.RowCount)
	frame = binary.BigEndian.AppendUint32(frame, domain.Shape.RowSize)
	frame = append(frame, token[:]...)
	return append(frame, body...)
}

func decodeFrame(frame []byte, domain xor.Domain, bodySize int) (
	[16]byte, []byte, error) {

	var token [16]byte
	if len(frame) != frameHeader+bodySize || frame[0] != frameVersion {
		return token, nil, errors.New("invalid frame version or length")
	}
	rows := binary.BigEndian.Uint32(frame[65:69])
	width := binary.BigEndian.Uint32(frame[69:73])
	if !bytes.Equal(frame[1:33], domain.SnapshotID[:]) ||
		!bytes.Equal(frame[33:65], domain.TableID[:]) ||
		rows != domain.Shape.RowCount || width != domain.Shape.RowSize {

		return token, nil, errors.New("wrong PIR frame domain")
	}
	copy(token[:], frame[73:frameHeader])
	return token, frame[frameHeader:], nil
}

// Each row contains its proof siblings, so the client can fetch the path
// with the same private read as the row.
func proofTable(snapshot *archive.Snapshot) (xor.Domain, []byte, error) {
	manifest := snapshot.Manifest()
	depth := manifest.ProofDepth()
	identifier := sha256.Sum256([]byte("fermion-pir/rows-and-proofs/v1"))
	domain := xor.Domain{
		SnapshotID: snapshot.Root(),
		TableID:    identifier,
		Shape: xor.Shape{
			RowCount: manifest.RowCount,
			RowSize:  uint32(archive.RowSize + sha256.Size*depth),
		},
	}
	if err := domain.Validate(); err != nil {
		return xor.Domain{}, nil, err
	}
	capacity := int(manifest.RowCount) * int(domain.Shape.RowSize)
	image := make([]byte, 0, capacity)
	for i := uint32(0); i < manifest.RowCount; i++ {
		row, err := snapshot.Row(i)
		if err != nil {
			return xor.Domain{}, nil, err
		}
		proof, err := snapshot.Proof(i)
		if err != nil {
			return xor.Domain{}, nil, err
		}
		if len(row) != archive.RowSize || proof.Index != i ||
			len(proof.Siblings) != depth {

			return xor.Domain{}, nil, errors.New("invalid table row")
		}
		image = append(image, row...)
		for _, sibling := range proof.Siblings {
			image = append(image, sibling[:]...)
		}
	}
	return domain, image, nil
}

// NewDatabase clones the image for each handler.
func replicaTable(snapshot *archive.Snapshot) (xor.Domain, [2]handler, error) {
	var peers [2]handler
	domain, image, err := proofTable(snapshot)
	if err != nil {
		return xor.Domain{}, peers, err
	}
	selectorSize, err := domain.Shape.SelectorSize()
	if err != nil {
		return xor.Domain{}, peers, err
	}
	for i := range peers {
		db, err := xor.NewDatabase(domain, image)
		if err != nil {
			return xor.Domain{}, peers, err
		}
		peers[i] = serve(db, selectorSize)
	}
	return domain, peers, nil
}

// Padding-round bytes are a subset of the transmitted totals.
type budget struct {
	Reads           uint64 `json:"logical_reads"`
	Queries         uint64 `json:"endpoint_queries"`
	RequestBytes    uint64 `json:"request_bytes"`
	ResponseBytes   uint64 `json:"response_bytes"`
	HeaderBytes     uint64 `json:"frame_header_bytes"`
	SelectorBytes   uint64 `json:"selector_bytes"`
	SelectorPadding uint64 `json:"unused_selector_bits"`
	ArchiveBytes    uint64 `json:"archive_row_share_bytes"`
	ProofBytes      uint64 `json:"proof_share_bytes"`
	PaddingReads    uint64 `json:"padding_reads"`
	PaddingRequest  uint64 `json:"padding_request_bytes"`
	PaddingResponse uint64 `json:"padding_response_bytes"`
}

type transport struct {
	domain xor.Domain
	peers  [2]handler
	budget budget
}

func (t *transport) read(index uint32, padding bool) (
	archive.ProvenRow, error) {

	queries, request, err := xor.NewQueries(t.domain, index)
	if err != nil {
		return archive.ProvenRow{}, err
	}
	t.budget.Reads++
	if padding {
		t.budget.PaddingReads++
	}

	var answers [2]xor.Answer
	var exchangeErr error
	rowBytes := int(t.domain.Shape.RowSize)
	for i, peer := range t.peers {
		q := queries[i]
		packet := encodeFrame(q.Domain, q.Token, q.Selector)
		response, err := peer(packet)
		t.countExchange(len(q.Selector), len(packet), len(response),
			padding)
		if err == nil {
			var token [16]byte
			var body []byte
			token, body, err = decodeFrame(response, t.domain,
				rowBytes)
			answers[i] = xor.Answer{
				Domain: t.domain, Token: token, Data: body,
			}
		}
		if err != nil && exchangeErr == nil {
			exchangeErr = fmt.Errorf("replica %d: %w", i+1, err)
		}
	}
	if exchangeErr != nil {
		return archive.ProvenRow{}, exchangeErr
	}
	data, err := request.Combine(answers)
	if err != nil {
		return archive.ProvenRow{}, err
	}
	depth := (len(data) - archive.RowSize) / sha256.Size
	siblings := make([]archive.Hash, depth)
	for i := range siblings {
		start := archive.RowSize + sha256.Size*i
		copy(siblings[i][:], data[start:start+sha256.Size])
	}
	return archive.ProvenRow{
		Data:  data[:archive.RowSize],
		Proof: archive.Proof{Index: index, Siblings: siblings},
	}, nil
}

func (t *transport) countExchange(selector, request, response int,
	padding bool) {

	x := &t.budget
	x.Queries++
	x.RequestBytes += uint64(request)
	x.ResponseBytes += uint64(response)
	x.SelectorBytes += uint64(selector)
	x.SelectorPadding += uint64(selector*8 - int(t.domain.Shape.RowCount))
	header := min(response, frameHeader)
	x.HeaderBytes += uint64(frameHeader + header)
	archiveBytes := min(response-header, archive.RowSize)
	x.ArchiveBytes += uint64(archiveBytes)
	x.ProofBytes += uint64(response - header - archiveBytes)
	if padding {
		x.PaddingRequest += uint64(request)
		x.PaddingResponse += uint64(response)
	}
}
