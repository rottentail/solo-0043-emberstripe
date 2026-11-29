"""Minimal FLAC decoder for the station's 16-bit stereo interchange subset.

The walkthrough uses this independent decoder to verify the station's FLAC
handoff bytes: CRC-8/CRC-16 frame checks, the STREAMINFO MD5, and the decoded
sample stream are all checked without importing any project code.
"""
import hashlib
import struct


class _Bits:
    def __init__(self, data):
        self.data, self.bit = data, 0

    def read(self, count):
        if self.bit + count > len(self.data) * 8:
            raise ValueError('truncated FLAC bitstream')
        value = 0
        for _ in range(count):
            value = value << 1 | self.data[self.bit >> 3] >> (7 - (self.bit & 7)) & 1
            self.bit += 1
        return value

    def signed(self, count):
        value = self.read(count)
        return value - (1 << count) if value & 1 << (count - 1) else value

    def unary(self):
        count = 0
        while self.read(1) == 0:
            count += 1
            if count > 1 << 24:
                raise ValueError('FLAC unary code exceeds limit')
        return count

    def align(self):
        self.bit = (self.bit + 7) & ~7


def _crc8(data):
    crc = 0
    for value in data:
        crc ^= value
        for _ in range(8):
            crc = (crc << 1 ^ 0x07) & 0xFF if crc & 0x80 else crc << 1 & 0xFF
    return crc


def _crc16(data):
    crc = 0
    for value in data:
        crc ^= value << 8
        for _ in range(8):
            crc = (crc << 1 ^ 0x8005) & 0xFFFF if crc & 0x8000 else crc << 1 & 0xFFFF
    return crc


def _utf8_number(r):
    first = r.read(8)
    if first < 0x80:
        return first
    count = 0
    mask = 0x80
    while first & mask:
        count += 1
        mask >>= 1
    if not 2 <= count <= 7:
        raise ValueError('invalid FLAC frame number')
    value = first & (1 << (7 - count)) - 1
    for _ in range(1, count):
        following = r.read(8)
        if following & 0xC0 != 0x80:
            raise ValueError('invalid FLAC frame number')
        value = value << 6 | following & 0x3F
    return value


def _subframe(r, count, bits):
    if r.read(1) != 0:
        raise ValueError('invalid FLAC subframe padding')
    kind = r.read(6)
    wasted = r.unary() + 1 if r.read(1) else 0
    if wasted >= bits:
        raise ValueError('invalid FLAC wasted bits')
    bits -= wasted
    if kind == 0:
        samples = [r.signed(bits)] * count
    elif kind == 1:
        samples = [r.signed(bits) for _ in range(count)]
    elif 8 <= kind <= 12:
        order = kind & 0x07
        samples = [r.signed(bits) for _ in range(order)]
        if r.read(2) != 0:
            raise ValueError('unsupported FLAC residual method')
        partition_order = r.read(4)
        parts = 1 << partition_order
        if count % parts:
            raise ValueError('FLAC partitions do not divide block')
        size = count // parts
        for part in range(parts):
            expected = size - (order if part == 0 else 0)
            param = r.read(4)
            for _ in range(expected):
                fold = r.unary() << param | (r.read(param) if param else 0)
                residual = (fold >> 1) ^ -(fold & 1)
                prediction = 0
                if order == 1:
                    prediction = samples[-1]
                elif order == 2:
                    prediction = 2 * samples[-1] - samples[-2]
                elif order == 3:
                    prediction = 3 * samples[-1] - 3 * samples[-2] + samples[-3]
                elif order == 4:
                    prediction = 4 * samples[-1] - 6 * samples[-2] + 4 * samples[-3] - samples[-4]
                samples.append(prediction + residual)
        if len(samples) != count:
            raise ValueError('FLAC residual does not fill block')
    else:
        raise ValueError('unsupported FLAC subframe type %d' % kind)
    if wasted:
        samples = [sample << wasted for sample in samples]
    return samples


def decode(data):
    """Return a dict describing the fully checked stream.

    The ``samples`` list is interleaved stereo; ``spans`` holds each encoded
    FLAC frame's byte extent and decoded sample count.
    """
    if data[:4] != b'fLaC':
        raise ValueError('missing FLAC signature')
    offset, first = 4, True
    info = None
    while True:
        header = data[offset:offset + 4]
        if len(header) < 4:
            raise ValueError('truncated FLAC metadata')
        last, kind = header[0] & 0x80, header[0] & 0x7F
        size = int.from_bytes(header[1:4], 'big')
        body = data[offset + 4:offset + 4 + size]
        if len(body) != size:
            raise ValueError('truncated FLAC metadata block')
        if first:
            if kind != 0 or size != 34:
                raise ValueError('FLAC must start with 34-byte STREAMINFO')
            rate = int.from_bytes(body[10:12], 'big') << 4 | body[12] >> 4
            channels = (body[12] >> 1 & 7) + 1
            bits = (body[12] & 1) << 4 | body[13] >> 4
            bits += 1
            frames = (body[13] & 0x0F) << 32 | int.from_bytes(body[14:18], 'big')
            info = (rate, channels, bits, frames, body[18:34])
            first = False
        offset += 4 + size
        if last:
            break
    rate, channels, bits, frames, checksum = info
    if (rate, channels, bits) != (48000, 2, 16) and not (8000 <= rate <= 96000 and channels == 2 and bits == 16):
        raise ValueError('FLAC stream is not 16-bit stereo at a native rate')
    samples, number, spans = [], 0, []
    while offset < len(data):
        frame_start = offset
        r = _Bits(data[offset:])
        if r.read(14) != 0x3FFE or r.read(1) or r.read(1):
            raise ValueError('invalid FLAC frame sync')
        block_code, rate_code, channel_code = r.read(4), r.read(4), r.read(4)
        size_code, reserved = r.read(3), r.read(1)
        if (rate_code, size_code, channel_code, reserved) != (0, 4, 1, 0):
            raise ValueError('unexpected FLAC frame header')
        if _utf8_number(r) != number:
            raise ValueError('out-of-order FLAC frame number')
        if block_code == 6:
            block = r.read(8) + 1
        elif block_code == 7:
            block = r.read(16) + 1
        else:
            raise ValueError('unsupported FLAC block size code')
        header_bits = r.bit
        header_bytes = (header_bits + 7) // 8
        frame_header = data[offset:offset + header_bytes]
        if _crc8(frame_header) != data[offset + header_bytes]:
            raise ValueError('FLAC frame header checksum mismatch')
        r.bit = (header_bits + 7) & ~7
        r.bit += 8
        channels_audio = [_subframe(r, block, 16) for _ in range(2)]
        r.align()
        body_bytes = r.bit // 8
        frame = data[offset:offset + body_bytes]
        stored = int.from_bytes(data[offset + body_bytes:offset + body_bytes + 2], 'big')
        if _crc16(frame) != stored:
            raise ValueError('FLAC frame checksum mismatch')
        for left, right in zip(*channels_audio):
            if not -32768 <= left <= 32767 or not -32768 <= right <= 32767:
                raise ValueError('FLAC sample outside 16-bit range')
            samples.extend((left, right))
        number += 1
        offset += body_bytes + 2
        spans.append({'start': frame_start, 'end': offset, 'samples': block})
    if len(samples) // 2 != frames:
        raise ValueError('FLAC length disagrees with STREAMINFO')
    if hashlib.md5(struct.pack('<%dh' % len(samples), *samples)).digest() != checksum:
        raise ValueError('FLAC audio content checksum mismatch')
    return {'samples': samples, 'rate': rate, 'channels': channels,
            'frames': frames, 'spans': spans}


def pcm_bytes(samples):
    """Interleaved little-endian 16-bit bytes, the content identity payload."""
    return struct.pack('<%dh' % len(samples), *samples)
