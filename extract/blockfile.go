package extract

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/btcsuite/btcd/wire/v2"
)

// ReadBlockRecord reads one btcd block import record consisting of a
// little-endian network magic and payload length followed by a full wire block.
// At a record boundary EOF is returned unchanged. Truncation inside a record
// is reported as io.ErrUnexpectedEOF.
func ReadBlockRecord(r io.Reader, network wire.BitcoinNet) ([]byte, error) {
	var prefix [8]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint32(prefix[:4]) != uint32(network) {
		return nil, fmt.Errorf("%w: block record network mismatch", ErrBlock)
	}
	size := binary.LittleEndian.Uint32(prefix[4:])
	if size <= wire.MaxBlockHeaderPayload || size > wire.MaxBlockPayload {
		return nil, fmt.Errorf("%w: invalid block record length %d", ErrBlock, size)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(r, raw); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return raw, nil
}
