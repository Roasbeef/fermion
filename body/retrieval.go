package body

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/pir/xor"
)

var ErrPage = errors.New("malformed or incomplete body pages")

const (
	pageHeader = 8
	maxPages   = 4096
	// Version (1 byte), domain (72) and request token (16), matching
	// the existing locator demo frame.
	frameOverhead = 89
)

// Encoding is an experimental proof payload with a big-endian transaction
// length, the stripped transaction, then the fixed-depth Bitcoin Merkle path.
func (body StrippedBody) Encoding() ([]byte, error) {
	if len(body.Transaction) == 0 || len(body.Transaction) > maxBodyBytes ||
		len(body.Siblings) > proofDepth(maxTxCount) {
		return nil, ErrEvidence
	}

	raw := make([]byte, 4, 4+len(body.Transaction)+len(body.Siblings)*chainhash.HashSize)
	binary.BigEndian.PutUint32(raw, uint32(len(body.Transaction)))
	raw = append(raw, body.Transaction...)
	for _, sibling := range body.Siblings {
		raw = append(raw, sibling[:]...)
	}
	return raw, nil
}

// VerifyEncoding verifies an exact proof payload, including the absence of
// trailing bytes. It handles both the direct and paginated profiles.
func VerifyEncoding(header wire.BlockHeader, locator Locator, raw []byte) (*wire.MsgTx, error) {
	if len(raw) < 4 || locator.Count == 0 || locator.Count > maxTxCount {
		return nil, ErrEvidence
	}
	size := binary.BigEndian.Uint32(raw)
	depth := proofDepth(locator.Count)
	if size > maxBodyBytes || len(raw) != 4+int(size)+depth*chainhash.HashSize {
		return nil, ErrEvidence
	}

	stripped := StrippedBody{
		Transaction: raw[4 : 4+size],
		Siblings:    make([]chainhash.Hash, depth),
	}
	for i := range stripped.Siblings {
		offset := 4 + int(size) + i*chainhash.HashSize
		copy(stripped.Siblings[i][:], raw[offset:])
	}
	return VerifyStripped(header, locator, stripped)
}

// Pages constructs a fixed public budget of rows. Each row begins with its
// uint32 big-endian ordinal and payload length, followed by a chunk and
// zero padding. Empty rows at the end cover the unused read budget.
func Pages(raw []byte, rowSize, rounds int) ([][]byte, error) {
	if rowSize <= pageHeader || rowSize > xor.MaxRowSize ||
		rounds < 1 || rounds > maxPages ||
		len(raw) > (rowSize-pageHeader)*rounds {
		return nil, ErrPage
	}

	rows := make([][]byte, rounds)
	for i := range rows {
		row := make([]byte, rowSize)
		chunkSize := min(len(raw), rowSize-pageHeader)
		binary.BigEndian.PutUint32(row, uint32(i))
		binary.BigEndian.PutUint32(row[4:], uint32(chunkSize))
		copy(row[pageHeader:], raw[:chunkSize])
		raw = raw[chunkSize:]
		rows[i] = row
	}
	return rows, nil
}

// Replica supplies one answer for its query share. The caller provides
// independent operators and transport timeouts.
type Replica func(xor.Query) (xor.Answer, error)

// Transfer counts the agreed experimental frames, in bytes across both
// replicas. It excludes transport, retries and any preceding locator reads.
type Transfer struct {
	Request int
	Reply   int
}

// ReadPadded reads exactly rounds fixed-size rows beginning at first. The
// caller derives first from the already authenticated profile layout: a
// script's extent for private pages or a transaction slot for second lookup.
// Any rejected or missing page keeps the complete body unavailable.
func ReadPadded(header wire.BlockHeader, locator Locator, domain xor.Domain,
	first uint32, rounds int, replicas [2]Replica) (*wire.MsgTx, Transfer, error) {

	if err := domain.Validate(); err != nil {
		return nil, Transfer{}, err
	}
	rowSize := int(domain.Shape.RowSize)
	if rowSize <= pageHeader || rounds < 1 || rounds > maxPages ||
		uint64(first)+uint64(rounds) > uint64(domain.Shape.RowCount) ||
		replicas[0] == nil || replicas[1] == nil {
		return nil, Transfer{}, ErrPage
	}
	var transfer Transfer
	var raw []byte
	var readErr error
	tail := false
	for i := range rounds {
		queries, request, err := xor.NewQueries(domain, first+uint32(i))
		if err != nil {
			return nil, transfer, err
		}
		var answers [2]xor.Answer
		for role, replica := range replicas {
			transfer.Request += frameOverhead + len(queries[role].Selector)
			answer, err := replica(queries[role])
			if err != nil {
				readErr = fmt.Errorf("%w: %v", ErrPage, err)
				continue
			}
			transfer.Reply += frameOverhead + len(answer.Data)
			answers[role] = answer
		}
		row, err := request.Combine(answers)
		if err != nil {
			readErr = fmt.Errorf("%w: %v", ErrPage, err)
			continue
		}

		n := binary.BigEndian.Uint32(row[4:])
		if binary.BigEndian.Uint32(row) != uint32(i) ||
			n > uint32(rowSize-pageHeader) || (tail && n != 0) ||
			len(raw)+int(n) > maxBodyBytes+4+chainhash.HashSize*proofDepth(maxTxCount) {
			readErr = ErrPage
			continue
		}
		for _, b := range row[pageHeader+int(n):] {
			if b != 0 {
				readErr = ErrPage
			}
		}
		raw = append(raw, row[pageHeader:pageHeader+int(n)]...)
		tail = n < uint32(rowSize-pageHeader)
	}
	if readErr != nil {
		return nil, transfer, readErr
	}

	tx, err := VerifyEncoding(header, locator, raw)
	return tx, transfer, err
}

// DirectRequestBytes is the flattened direct application request: block
// hash (32 bytes) followed by zero-based position (uint32 big endian).
func DirectRequestBytes(locator Locator) [36]byte {
	var request [36]byte
	copy(request[:], locator.BlockHash[:])
	binary.BigEndian.PutUint32(request[32:], locator.Position)
	return request
}

// UniqueLocators preserves first occurrence order. Duplicate receive or spend
// events continue to belong to the caller's history.
func UniqueLocators(locators []Locator) ([]Locator, error) {
	type slot struct {
		block    chainhash.Hash
		position uint32
	}
	seen := make(map[slot]Locator)
	var unique []Locator
	for _, locator := range locators {
		key := slot{locator.BlockHash, locator.Position}
		prior, ok := seen[key]
		if ok {
			if prior != locator {
				return nil, ErrEvidence
			}
			continue
		}
		seen[key] = locator
		unique = append(unique, locator)
	}
	return unique, nil
}
