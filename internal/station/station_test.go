package station_test

import (
	"path/filepath"
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/parcel"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
	"github.com/rottentail/solo-0043-emberstripe/internal/station"
	"github.com/rottentail/solo-0043-emberstripe/internal/wave"
)

func TestReleaseIsReproducible(t *testing.T) {
	scans := filepath.Join("..", "..", "var", "scans")
	s, err := station.Open(scans, t.TempDir())
	if err != nil {
		t.Skip("generated sample scans unavailable; run go run ./cmd/samples -out var/scans")
	}
	reel, ok := s.Reel("cinder-a")
	if !ok {
		t.Fatal("cinder-a not registered")
	}
	window := register.Window{Start: 1, End: 4}
	first, err := s.Release(reel, window, "bench")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Release(reel, window, "bench")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || first.Bytes != second.Bytes {
		t.Fatalf("repeat release changed identity: %s vs %s", first.ID, second.ID)
	}
	if first.Audio.Content != second.Audio.Content || first.Audio.Encoding != second.Audio.Encoding {
		t.Fatal("repeat release changed audio identity")
	}
	// Verification reads only the archive; the decoded samples must still match
	// a fresh render of the same window and gauge.
	checked, decoded, err := parcel.Inspect(mustBytes(t, s, first.ID))
	if err != nil {
		t.Fatal(err)
	}
	if checked.ID != first.ID {
		t.Fatal("verification returned a different parcel")
	}
	_, rendered, err := station.RenderWindow(reel, window, "bench")
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != len(rendered.Samples) {
		t.Fatalf("parcel has %d samples, window renders %d", len(decoded), len(rendered.Samples))
	}
	for i := range decoded {
		if decoded[i] != rendered.Samples[i] {
			t.Fatalf("sample %d differs between parcel and re-render", i)
		}
	}
	// The preview WAV bytes must equal the decoded FLAC payload.
	preview, err := station.Audition(reel, window, "bench")
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.Store.Read(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	receipt, samples, err := parcel.Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	if wave.DigestPCM(samples) != receipt.Audio.Content {
		t.Fatal("decoded parcel audio differs from its content identity")
	}
	header, err := wave.Inspect(preview)
	if err != nil {
		t.Fatal(err)
	}
	if header.Frames != receipt.Audio.SampleFrames {
		t.Fatalf("preview has %d frames, parcel has %d", header.Frames, receipt.Audio.SampleFrames)
	}
	if wave.DigestPCM(decodePCM(wave.PCM(preview))) != receipt.Audio.Content {
		t.Fatal("preview WAV content differs from the frozen FLAC content")
	}
	if receipt.Index.Version != parcel.VersionFLAC || receipt.Wave != nil || receipt.Media == nil {
		t.Fatalf("unexpected receipt shape: %+v", receipt)
	}
}

func TestReleaseRejectsBadCalibration(t *testing.T) {
	scans := filepath.Join("..", "..", "var", "scans")
	s, err := station.Open(scans, t.TempDir())
	if err != nil {
		t.Skip("generated sample scans unavailable")
	}
	reel, _ := s.Reel("cinder-a")
	if _, err := s.Release(reel, register.Window{Start: 1, End: 4}, "absent"); err == nil {
		t.Fatal("missing reference calibration was accepted")
	}
	_, err = s.Release(reel, register.Window{Start: 4, End: 4}, "bench")
	if err == nil {
		t.Fatal("empty window was accepted")
	}
	var invalid *station.InvalidRenderingInput
	if !asInvalid(err, &invalid) {
		t.Fatalf("window error is %T, want InvalidRenderingInput", err)
	}
}

func mustBytes(t *testing.T, s *station.Station, id string) []byte {
	t.Helper()
	data, err := s.Store.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodePCM(data []byte) []int16 {
	out := make([]int16, len(data)/2)
	for i := range out {
		out[i] = int16(uint16(data[2*i]) | uint16(data[2*i+1])<<8)
	}
	return out
}

func asInvalid(err error, target **station.InvalidRenderingInput) bool {
	for err != nil {
		if typed, ok := err.(*station.InvalidRenderingInput); ok {
			*target = typed
			return true
		}
		type unwrapper interface{ Unwrap() error }
		next, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = next.Unwrap()
	}
	return false
}
