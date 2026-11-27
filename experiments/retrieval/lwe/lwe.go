// Package lwe implements a single-server private row read in the style of
// SimplePIR (Henzinger, Hong, Corrigan-Gibbs, Meiklejohn and Vaikuntanathan,
// USENIX Security 2023) in portable Go.
//
// The server arranges the table as a matrix D over Z_p and publishes a hint
// H = D*A for a public pseudorandom matrix A. A client downloads the hint
// once per snapshot. To read a column it sends the LWE encryption
// A*s + e + floor(q/p)*u of a unit vector u, receives D times that vector,
// and removes H*s. One answer carries a whole column, so a record occupies
// a run of entries in one column.
//
// The parameters are the published set: secret dimension 1,024, modulus
// 2^32 and rounded Gaussian errors with standard deviation 6.4. The paper
// gives 128-bit security for that set with up to 2^20 samples per secret,
// and this package refuses wider matrices. The plaintext modulus is the
// largest power of two for which the paper's correctness bound leaves a
// decoding failure probability below 2^-40. This package makes no security
// claim of its own.
//
// The package exists to measure the shape of a hint-based single-server
// scheme on the same machine and records as the two-server reads: the
// one-time hint, the per-query upload and download, and scalar server
// throughput. It is unoptimized, draws errors with a non-constant-time
// sampler and has not been reviewed. Do not use it to protect real queries.
package lwe

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"math"
	mrand "math/rand/v2"
	"sync"
)

const (
	// SecretDim is the LWE secret dimension n.
	SecretDim = 1 << 10

	// ErrorStdDev is the standard deviation of the error distribution.
	ErrorStdDev = 6.4

	// MaxColumns is the largest number of LWE samples one query may
	// contain under the published parameter set.
	MaxColumns = 1 << 20

	// wordBytes is the wire size of one element of Z_q.
	wordBytes = 4

	// failureSigmas bounds the error tail at 2^-40 for a subgaussian
	// sum: sqrt(2 ln(2/2^-40)).
	failureSigmas = 7.54
)

var (
	// ErrShape indicates table dimensions outside the supported range.
	ErrShape = errors.New("lwe: unsupported table shape")

	// ErrIndex indicates a record outside the table.
	ErrIndex = errors.New("lwe: record index out of range")

	// ErrSize indicates a message of the wrong length.
	ErrSize = errors.New("lwe: wrong message size")
)

// Params fixes the public matrix layout for one table shape.
type Params struct {
	// Records and RecordBytes describe the logical table.
	Records     uint32
	RecordBytes int

	// PlainBits is log2 of the plaintext modulus p.
	PlainBits int

	// Rows and Columns are the dimensions of D. One column stacks
	// PerColumn whole records of EntriesPerRecord entries each.
	Rows             int
	Columns          int
	PerColumn        int
	EntriesPerRecord int

	// Seed derives the public matrix A.
	Seed [32]byte
}

// plainBits returns the widest power-of-two plaintext modulus that decodes
// a query over the given number of columns. With table entries centered in
// [-p/2, p/2) the error term is a sum of that many products, so its tail
// is bounded by failureSigmas * sigma * (p/2) * sqrt(columns). Decoding
// needs that below q/(2p).
func plainBits(columns int) int {
	bound := math.Pow(2, 32) /
		(failureSigmas * ErrorStdDev * math.Sqrt(float64(columns)))

	return int(math.Floor(math.Log2(bound) / 2))
}

// NewParams lays out a table as a roughly square matrix.
func NewParams(records uint32, recordBytes int, seed [32]byte) (
	Params, error) {

	if records == 0 || recordBytes <= 0 || recordBytes > 1<<16 {
		return Params{}, ErrShape
	}

	// Start from the plaintext width of a square layout and shrink it
	// until the resulting column count still decodes.
	p := Params{Records: records, RecordBytes: recordBytes, Seed: seed}
	for bits := 10; bits >= 1; bits-- {
		entries := (8*recordBytes + bits - 1) / bits
		total := float64(records) * float64(entries)
		perColumn := max(int(math.Sqrt(total))/entries, 1)
		columns := (int(records) + perColumn - 1) / perColumn
		if columns > MaxColumns {
			// Taller columns keep the sample count in range.
			perColumn = (int(records) + MaxColumns - 1) / MaxColumns
			columns = (int(records) + perColumn - 1) / perColumn
		}
		if plainBits(columns) < bits {
			continue
		}
		rows := perColumn * entries
		if rows > 1<<24 {
			return Params{}, ErrShape
		}
		p.PlainBits, p.EntriesPerRecord = bits, entries
		p.PerColumn, p.Columns, p.Rows = perColumn, columns, rows

		return p, nil
	}

	return Params{}, ErrShape
}

// HintBytes returns the one-time download each client needs per snapshot.
func (p Params) HintBytes() uint64 {
	return uint64(p.Rows) * SecretDim * wordBytes
}

// QueryBytes returns the upload for one read.
func (p Params) QueryBytes() int { return p.Columns * wordBytes }

// AnswerBytes returns the download for one read.
func (p Params) AnswerBytes() int { return p.Rows * wordBytes }

// publicMatrix expands the seed into row j of A, for column j of D.
func (p Params) publicMatrix() []uint32 {
	a := make([]uint32, p.Columns*SecretDim)
	stream := mrand.NewChaCha8(p.Seed)
	for i := 0; i < len(a); i += 2 {
		word := stream.Uint64()
		a[i] = uint32(word)
		if i+1 < len(a) {
			a[i+1] = uint32(word >> 32)
		}
	}

	return a
}

// Server holds the table as matrix entries and its hint.
type Server struct {
	params Params
	data   []uint16
	hint   []uint32
}

// NewServer encodes the row-major image and computes the hint. The hint
// costs SecretDim times the work of answering one query.
func NewServer(p Params, image []byte) (*Server, error) {
	if len(image) != int(p.Records)*p.RecordBytes || p.Rows == 0 {
		return nil, ErrShape
	}

	// Entry (r, c) is stored at r*Columns + c so a query is one pass
	// along each matrix row.
	s := &Server{params: p, data: make([]uint16, p.Rows*p.Columns)}
	mask := uint64(1)<<p.PlainBits - 1
	for record := range int(p.Records) {
		column := record / p.PerColumn
		base := (record % p.PerColumn) * p.EntriesPerRecord
		raw := image[record*p.RecordBytes:][:p.RecordBytes]

		// Pack the record's bits little-endian into PlainBits-wide
		// entries.
		var acc uint64
		have, entry := 0, 0
		for _, b := range raw {
			acc |= uint64(b) << have
			have += 8
			for have >= p.PlainBits {
				s.data[(base+entry)*p.Columns+column] =
					uint16(acc & mask)
				acc >>= p.PlainBits
				have -= p.PlainBits
				entry++
			}
		}
		if have > 0 {
			s.data[(base+entry)*p.Columns+column] = uint16(acc)
		}
	}

	a := p.publicMatrix()
	s.hint = make([]uint32, p.Rows*SecretDim)
	half, modulus := uint32(1)<<(p.PlainBits-1), uint32(1)<<p.PlainBits
	parallel(p.Rows, func(lo, hi int) {
		for r := lo; r < hi; r++ {
			out := s.hint[r*SecretDim:][:SecretDim]
			row := s.data[r*p.Columns:][:p.Columns]
			for c, entry := range row {
				// Center the entry so the error term stays small.
				d := uint32(entry)
				if d >= half {
					d -= modulus
				}
				if d == 0 {
					continue
				}
				arow := a[c*SecretDim:][:SecretDim]
				for k := range out {
					out[k] += d * arow[k]
				}
			}
		}
	})

	return s, nil
}

func parallel(n int, work func(lo, hi int)) {
	const workers = 8
	var wg sync.WaitGroup
	for w := range workers {
		lo, hi := n*w/workers, n*(w+1)/workers
		if lo < hi {
			wg.Go(func() { work(lo, hi) })
		}
	}
	wg.Wait()
}

// Hint returns the serialized hint, little-endian uint32 words in row
// order.
func (s *Server) Hint() []byte {
	out := make([]byte, 0, len(s.hint)*wordBytes)
	for _, word := range s.hint {
		out = binary.LittleEndian.AppendUint32(out, word)
	}

	return out
}

// ScanBytes returns the bytes of matrix storage one answer reads.
func (s *Server) ScanBytes() uint64 { return uint64(len(s.data)) * 2 }

// Answer multiplies the table by a query of Columns little-endian uint32
// words and returns Rows words. Every entry is read for every query.
func (s *Server) Answer(query []byte) ([]byte, error) {
	p := s.params
	if len(query) != p.QueryBytes() {
		return nil, ErrSize
	}
	q := make([]uint32, p.Columns)
	for i := range q {
		q[i] = binary.LittleEndian.Uint32(query[i*wordBytes:])
	}

	half, modulus := uint32(1)<<(p.PlainBits-1), uint32(1)<<p.PlainBits
	out := make([]byte, p.AnswerBytes())
	for r := range p.Rows {
		row := s.data[r*p.Columns:][:p.Columns]
		var sum uint32
		for c, entry := range row {
			d := uint32(entry)
			if d >= half {
				d -= modulus
			}
			sum += d * q[c]
		}
		binary.LittleEndian.PutUint32(out[r*wordBytes:], sum)
	}

	return out, nil
}

// Client holds the hint for one snapshot.
type Client struct {
	params Params
	a      []uint32
	hint   []uint32
}

// NewClient parses a downloaded hint. Authenticating the hint and the
// recovered records is the caller's responsibility.
func NewClient(p Params, hint []byte) (*Client, error) {
	if uint64(len(hint)) != p.HintBytes() {
		return nil, ErrSize
	}
	c := &Client{
		params: p, a: p.publicMatrix(),
		hint: make([]uint32, p.Rows*SecretDim),
	}
	for i := range c.hint {
		c.hint[i] = binary.LittleEndian.Uint32(hint[i*wordBytes:])
	}

	return c, nil
}

// Pending is the client secret for one outstanding query.
type Pending struct {
	record uint32
	secret []uint32
}

// Query encrypts the column holding the record under a fresh secret.
func (c *Client) Query(record uint32) ([]byte, Pending, error) {
	p := c.params
	if record >= p.Records {
		return nil, Pending{}, ErrIndex
	}

	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, Pending{}, err
	}
	stream := mrand.New(mrand.NewChaCha8(seed))
	secret := make([]uint32, SecretDim)
	for i := range secret {
		secret[i] = stream.Uint32()
	}

	column := int(record) / p.PerColumn
	delta := uint32(1) << (32 - p.PlainBits)
	out := make([]byte, p.QueryBytes())
	for j := range p.Columns {
		arow := c.a[j*SecretDim:][:SecretDim]
		var sum uint32
		for k, s := range secret {
			sum += arow[k] * s
		}
		sum += uint32(int32(math.Round(
			stream.NormFloat64() * ErrorStdDev,
		)))
		if j == column {
			sum += delta
		}
		binary.LittleEndian.PutUint32(out[j*wordBytes:], sum)
	}

	return out, Pending{record: record, secret: secret}, nil
}

// Recover decodes the record from the server's answer.
func (c *Client) Recover(pending Pending, answer []byte) ([]byte, error) {
	p := c.params
	if len(answer) != p.AnswerBytes() || len(pending.secret) != SecretDim {
		return nil, ErrSize
	}

	shift := 32 - p.PlainBits
	mask := uint32(1)<<p.PlainBits - 1
	base := (int(pending.record) % p.PerColumn) * p.EntriesPerRecord
	out := make([]byte, 0, p.RecordBytes+8)
	var acc uint64
	have := 0
	for entry := range p.EntriesPerRecord {
		r := base + entry
		noisy := binary.LittleEndian.Uint32(answer[r*wordBytes:])
		hrow := c.hint[r*SecretDim:][:SecretDim]
		for k, s := range pending.secret {
			noisy -= hrow[k] * s
		}

		// Round to the nearest multiple of delta.
		value := (noisy + 1<<(shift-1)) >> shift & mask
		acc |= uint64(value) << have
		have += p.PlainBits
		for have >= 8 {
			out = append(out, byte(acc))
			acc >>= 8
			have -= 8
		}
	}

	return out[:p.RecordBytes], nil
}
