package view

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
)

// A PNG text chunk is one keyword, a NUL separator, then the text. iTXt would
// also let readers show it, but a tEXt chunk needs no compression and is
// supported by every PNG reader, including plain `strings`.
var pngSignature = []byte{137, 80, 78, 71, 13, 10, 26, 10}

// stampPNG inserts a tEXt chunk right after the IHDR chunk. The pixel data is
// left byte-for-byte intact so existing image checks keep working.
func stampPNG(image []byte, keyword string, text []byte) ([]byte, error) {
	const ihdrEnd = 8 + 25
	if len(image) < ihdrEnd || !bytes.Equal(image[:8], pngSignature) {
		return nil, errors.New("not a PNG image")
	}
	if binary.BigEndian.Uint32(image[8:12]) != 13 || string(image[12:16]) != "IHDR" {
		return nil, errors.New("expected a PNG IHDR chunk")
	}
	if len(keyword) == 0 || len(keyword) > 79 || bytes.IndexByte([]byte(keyword), 0) >= 0 {
		return nil, errors.New("invalid PNG text keyword")
	}
	payload := make([]byte, 0, len(keyword)+1+len(text))
	payload = append(payload, keyword...)
	payload = append(payload, 0)
	payload = append(payload, text...)
	chunk := make([]byte, 0, len(payload)+12)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(payload)))
	chunk = append(chunk, 't', 'E', 'X', 't')
	chunk = append(chunk, payload...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := make([]byte, 0, len(image)+len(chunk))
	out = append(out, image[:ihdrEnd]...)
	out = append(out, chunk...)
	out = append(out, image[ihdrEnd:]...)
	return out, nil
}

// ReadEvidence returns the text of the named tEXt chunk, if present.
func ReadEvidence(image []byte, keyword string) ([]byte, bool) {
	if len(image) < 8 || !bytes.Equal(image[:8], pngSignature) {
		return nil, false
	}
	offset := 8
	for offset+8 <= len(image) {
		length := int(binary.BigEndian.Uint32(image[offset:]))
		if length < 0 || offset+12+length > len(image) {
			return nil, false
		}
		kind := string(image[offset+4 : offset+8])
		body := image[offset+8 : offset+8+length]
		if kind == "tEXt" {
			if split := bytes.IndexByte(body, 0); split >= 0 && string(body[:split]) == keyword {
				return body[split+1:], true
			}
		}
		offset += 12 + length
	}
	return nil, false
}
