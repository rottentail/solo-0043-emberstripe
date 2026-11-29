package flac

import "errors"

var errBadNumber = errors.New("invalid FLAC frame number")

// writeUTF8Number writes the extended UTF-8 coding used by FLAC frame numbers.
func (w *bitWriter) writeUTF8Number(value uint64) {
	var count int
	switch {
	case value < 1<<7:
		count = 1
	case value < 1<<11:
		count = 2
	case value < 1<<16:
		count = 3
	case value < 1<<21:
		count = 4
	case value < 1<<26:
		count = 5
	case value < 1<<31:
		count = 6
	default:
		count = 7
	}
	bytes := make([]byte, count)
	for i := count - 1; i >= 1; i-- {
		bytes[i] = 0x80 | byte(value&0x3F)
		value >>= 6
	}
	if count == 1 {
		bytes[0] = byte(value)
	} else {
		lead := byte(0xFF << (8 - uint(count)))
		mask := uint64(1)<<(7-uint(count)) - 1
		bytes[0] = lead | byte(value&mask)
	}
	for _, b := range bytes {
		w.writeBits(uint64(b), 8)
	}
}

func (r *bitReader) readUTF8Number() (uint64, error) {
	first, err := r.read(8)
	if err != nil {
		return 0, err
	}
	if first < 0x80 {
		return first, nil
	}
	lead := byte(first)
	count := 0
	for mask := byte(0x80); lead&mask != 0; mask >>= 1 {
		count++
	}
	if count < 2 || count > 7 {
		return 0, errBadNumber
	}
	value := first & uint64((1<<(7-count))-1)
	for i := 1; i < count; i++ {
		next, err := r.read(8)
		if err != nil {
			return 0, err
		}
		if byte(next)&0xC0 != 0x80 {
			return 0, errBadNumber
		}
		value = value<<6 | next&0x3F
	}
	return value, nil
}
