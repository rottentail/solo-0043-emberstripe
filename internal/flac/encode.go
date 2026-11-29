// Package flac implements the deterministic lossless audio interchange used for
// sound parcels. It writes 16-bit stereo FLAC streams and decodes the same
// subset with full frame and content checks.
package flac

import (
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// blockSize keeps frame headers compact while giving the fixed predictor
	// long enough runs to compress optical scan noise.
	blockSize = 4096
	maxOrder  = 4
	maxRice   = 14
	maxParts  = 4
)

// Encode serializes interleaved signed 16-bit stereo samples as a FLAC stream.
// The same samples and rate always produce identical bytes: blocks, predictor
// choices, and Rice parameters are selected by a fixed tie-break rule.
func Encode(rate int, samples []int16) ([]byte, error) {
	if rate < 8000 || rate > 96000 {
		return nil, fmt.Errorf("FLAC sample rate %d outside supported range", rate)
	}
	if len(samples) == 0 || len(samples)%2 != 0 {
		return nil, errors.New("FLAC expects interleaved stereo samples")
	}
	frames := len(samples) / 2
	left := make([]int32, frames)
	right := make([]int32, frames)
	for i := range frames {
		left[i] = int32(samples[2*i])
		right[i] = int32(samples[2*i+1])
	}

	var encoded [][]byte
	minBlock, maxBlock := 0, 0
	minFrame, maxFrame := 0, 0
	for start, number := 0, uint64(0); start < frames; start, number = start+blockSize, number+1 {
		end := min(start+blockSize, frames)
		block := encodeFrame(left[start:end], right[start:end], number)
		if minFrame == 0 || len(block) < minFrame {
			minFrame = len(block)
		}
		if len(block) > maxFrame {
			maxFrame = len(block)
		}
		if minBlock == 0 || end-start < minBlock {
			minBlock = end - start
		}
		if end-start > maxBlock {
			maxBlock = end - start
		}
		encoded = append(encoded, block)
	}
	if maxFrame > 0xFFFFFF {
		return nil, errors.New("FLAC frame exceeds metadata limit")
	}

	// STREAMINFO's block-size floor is 16 even when a shorter block occurs.
	if minBlock < 16 {
		minBlock = 16
	}
	if maxBlock < 16 {
		maxBlock = 16
	}
	info := streamInfo(rate, frames, minBlock, maxBlock, minFrame, maxFrame, contentMD5(samples))
	out := make([]byte, 0, 4+4+34+len(encoded)*32)
	out = append(out, "fLaC"...)
	out = append(out, 0x80, 0x00, 0x00, 34)
	out = append(out, info...)
	for _, block := range encoded {
		out = append(out, block...)
	}
	return out, nil
}

func contentMD5(samples []int16) [16]byte {
	hash := md5.New()
	var pair [4]byte
	for i := 0; i+1 < len(samples); i += 2 {
		binary.LittleEndian.PutUint16(pair[0:], uint16(samples[i]))
		binary.LittleEndian.PutUint16(pair[2:], uint16(samples[i+1]))
		hash.Write(pair[:])
	}
	var sum [16]byte
	copy(sum[:], hash.Sum(nil))
	return sum
}

func streamInfo(rate, frames, minBlock, maxBlock, minFrame, maxFrame int, checksum [16]byte) []byte {
	b := make([]byte, 34)
	binary.BigEndian.PutUint16(b[0:], uint16(minBlock))
	binary.BigEndian.PutUint16(b[2:], uint16(maxBlock))
	putUint24(b[4:], uint32(minFrame))
	putUint24(b[7:], uint32(maxFrame))
	const channels, bits = 2, 16
	total := uint64(frames)
	b[10] = byte(rate >> 12)
	b[11] = byte(rate >> 4)
	b[12] = byte(rate&0x0F)<<4 | byte(channels-1)<<1 | byte((bits-1)>>4)
	b[13] = byte((bits-1)&0x0F)<<4 | byte((total>>32)&0x0F)
	binary.BigEndian.PutUint32(b[14:], uint32(total))
	copy(b[18:], checksum[:])
	return b
}

func putUint24(b []byte, value uint32) {
	b[0], b[1], b[2] = byte(value>>16), byte(value>>8), byte(value)
}

func encodeFrame(left, right []int32, number uint64) []byte {
	header := frameHeader(len(left), number)
	body := new(bitWriter)
	writeSubframe(body, left, 16)
	writeSubframe(body, right, 16)
	body.align()
	frame := append(make([]byte, 0, len(header)+len(body.data)+2), header...)
	frame = append(frame, body.bytes()...)
	crc := crc16(frame)
	frame = append(frame, byte(crc>>8), byte(crc))
	return frame
}

func frameHeader(block int, number uint64) []byte {
	w := new(bitWriter)
	w.writeBits(0x3FFE, 14) // sync
	w.writeBits(0, 1)       // reserved
	w.writeBits(0, 1)       // fixed block size
	blockCode := uint64(7)
	if block <= 256 {
		blockCode = 6
	}
	w.writeBits(blockCode, 4)
	w.writeBits(0, 4) // sample rate from STREAMINFO
	w.writeBits(1, 4) // independent stereo
	w.writeBits(4, 3) // 16 bits per sample
	w.writeBits(0, 1) // reserved
	w.writeUTF8Number(number)
	if blockCode == 6 {
		w.writeBits(uint64(block-1), 8)
	} else {
		w.writeBits(uint64(block-1), 16)
	}
	w.align()
	data := append([]byte(nil), w.bytes()...)
	return append(data, crc8(data))
}

func writeSubframe(w *bitWriter, samples []int32, bits uint) {
	n := len(samples)
	constant := true
	for _, sample := range samples {
		if sample != samples[0] {
			constant = false
			break
		}
	}

	kind, order, partition, params, best := kindVerbatim, 0, 0, []uint{0}, 8+int(bits)*n
	if constant {
		kind, best = kindConstant, 8+int(bits)
	}
	for candidate := 0; candidate <= maxOrder && candidate <= n; candidate++ {
		part, ks, used := chooseRice(fixedResiduals(samples, candidate), n, candidate)
		total := 8 + candidate*int(bits) + used
		if total < best {
			kind, order, partition, params, best = kindFixed, candidate, part, ks, total
		}
	}

	w.writeBits(0, 1)
	switch kind {
	case kindConstant:
		w.writeBits(0x00, 6)
		w.writeBits(0, 1)
		w.writeSigned(samples[0], bits)
	case kindVerbatim:
		w.writeBits(0x01, 6)
		w.writeBits(0, 1)
		for _, sample := range samples {
			w.writeSigned(sample, bits)
		}
	default:
		w.writeBits(0x08|uint64(order), 6)
		w.writeBits(0, 1)
		for _, sample := range samples[:order] {
			w.writeSigned(sample, bits)
		}
		residual := fixedResiduals(samples, order)
		w.writeBits(0, 2) // Rice coding with 4-bit parameters
		w.writeBits(uint64(partition), 4)
		offset := 0
		size := n >> partition
		for part := 0; part < 1<<partition; part++ {
			count := size
			if part == 0 {
				count -= order
			}
			writeResidualPartition(w, residual[offset:offset+count], params[part])
			offset += count
		}
	}
}

const (
	kindConstant = iota
	kindVerbatim
	kindFixed
)

func fixedResiduals(samples []int32, order int) []int64 {
	residual := make([]int64, len(samples)-order)
	for i := order; i < len(samples); i++ {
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
		residual[i-order] = int64(samples[i]) - prediction
	}
	return residual
}

// chooseRice finds the partition order and Rice parameter per partition with
// the fewest residual bits. It returns the partition order, parameters, and
// total residual bits including the 2-bit method and 4-bit partition order.
func chooseRice(residual []int64, block, order int) (int, []uint, int) {
	bestOrder, bestCost := 0, int(^uint(0)>>1)
	var bestParams []uint
	for partition := 0; partition <= maxParts; partition++ {
		parts := 1 << partition
		size := block >> partition
		if size <= order && parts > 1 {
			continue
		}
		if size == 0 || block&(parts-1) != 0 {
			// FLAC partitions divide the block evenly.
			continue
		}
		params := make([]uint, parts)
		cost := 6
		offset := 0
		for part := 0; part < parts; part++ {
			count := size
			if part == 0 {
				count -= order
			}
			if count < 0 || offset+count > len(residual) {
				cost = -1
				break
			}
			param, bits := riceParam(residual[offset : offset+count])
			params[part] = param
			cost += 4 + bits
			offset += count
		}
		if cost >= 0 && offset == len(residual) && cost < bestCost {
			bestOrder, bestCost, bestParams = partition, cost, params
		}
	}
	return bestOrder, bestParams, bestCost
}

func riceParam(values []int64) (uint, int) {
	bestK, bestBits := uint(0), int(^uint(0)>>1)
	for k := uint(0); k <= maxRice; k++ {
		bits := 0
		for _, value := range values {
			bits += int(folded(value)>>k) + 1 + int(k)
		}
		if bits < bestBits {
			bestK, bestBits = k, bits
		}
	}
	return bestK, bestBits
}

func folded(value int64) uint64 { return uint64(value<<1) ^ uint64(value>>63) }

func writeResidualPartition(w *bitWriter, residual []int64, param uint) {
	w.writeBits(uint64(param), 4)
	for _, value := range residual {
		fold := folded(value)
		w.writeUnary(fold >> param)
		if param > 0 {
			w.writeBits(fold&(1<<param-1), param)
		}
	}
}
