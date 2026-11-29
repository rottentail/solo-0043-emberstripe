package flac_test

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/flac"
)

// TestReferenceFixture pins the bytes produced for a window that spans a
// missing sheet, starts at frame 1, and contains readable zero samples. The
// digests were confirmed by the independent Python decoder in
// examples/flac_decode.py; see testdata/README.md.
func TestReferenceFixture(t *testing.T) {
	const (
		encoding = "25bea26a58aadb11d557459234fc630529261206b7555e340b6dc96d45f2aec7"
		content  = "ff65800355af437067797bbd12cba09b61579a674f9fe06c0ca40cebb6b15583"
		frames   = 6000
	)
	media, err := os.ReadFile("testdata/cinder-window.flac")
	if err != nil {
		t.Skipf("reference fixture unavailable: %v", err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(media)); got != encoding {
		t.Fatalf("encoded fixture digest = %s, want %s", got, encoding)
	}
	samples, header, err := flac.Decode(media)
	if err != nil {
		t.Fatal(err)
	}
	if header.Rate != 48000 || header.Frames != frames || len(samples) != 2*frames {
		t.Fatalf("header = %+v with %d samples", header, len(samples))
	}
	pcm := make([]byte, 2*len(samples))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(sample))
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); got != content {
		t.Fatalf("decoded PCM digest = %s, want %s", got, content)
	}
	// The window begins at frame 1, so picture frame 2 is the missing sheet.
	firstZero := -1
	for i := 0; i < frames; i++ {
		if samples[2*i] == 0 && samples[2*i+1] == 0 {
			firstZero = i
			break
		}
	}
	if firstZero != 169 {
		t.Fatalf("first all-zero sample at %d, want the readable zero row 169", firstZero)
	}
	if samples[2*1770] != 0 || samples[2*1770+1] != 0 {
		t.Fatal("missing sheet rows are not silent")
	}
	// Window sample 1770 is the first missing-sheet row; the gap runs to 3770.
	// A readable row right after the gap must carry real audio again.
	if samples[2*3769] != 0 || samples[2*3769+1] != 0 {
		t.Fatal("final gap row is not silent")
	}
	if samples[2*3772] == 0 && samples[2*3772+1] == 0 {
		t.Fatal("readable rows after the gap are unexpectedly silent")
	}
}
