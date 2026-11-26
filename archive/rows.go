package archive

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
)

const (
	// RowSize is the byte size of each directory or event page row.
	RowSize = 512

	// MaxScriptSize bounds the exact script bytes carried in every row.
	MaxScriptSize = 128

	// EventsPerPage is the maximum number of events per event page.
	EventsPerPage = (RowSize - pageHeaderSize) / eventSize

	// MaxEvents bounds the input record count before packing into rows.
	MaxEvents = MaxRows * EventsPerPage

	directoryRow   = 1
	pageRow        = 2
	keyHeaderSize  = 1 + 2 + MaxScriptSize
	dirHeaderSize  = keyHeaderSize + 3*4
	pageHeaderSize = keyHeaderSize + 2*4
	eventSize      = 8 + 1 + 4 + 32 + 4 + 8
)

// Locator packs a block height and transaction position in one uint64.
type Locator uint64

// NewLocator rejects fields wider than the profile's two 32-bit fields.
func NewLocator(height, txPosition uint64) (Locator, error) {
	if height > math.MaxUint32 || txPosition > math.MaxUint32 {
		return 0, fmt.Errorf("%w: locator overflow", ErrInput)
	}
	return Locator(height<<32 | txPosition), nil
}

// Height returns the locator's block height.
func (l Locator) Height() uint32 { return uint32(l >> 32) }

// TxPosition returns the position within the block.
func (l Locator) TxPosition() uint32 { return uint32(l) }

// Bytes serializes the locator in eight big-endian bytes.
func (l Locator) Bytes() [8]byte {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(l))
	return encoded
}

// Kind orders receive events before spend events within each transaction.
type Kind uint8

const (
	Receive Kind = iota
	Spend
)

// Outpoint identifies a transaction output.
type Outpoint struct {
	TxID  Hash
	Index uint32
}

// Event describes one matching output or input. Index is the position within
// the input or output list. Outpoint refers to a created output for a receive
// and the previous output for a spend. Value records a receive in satoshis.
// Spends encode Value as zero.
type Event struct {
	Locator  Locator
	Kind     Kind
	Index    uint32
	Outpoint Outpoint
	Value    uint64
}

// Record assigns an event to an exact serialized scriptPubKey. For spends,
// the supplied script comes from the resolved previous output.
type Record struct {
	Script []byte
	Event  Event
}

type extent struct {
	first  uint32
	pages  uint32
	events uint32
}

func pagesFor(events uint32) uint32 {
	return (events + EventsPerPage - 1) / EventsPerPage
}

func compareEvents(a, b Event) int {
	if order := cmp.Compare(a.Locator, b.Locator); order != 0 {
		return order
	}
	if order := cmp.Compare(a.Kind, b.Kind); order != 0 {
		return order
	}
	return cmp.Compare(a.Index, b.Index)
}

func validEvent(scope Scope, event Event) bool {
	height := event.Locator.Height()
	if height < scope.StartHeight || height > scope.StopHeight {
		return false
	}
	switch event.Kind {
	case Receive:
		return event.Index == event.Outpoint.Index
	case Spend:
		return event.Value == 0
	default:
		return false
	}
}

func encodeDirectory(row, script []byte, e extent) {
	encodeKey(row, directoryRow, script)
	binary.BigEndian.PutUint32(row[keyHeaderSize:], e.first)
	binary.BigEndian.PutUint32(row[keyHeaderSize+4:], e.pages)
	binary.BigEndian.PutUint32(row[keyHeaderSize+8:], e.events)
}

func decodeDirectory(m Manifest, row []byte) ([]byte, extent, error) {
	script, err := decodeKey(row, directoryRow)
	if err != nil {
		return nil, extent{}, err
	}
	e := extent{
		first:  binary.BigEndian.Uint32(row[keyHeaderSize:]),
		pages:  binary.BigEndian.Uint32(row[keyHeaderSize+4:]),
		events: binary.BigEndian.Uint32(row[keyHeaderSize+8:]),
	}
	if e.events == 0 || e.events > MaxEvents ||
		e.pages != pagesFor(e.events) || e.first < m.DirectoryCount ||
		e.first >= m.RowCount || e.pages > m.RowCount-e.first ||
		!zero(row[dirHeaderSize:]) {

		return nil, extent{}, fmt.Errorf("%w: directory extent or padding", ErrShape)
	}
	return script, e, nil
}

func encodePage(row, script []byte, ordinal uint32, records []Record) {
	encodeKey(row, pageRow, script)
	binary.BigEndian.PutUint32(row[keyHeaderSize:], ordinal)
	binary.BigEndian.PutUint32(row[keyHeaderSize+4:], uint32(len(records)))
	for i, record := range records {
		start := pageHeaderSize + i*eventSize
		encodeEvent(row[start:start+eventSize], record.Event)
	}
}

func encodeKey(row []byte, tag byte, script []byte) {
	row[0] = tag
	binary.BigEndian.PutUint16(row[1:3], uint16(len(script)))
	copy(row[3:keyHeaderSize], script)
}

func decodeKey(row []byte, tag byte) ([]byte, error) {
	size := int(binary.BigEndian.Uint16(row[1:3]))
	if row[0] != tag || size > MaxScriptSize || !zero(row[3+size:keyHeaderSize]) {
		return nil, fmt.Errorf("%w: row kind, script length or padding", ErrShape)
	}
	return row[3 : 3+size], nil
}

func encodeEvent(data []byte, event Event) {
	binary.BigEndian.PutUint64(data[:8], uint64(event.Locator))
	data[8] = byte(event.Kind)
	binary.BigEndian.PutUint32(data[9:13], event.Index)
	copy(data[13:45], event.Outpoint.TxID[:])
	binary.BigEndian.PutUint32(data[45:49], event.Outpoint.Index)
	binary.BigEndian.PutUint64(data[49:57], event.Value)
}

func decodeEvent(data []byte) Event {
	return Event{
		Locator: Locator(binary.BigEndian.Uint64(data[:8])),
		Kind:    Kind(data[8]),
		Index:   binary.BigEndian.Uint32(data[9:13]),
		Outpoint: Outpoint{
			TxID:  Hash(data[13:45]),
			Index: binary.BigEndian.Uint32(data[45:49]),
		},
		Value: binary.BigEndian.Uint64(data[49:57]),
	}
}

func zero(data []byte) bool {
	for _, value := range data {
		if value != 0 {
			return false
		}
	}
	return true
}
