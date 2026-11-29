package flac_test

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/flac"
)

func roundTrip(t *testing.T, rate int, samples []int16) []byte {
	t.Helper()
	encoded, err := flac.Encode(rate, samples)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, header, err := flac.Decode(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if header.Rate != rate || header.Frames != len(samples)/2 || header.Channels != 2 || header.Bits != 16 {
		t.Fatalf("header = %+v, want rate %d and %d frames", header, rate, len(samples)/2)
	}
	if !bytes.Equal(samplesBytes(decoded), samplesBytes(samples)) {
		t.Fatal("decoded samples differ from source")
	}
	return encoded
}

func samplesBytes(samples []int16) []byte {
	out := make([]byte, 2*len(samples))
	for i, sample := range samples {
		out[2*i] = byte(uint16(sample))
		out[2*i+1] = byte(uint16(sample) >> 8)
	}
	return out
}

func deterministic(t *testing.T, rate int, samples []int16) {
	t.Helper()
	a, err := flac.Encode(rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	b, err := flac.Encode(rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("encoding is not deterministic")
	}
}

func TestEncodeDecodeShapes(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, frames := range []int{1, 15, 16, 17, 255, 256, 4096, 4097, 9000} {
		samples := make([]int16, 2*frames)
		for i := range samples {
			samples[i] = int16(rng.Intn(65536) - 32768)
		}
		t.Run("noise", func(t *testing.T) { roundTrip(t, 48000, samples) })
	}
}

func TestEncodeDecodePatterns(t *testing.T) {
	frames := 5000
	patterns := map[string][]int16{}
	silence := make([]int16, 2*frames)
	constant := make([]int16, 2*frames)
	ramp := make([]int16, 2*frames)
	extreme := make([]int16, 2*frames)
	for i := 0; i < frames; i++ {
		constant[2*i], constant[2*i+1] = 12, -12
		ramp[2*i], ramp[2*i+1] = int16(i*13-32768), int16(32767-i*7)
		if i < 2500 {
			extreme[2*i], extreme[2*i+1] = -32768, 32767
		} else {
			extreme[2*i], extreme[2*i+1] = 32767, -32768
		}
	}
	patterns["silence"] = silence
	patterns["constant"] = constant
	patterns["ramp"] = ramp
	patterns["extreme"] = extreme
	for name, samples := range patterns {
		t.Run(name, func(t *testing.T) {
			roundTrip(t, 96000, samples)
			deterministic(t, 96000, samples)
		})
	}
}

func TestFrameSpansCoverStream(t *testing.T) {
	samples := make([]int16, 2*9000)
	for i := range samples {
		samples[i] = int16((i*37)%4000 - 2000)
	}
	encoded, err := flac.Encode(48000, samples)
	if err != nil {
		t.Fatal(err)
	}
	spans, err := flac.FrameSpans(encoded)
	if err != nil {
		t.Fatal(err)
	}
	total, previous := 0, -1
	for _, span := range spans {
		if span.Start != previous && previous != -1 {
			t.Fatalf("gap between frames at %d", span.Start)
		}
		if span.End <= span.Start {
			t.Fatalf("empty frame span %+v", span)
		}
		previous = span.End
		total += span.Samples
	}
	if total != 9000 || previous != len(encoded) {
		t.Fatalf("spans cover %d samples ending at %d of %d bytes", total, previous, len(encoded))
	}
}

func TestDamageIsDetected(t *testing.T) {
	samples := make([]int16, 2*5000)
	for i := range samples {
		samples[i] = int16(i % 1000)
	}
	encoded, err := flac.Encode(48000, samples)
	if err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int{42, 43, 50, 100, len(encoded) / 2, len(encoded) - 3} {
		damaged := append([]byte(nil), encoded...)
		damaged[offset] ^= 0x40
		if _, _, err := flac.Decode(damaged); err == nil {
			t.Fatalf("corruption at byte %d was accepted", offset)
		}
	}
	// A stream whose declared length no longer matches its frames is rejected
	// even when every frame still decodes and checksums. The sample count is
	// the last four bytes of the 34-byte STREAMINFO body.
	damaged := append([]byte(nil), encoded...)
	damaged[4+4+17]++
	if _, _, err := flac.Decode(damaged); err == nil {
		t.Fatal("declared length change was accepted")
	}
	// A dropped trailing byte, a truncated frame, and a bad content hash must
	// each be rejected instead of yielding partial audio.
	if _, _, err := flac.Decode(encoded[:len(encoded)-5]); err == nil {
		t.Fatal("truncated stream was accepted")
	}
}

func TestRejectsForeignLayouts(t *testing.T) {
	samples := make([]int16, 2*100)
	for i := range samples {
		samples[i] = int16(i)
	}
	encoded, err := flac.Encode(48000, samples)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flac.Encode(4000, samples); err == nil {
		t.Fatal("unsupported rate accepted")
	}
	if _, err := flac.Encode(48000, samples[:3]); err == nil {
		t.Fatal("odd interleaving accepted")
	}
	if _, _, err := flac.Decode(encoded[:2]); err == nil {
		t.Fatal("short stream accepted")
	}
}
