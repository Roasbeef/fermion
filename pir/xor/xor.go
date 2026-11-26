package xor

import (
	"bytes"
	"crypto/rand"
	"errors"
)

const (
	// MaxRows bounds the selector at 128 KiB.
	MaxRows = 1 << 20

	// MaxRowSize bounds one response's row data at 64 KiB.
	MaxRowSize = 64 << 10

	// MaxImageSize bounds memory and per-query database scan work.
	MaxImageSize = 256 << 20
)

var (
	// ErrShape indicates invalid dimensions or a table above the size cap.
	ErrShape = errors.New("invalid PIR table shape")

	// ErrDomain indicates invalid identifiers or mismatched table metadata.
	ErrDomain = errors.New("invalid or mismatched PIR domain")

	// ErrIndex indicates a requested row outside the table.
	ErrIndex = errors.New("PIR row index out of range")

	// ErrImage indicates the database image does not have the declared size.
	ErrImage = errors.New("invalid PIR database image")

	// ErrSelector indicates invalid selector length or unused bits.
	ErrSelector = errors.New("invalid PIR selector")

	// ErrAnswer indicates an answer share of the wrong length.
	ErrAnswer = errors.New("invalid PIR answer size")

	// ErrToken indicates an answer for a different request.
	ErrToken = errors.New("PIR answer request token mismatch")
)

// Shape is the public layout shared by both replicas.
type Shape struct {
	RowCount uint32
	RowSize  uint32
}

// Validate checks the row count, row size, and total image size.
func (s Shape) Validate() error {
	if s.RowCount == 0 || s.RowCount > MaxRows ||
		s.RowSize == 0 || s.RowSize > MaxRowSize ||
		uint64(s.RowCount)*uint64(s.RowSize) > MaxImageSize {

		return ErrShape
	}

	return nil
}

// SelectorSize returns the number of bytes in one packed query selector.
func (s Shape) SelectorSize() (int, error) {
	if err := s.Validate(); err != nil {
		return 0, err
	}

	return s.selectorSize(), nil
}

func (s Shape) selectorSize() int {
	return int((s.RowCount + 7) / 8)
}

// Domain binds a query to a table and its accepted snapshot. The caller
// selects both IDs independently of replica replies before querying.
type Domain struct {
	SnapshotID [32]byte
	TableID    [32]byte
	Shape      Shape
}

// Validate checks the public domain, reserving zero identifiers.
func (d Domain) Validate() error {
	if d.SnapshotID == ([32]byte{}) || d.TableID == ([32]byte{}) {
		return ErrDomain
	}

	return d.Shape.Validate()
}

// Query is one replica's request. Selector bit i is the low-to-high bit
// i % 8 of byte i / 8. The high bits after the last row are zero. A token
// is scoped to the replica that receives it.
type Query struct {
	Domain   Domain
	Token    [16]byte
	Selector []byte
}

// Validate checks public metadata and the canonical packed selector.
func (q Query) Validate() error {
	if err := q.Domain.Validate(); err != nil {
		return err
	}

	shape := q.Domain.Shape
	if len(q.Selector) != shape.selectorSize() {
		return ErrSelector
	}
	if q.Selector[len(q.Selector)-1]&^lastByteMask(shape.RowCount) != 0 {
		return ErrSelector
	}

	return nil
}

// Answer is one replica's fixed-size XOR of the selected rows.
type Answer struct {
	Domain Domain
	Token  [16]byte
	Data   []byte
}

// Validate checks the domain and row length of one answer.
func (a Answer) Validate() error {
	if err := a.Domain.Validate(); err != nil {
		return err
	}
	if len(a.Data) != int(a.Domain.Shape.RowSize) {
		return ErrAnswer
	}

	return nil
}

// Request retains the expected domain and replica tokens for one lookup.
type Request struct {
	domain Domain
	tokens [2][16]byte
}

// NewQueries makes a fresh query for each replica. Send each query to its
// own operator and keep the Request for the corresponding pair of answers.
func NewQueries(domain Domain, index uint32) ([2]Query, Request, error) {
	if err := domain.Validate(); err != nil {
		return [2]Query{}, Request{}, err
	}
	if index >= domain.Shape.RowCount {
		return [2]Query{}, Request{}, ErrIndex
	}

	mask := make([]byte, domain.Shape.selectorSize())
	if _, err := rand.Read(mask); err != nil {
		return [2]Query{}, Request{}, err
	}

	request := Request{domain: domain}
	for i := range request.tokens {
		if _, err := rand.Read(request.tokens[i][:]); err != nil {
			return [2]Query{}, Request{}, err
		}
	}

	// Distinct role bits keep tokens disjoint even if the random portions
	// coincide. The remaining bits are independent between replicas.
	request.tokens[0][0] &^= 1
	request.tokens[1][0] |= 1

	selectors := shareSelectors(mask, domain.Shape.RowCount, index)
	var queries [2]Query
	for i := range queries {
		queries[i] = Query{
			Domain:   domain,
			Token:    request.tokens[i],
			Selector: selectors[i],
		}
	}

	return queries, request, nil
}

// shareSelectors canonicalizes a random mask and draws the second selector
// by toggling the requested row. The returned selectors own separate bytes.
func shareSelectors(mask []byte, rows, index uint32) [2][]byte {
	mask[len(mask)-1] &= lastByteMask(rows)
	other := bytes.Clone(mask)
	other[index/8] ^= 1 << (index % 8)
	return [2][]byte{mask, other}
}

func lastByteMask(rows uint32) byte {
	if used := rows % 8; used != 0 {
		return (1 << used) - 1
	}

	return 0xff
}

// Combine checks the answers in query order and returns a fresh reconstructed
// row. The caller authenticates the row against the accepted commitment.
func (r Request) Combine(answers [2]Answer) ([]byte, error) {
	if err := r.domain.Validate(); err != nil {
		return nil, err
	}

	for i, answer := range answers {
		if answer.Domain != r.domain {
			return nil, ErrDomain
		}
		if answer.Token != r.tokens[i] {
			return nil, ErrToken
		}
		if err := answer.Validate(); err != nil {
			return nil, err
		}
	}

	row := make([]byte, r.domain.Shape.RowSize)
	for i := range row {
		row[i] = answers[0].Data[i] ^ answers[1].Data[i]
	}

	return row, nil
}

// Database is one immutable replica. Answer calls may run concurrently.
type Database struct {
	domain Domain
	rows   []byte
}

// NewDatabase validates the shape and takes an independent copy of its
// row-major image.
func NewDatabase(domain Domain, rows []byte) (*Database, error) {
	if err := domain.Validate(); err != nil {
		return nil, err
	}

	shape := domain.Shape
	size := int(uint64(shape.RowCount) * uint64(shape.RowSize))
	if len(rows) != size {
		return nil, ErrImage
	}

	return &Database{domain: domain, rows: bytes.Clone(rows)}, nil
}

// Domain returns the replica's snapshot and table metadata.
func (d *Database) Domain() Domain {
	return d.domain
}

// Answer computes one response share. Every valid query reads every row and
// produces exactly one row's worth of data. Validation errors depend only on
// the request and public metadata.
func (d *Database) Answer(query Query) (Answer, error) {
	if d == nil || len(d.rows) == 0 {
		return Answer{}, ErrImage
	}
	if query.Domain != d.domain {
		return Answer{}, ErrDomain
	}
	if err := query.Validate(); err != nil {
		return Answer{}, err
	}

	rowSize := int(d.domain.Shape.RowSize)
	result := make([]byte, rowSize)
	offset := 0
	for i := range d.domain.Shape.RowCount {
		selected := (query.Selector[i/8] >> (i % 8)) & 1
		mask := byte(0) - selected
		row := d.rows[offset : offset+rowSize]
		for j, value := range row {
			result[j] ^= value & mask
		}

		offset += rowSize
	}

	return Answer{
		Domain: d.domain,
		Token:  query.Token,
		Data:   result,
	}, nil
}
