package extract

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/btcsuite/btcd/wire/v2"
)

func TestReadBlockRecord(t *testing.T) {
	block := loadBlocks(t, "mainnet-0-171.dat")[0]
	frame := binary.LittleEndian.AppendUint32(nil, uint32(wire.MainNet))
	frame = binary.LittleEndian.AppendUint32(frame, uint32(len(block)))
	frame = append(frame, block...)

	reader := bytes.NewReader(frame)
	raw, err := ReadBlockRecord(reader, wire.MainNet)
	if err != nil || !bytes.Equal(raw, block) {
		t.Fatalf("read complete frame: %v", err)
	}
	if _, err := ReadBlockRecord(reader, wire.MainNet); err != io.EOF {
		t.Fatalf("read end of stream: %v", err)
	}
	for i := 1; i < len(frame); i++ {
		if _, err := ReadBlockRecord(bytes.NewReader(frame[:i]), wire.MainNet); err != io.ErrUnexpectedEOF {
			t.Fatalf("read truncation at byte %d: %v", i, err)
		}
	}
	if _, err := ReadBlockRecord(bytes.NewReader(frame), wire.SimNet); !errors.Is(err, ErrBlock) {
		t.Fatalf("accepted wrong network: %v", err)
	}
	binary.LittleEndian.PutUint32(frame[4:8], wire.MaxBlockPayload+1)
	if _, err := ReadBlockRecord(bytes.NewReader(frame), wire.MainNet); !errors.Is(err, ErrBlock) {
		t.Fatalf("accepted oversized record: %v", err)
	}
}
