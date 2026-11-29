package flac

import (
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
)

// Header summarizes the audio conventions of a FLAC stream.
type Header struct {
	Rate     int `json:"rate"`
	Frames   int `json:"sample_frames"`
	Channels int `json:"channels"`
	Bits     int `json:"bits_per_sample"`
	Block    int `json:"block_size"`
}

// Span locates one encoded FLAC frame inside a stream and reports its decoded
// sample count (per channel).
type Span struct {
	Start   int
	End     int
	Samples int
}

// Decode parses one complete FLAC stream and returns interleaved stereo
// samples. Every frame CRC, the STREAMINFO content checksum, frame numbering,
// and the declared length are checked before audio is returned.
func Decode(data []byte) ([]int16, Header, error) {
	samples, header, _, err := DecodeFrames(data)
	return samples, header, err
}

// DecodeFrames is Decode plus the frame spans used for per-frame media digests.
func DecodeFrames(data []byte) ([]int16, Header, []Span, error) {
	if len(data) < 4+4+34 || string(data[:4]) != "fLaC" {
		return nil, Header{}, nil, errors.New("missing FLAC stream signature")
	}
	block, info, err := parseStreamInfo(data[4:])
	if err != nil {
		return nil, Header{}, nil, err
	}
	var header Header
	switch {
	case info.minBlock < 16 || info.maxBlock < info.minBlock || info.maxBlock > 65535:
		return nil, Header{}, nil, errors.New("invalid FLAC block sizes")
	case info.rate < 8000 || info.rate > 96000:
		return nil, Header{}, nil, errors.New("FLAC sample rate outside supported range")
	case info.channels != 2 || info.bits != 16:
		return nil, Header{}, nil, errors.New("FLAC stream must be 16-bit stereo")
	}
	header = Header{Rate: int(info.rate), Frames: int(info.samples), Channels: 2, Bits: 16, Block: int(info.maxBlock)}
	if info.samples > 1<<31 {
		return nil, Header{}, nil, errors.New("FLAC stream declares too many samples")
	}

	offset := 4 + block
	// Bound the preallocation by the bytes actually present so a forged
	// STREAMINFO cannot request gigabytes before the first frame is checked.
	capacity := int(info.samples) * 2
	if limit := len(data) * 4; capacity > limit {
		capacity = limit
	}
	samples := make([]int16, 0, capacity)
	spans := make([]Span, 0, int(info.samples)/int(info.maxBlock)+1)
	number := uint64(0)
	for offset < len(data) {
		frameSamples, used, err := decodeFrame(data[offset:], number, info)
		if err != nil {
			return nil, Header{}, nil, err
		}
		if len(samples)+len(frameSamples)*2 > int(info.samples)*2+2*int(info.maxBlock) {
			return nil, Header{}, nil, errors.New("FLAC stream exceeds declared length")
		}
		samples = append(samples, frameSamples...)
		if info.maxFrame != 0 && uint32(used) > info.maxFrame {
			return nil, Header{}, nil, errors.New("FLAC frame exceeds declared maximum size")
		}
		if info.minFrame != 0 && uint32(used) < info.minFrame {
			return nil, Header{}, nil, errors.New("FLAC frame is smaller than the declared minimum")
		}
		spans = append(spans, Span{Start: offset, End: offset + used, Samples: len(frameSamples) / 2})
		number++
		offset += used
	}
	if uint64(len(samples)/2) != info.samples {
		return nil, Header{}, nil, errors.New("FLAC stream length disagrees with STREAMINFO")
	}
	hash := md5.New()
	var pair [4]byte
	for i := 0; i+1 < len(samples); i += 2 {
		binary.LittleEndian.PutUint16(pair[0:], uint16(samples[i]))
		binary.LittleEndian.PutUint16(pair[2:], uint16(samples[i+1]))
		hash.Write(pair[:])
	}
	if !bytesEqual(hash.Sum(nil), info.md5[:]) {
		return nil, Header{}, nil, errors.New("FLAC audio content checksum mismatch")
	}
	header.Frames = len(samples) / 2
	return samples, header, spans, nil
}

// FrameSpans reports the encoded byte extent and sample count of every frame in
// a FLAC stream. It is used to index frozen media without trusting headers.
func FrameSpans(data []byte) ([]Span, error) {
	_, _, spans, err := DecodeFrames(data)
	return spans, err
}

type streamFields struct {
	minBlock, maxBlock uint16
	minFrame, maxFrame uint32
	rate               uint32
	channels           uint8
	bits               uint8
	samples            uint64
	md5                [16]byte
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func parseStreamInfo(data []byte) (block int, info streamFields, err error) {
	// Walk the metadata chain. STREAMINFO is mandatory, first, and exactly 34
	// bytes; later blocks are skipped up to the first audio frame.
	if len(data) < 4 {
		return 0, info, errors.New("missing FLAC metadata")
	}
	offset := 0
	for first := true; ; first = false {
		if offset+4 > len(data) {
			return 0, info, errors.New("truncated FLAC metadata")
		}
		kind := data[offset] & 0x7F
		last := data[offset]&0x80 != 0
		length := int(data[offset+1])<<16 | int(data[offset+2])<<8 | int(data[offset+3])
		if offset+4+length > len(data) {
			return 0, info, errors.New("truncated FLAC metadata block")
		}
		if first {
			if kind != 0 || length != 34 {
				return 0, info, errors.New("FLAC stream does not start with a 34-byte STREAMINFO")
			}
			info = parseInfoFields(data[offset+4 : offset+4+length])
			if info.rate == 0 || info.channels == 0 || info.bits == 0 {
				return 0, info, errors.New("FLAC STREAMINFO lacks audio parameters")
			}
			if !info.minFrameValid() {
				return 0, info, errors.New("FLAC STREAMINFO frame sizes are inconsistent")
			}
		}
		offset += 4 + length
		if last {
			break
		}
	}
	return offset, info, nil
}

func parseInfoFields(b []byte) streamFields {
	var info streamFields
	info.minBlock = binary.BigEndian.Uint16(b[0:])
	info.maxBlock = binary.BigEndian.Uint16(b[2:])
	info.minFrame = uint32(b[4])<<16 | uint32(b[5])<<8 | uint32(b[6])
	info.maxFrame = uint32(b[7])<<16 | uint32(b[8])<<8 | uint32(b[9])
	info.rate = uint32(b[10])<<12 | uint32(b[11])<<4 | uint32(b[12])>>4
	info.channels = (b[12]>>1)&0x07 + 1
	bits := (b[12]&0x01)<<4 | b[13]>>4
	info.bits = bits + 1
	info.samples = uint64(b[13]&0x0F)<<32 | uint64(binary.BigEndian.Uint32(b[14:]))
	copy(info.md5[:], b[18:34])
	return info
}

// minFrameValid rejects a truncated frame-size range, which no correctly
// written stream can have.
func (info streamFields) minFrameValid() bool {
	return info.minFrame <= info.maxFrame || info.maxFrame == 0
}

func decodeFrame(data []byte, number uint64, info streamFields) ([]int16, int, error) {
	r := &bitReader{data: data}
	sync, err := r.read(14)
	if err != nil || sync != 0x3FFE {
		return nil, 0, errors.New("invalid FLAC frame sync")
	}
	reserved, _ := r.read(1)
	variable, _ := r.read(1)
	blockCode, _ := r.read(4)
	rateCode, _ := r.read(4)
	channelCode, _ := r.read(4)
	sizeCode, _ := r.read(3)
	lastReserved, _ := r.read(1)
	if reserved != 0 || variable != 0 || lastReserved != 0 {
		return nil, 0, errors.New("unsupported FLAC frame header flags")
	}
	if rateCode != 0 || sizeCode != 4 {
		return nil, 0, errors.New("FLAC frame must inherit rate and 16-bit depth")
	}
	if channelCode != 1 {
		return nil, 0, errors.New("FLAC frame must be independent stereo")
	}
	frameNumber, err := r.readUTF8Number()
	if err != nil {
		return nil, 0, err
	}
	if frameNumber != number {
		return nil, 0, errors.New("out-of-order FLAC frame number")
	}
	var block int
	switch blockCode {
	case 1:
		extra, _ := r.read(8)
		block = int(extra) + 1
	case 6:
		extra, _ := r.read(8)
		block = int(extra) + 1
	case 7:
		extra, _ := r.read(16)
		block = int(extra) + 1
	default:
		return nil, 0, errors.New("unsupported FLAC block size code")
	}
	headerEnd := r.bytePos()
	if headerEnd >= len(data) || crc8(data[:headerEnd]) != data[headerEnd] {
		return nil, 0, errors.New("FLAC frame header checksum mismatch")
	}
	r.bit += 8 // the header CRC byte precedes the subframes
	left := make([]int32, block)
	right := make([]int32, block)
	if err := readSubframe(r, left, 16); err != nil {
		return nil, 0, err
	}
	if err := readSubframe(r, right, 16); err != nil {
		return nil, 0, err
	}
	r.align()
	bodyEnd := r.bytePos()
	if bodyEnd+2 > len(data) {
		return nil, 0, errors.New("truncated FLAC frame")
	}
	if crc16(data[:bodyEnd]) != binary.BigEndian.Uint16(data[bodyEnd:]) {
		return nil, 0, errors.New("FLAC frame checksum mismatch")
	}
	interleaved := make([]int16, 2*block)
	for i := range block {
		if left[i] < -32768 || left[i] > 32767 || right[i] < -32768 || right[i] > 32767 {
			return nil, 0, errors.New("FLAC sample outside 16-bit range")
		}
		interleaved[2*i] = int16(left[i])
		interleaved[2*i+1] = int16(right[i])
	}
	return interleaved, bodyEnd + 2, nil
}

func readSubframe(r *bitReader, samples []int32, bits uint) error {
	zero, err := r.read(1)
	if err != nil || zero != 0 {
		return errors.New("invalid FLAC subframe padding")
	}
	kind, err := r.read(6)
	if err != nil {
		return err
	}
	wastedFlag, _ := r.read(1)
	wasted := uint(0)
	if wastedFlag != 0 {
		run, err := r.readUnary()
		if err != nil || run > 31 {
			return errors.New("invalid FLAC wasted bits")
		}
		wasted = uint(run) + 1
	}
	if wasted >= bits {
		return errors.New("FLAC wasted bits exceed sample depth")
	}
	effective := bits - wasted
	n := len(samples)
	switch {
	case kind == 0:
		value, err := r.readSigned(effective)
		if err != nil {
			return err
		}
		for i := range samples {
			samples[i] = value
		}
	case kind == 1:
		for i := range samples {
			value, err := r.readSigned(effective)
			if err != nil {
				return err
			}
			samples[i] = value
		}
	case kind >= 8 && kind <= 12:
		order := int(kind & 0x07)
		if order > n {
			return errors.New("FLAC predictor order exceeds block")
		}
		for i := 0; i < order; i++ {
			value, err := r.readSigned(effective)
			if err != nil {
				return err
			}
			samples[i] = value
		}
		if err := readFixedResidual(r, samples, order, effective); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported FLAC subframe type %d", kind)
	}
	if wasted > 0 {
		for i := range samples {
			value := int64(samples[i]) << wasted
			if value < -32768 || value > 32767 {
				return errors.New("FLAC wasted-bit sample outside 16-bit range")
			}
			samples[i] = int32(value)
		}
	}
	return nil
}

func readFixedResidual(r *bitReader, samples []int32, order int, bits uint) error {
	block := len(samples)
	method, err := r.read(2)
	if err != nil || method != 0 {
		return errors.New("unsupported FLAC residual coding method")
	}
	partitionOrder, err := r.read(4)
	if err != nil || partitionOrder > 8 {
		return errors.New("unsupported FLAC partition order")
	}
	parts := 1 << partitionOrder
	if block%parts != 0 {
		return errors.New("FLAC partitions do not divide block")
	}
	size := block / parts
	offset := order
	for part := 0; part < parts; part++ {
		count := size
		if part == 0 {
			count -= order
		}
		if count < 0 || offset+count > block {
			return errors.New("invalid FLAC residual partition")
		}
		param, err := r.read(4)
		if err != nil || param > maxRice {
			return errors.New("invalid FLAC Rice parameter")
		}
		for i := offset; i < offset+count; i++ {
			quotient, err := r.readUnary()
			if err != nil {
				return err
			}
			remainder := uint64(0)
			if param > 0 {
				remainder, err = r.read(uint(param))
				if err != nil {
					return err
				}
			}
			fold := quotient<<param | remainder
			residual := int64(fold>>1) ^ -int64(fold&1)
			// A fixed predictor of order 4 multiplies the sample range by up to
			// 15, so allow the corresponding headroom before the exact
			// reconstructed-sample check below.
			if residual < -int64(1)<<(bits+5) || residual > int64(1)<<(bits+5) {
				return errors.New("FLAC residual outside sample depth")
			}
			prediction := int64(0)
			switch order {
			case 0:
			case 1:
				prediction = int64(samples[i-1])
			case 2:
				prediction = 2*int64(samples[i-1]) - int64(samples[i-2])
			case 3:
				prediction = 3*int64(samples[i-1]) - 3*int64(samples[i-2]) + int64(samples[i-3])
			case 4:
				prediction = 4*int64(samples[i-1]) - 6*int64(samples[i-2]) + 4*int64(samples[i-3]) - int64(samples[i-4])
			}
			value := prediction + residual
			if value < -32768 || value > 32767 {
				return errors.New("FLAC decoded sample outside 16-bit range")
			}
			samples[i] = int32(value)
		}
		offset += count
	}
	if offset != block {
		return errors.New("FLAC residual does not fill block")
	}
	return nil
}
