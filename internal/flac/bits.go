package flac

import "errors"

// bitWriter emits bits most-significant first, as the FLAC bitstream requires.
type bitWriter struct {
	data []byte
	used uint // number of bits used in the final byte
}

func (w *bitWriter) writeBits(value uint64, count uint) {
	for i := int(count) - 1; i >= 0; i-- {
		if w.used == 0 {
			w.data = append(w.data, 0)
		}
		if value>>uint(i)&1 != 0 {
			w.data[len(w.data)-1] |= 1 << (7 - w.used)
		}
		w.used = (w.used + 1) & 7
	}
}

func (w *bitWriter) writeSigned(value int32, count uint) {
	w.writeBits(uint64(value)&(1<<count-1), count)
}

// writeUnary writes count zero bits followed by a one bit.
func (w *bitWriter) writeUnary(count uint64) {
	for ; count > 0; count-- {
		w.writeBits(0, 1)
	}
	w.writeBits(1, 1)
}

func (w *bitWriter) align() {
	if w.used != 0 {
		w.writeBits(0, uint(8-w.used))
	}
}

func (w *bitWriter) bytes() []byte { return w.data }

type bitReader struct {
	data []byte
	bit  int
}

var errTruncated = errors.New("truncated FLAC bitstream")

func (r *bitReader) read(count uint) (uint64, error) {
	if count > 64 || r.bit+int(count) > len(r.data)*8 {
		return 0, errTruncated
	}
	var value uint64
	for i := 0; i < int(count); i++ {
		position := r.bit + i
		value = value<<1 | uint64(r.data[position>>3]>>(7-uint(position&7))&1)
	}
	r.bit += int(count)
	return value, nil
}

func (r *bitReader) readSigned(count uint) (int32, error) {
	value, err := r.read(count)
	if err != nil {
		return 0, err
	}
	sign := uint64(1) << (count - 1)
	if value&sign != 0 {
		value |= ^uint64(0) << count
	}
	return int32(value), nil
}

func (r *bitReader) readUnary() (uint64, error) {
	var count uint64
	for {
		bit, err := r.read(1)
		if err != nil {
			return 0, err
		}
		if bit == 1 {
			return count, nil
		}
		count++
		if count > 1<<24 {
			return 0, errors.New("FLAC unary code exceeds limit")
		}
	}
}

func (r *bitReader) align() {
	r.bit = (r.bit + 7) &^ 7
}

func (r *bitReader) bytePos() int { return r.bit / 8 }
