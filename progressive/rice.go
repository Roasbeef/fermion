package progressive

import "errors"

// decodeRice decodes a canonical MSB-first Golomb-Rice stream of sorted
// values. The unary quotient uses one bits terminated by a zero bit, followed
// by p remainder bits. Only the last byte may contain padding.
func decodeRice(data []byte, count uint32, p uint, maximum uint64) ([]uint64, error) {
	if uint64(count)*uint64(p+1) > uint64(len(data))*8 {
		return nil, errors.New("truncated Golomb-Rice stream")
	}

	reader := bitReader{data: data}
	values := make([]uint64, count)
	var current uint64
	for i := range values {
		delta, err := reader.readRice(p, maximum-current)
		if err != nil {
			return nil, err
		}
		current += delta
		values[i] = current
	}

	remaining := len(data)*8 - reader.pos
	if remaining >= 8 {
		return nil, errors.New("trailing bytes after Golomb-Rice stream")
	}
	if remaining > 0 && data[len(data)-1]&byte((1<<remaining)-1) != 0 {
		return nil, errors.New("nonzero Golomb-Rice padding")
	}
	return values, nil
}

type bitReader struct {
	data []byte
	pos  int
}

func (r *bitReader) readRice(p uint, maxDelta uint64) (uint64, error) {
	// Bound the quotient before shifting. The cap is also a work limit for
	// malformed unary runs and guarantees that adding the delta is safe.
	maxQuotient := maxDelta >> p
	var quotient uint64
	for {
		if r.pos >= len(r.data)*8 {
			return 0, errors.New("truncated Golomb-Rice quotient")
		}
		if r.bit() == 0 {
			break
		}
		if quotient == maxQuotient {
			return 0, errors.New("mapped value outside filter range")
		}
		quotient++
	}
	if int(p) > len(r.data)*8-r.pos {
		return 0, errors.New("truncated Golomb-Rice remainder")
	}

	var remainder uint64
	for i := uint(0); i < p; i++ {
		remainder = (remainder << 1) | uint64(r.bit())
	}
	delta := (quotient << p) | remainder
	if delta > maxDelta {
		return 0, errors.New("mapped value outside filter range")
	}
	return delta, nil
}

// bit reads one bit and advances. The caller checks bounds before reading.
func (r *bitReader) bit() byte {
	bit := (r.data[r.pos/8] >> uint(7-r.pos%8)) & 1
	r.pos++
	return bit
}

// encodeRice serializes values previously checked to be sorted and bounded.
// Check the encoded size before allocating output or writing unary runs.
func encodeRice(values []uint64, p uint, maxBytes int) ([]byte, error) {
	bits := uint64(len(values)) * uint64(p+1)
	var previous uint64
	for _, value := range values {
		bits += (value - previous) >> p
		previous = value
	}
	size := (bits + 7) / 8
	if size > uint64(maxBytes) {
		return nil, errors.New("Golomb-Rice encoding exceeds size limit")
	}

	writer := bitWriter{data: make([]byte, size)}
	previous = 0
	for _, value := range values {
		delta := value - previous
		quotient := delta >> p
		for i := uint64(0); i < quotient; i++ {
			writer.bit(1)
		}
		writer.bit(0)
		for bit := p; bit > 0; bit-- {
			writer.bit(byte(delta>>(bit-1)) & 1)
		}
		previous = value
	}
	return writer.data, nil
}

type bitWriter struct {
	data []byte
	pos  int
}

func (w *bitWriter) bit(bit byte) {
	w.data[w.pos/8] |= bit << uint(7-w.pos%8)
	w.pos++
}
