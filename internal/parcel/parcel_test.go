package parcel_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/flac"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/parcel"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
	"github.com/rottentail/solo-0043-emberstripe/internal/wave"
)

const (
	rows  = 200
	rate  = 9600
	shift = 3
)

func sampleIndex(window register.Window, frames int) ([]int16, []register.Run) {
	const rowsPerFrame = rows
	samples := make([]int16, 2*(window.End-window.Start)*rowsPerFrame)
	for i := 0; i < (window.End-window.Start)*rowsPerFrame; i++ {
		samples[2*i] = int16(i*131 - 9000)
		samples[2*i+1] = int16(9000 - i*97)
	}
	// Frame 1 spans the middle of the window and has no sheet: its rows must
	// stay at digital zero and be marked missing.
	runs := []register.Run{
		{Start: window.Start * rowsPerFrame, End: window.Start*rowsPerFrame + rowsPerFrame/2, Status: register.Readable},
		{Start: window.Start*rowsPerFrame + rowsPerFrame/2, End: window.Start*rowsPerFrame + 3*rowsPerFrame/2, Status: register.Missing},
		{Start: window.Start*rowsPerFrame + 3*rowsPerFrame/2, End: window.End * rowsPerFrame, Status: register.Readable},
	}
	origin := window.Start * rowsPerFrame
	for _, run := range runs {
		if run.Status == register.Readable {
			continue
		}
		for row := run.Start; row < run.End; row++ {
			samples[2*(row-origin)] = 0
			samples[2*(row-origin)+1] = 0
		}
	}
	// Readable zeros inside the readable run are real audio, not gaps.
	samples[2*(window.Start*rowsPerFrame+5)] = 0
	samples[2*(window.Start*rowsPerFrame+5)+1] = 0
	return samples, runs
}

func fixture(window register.Window, pictures int) parcel.Index {
	index := parcel.Index{
		Capture:  "fixture-a",
		Source:   fmt.Sprintf("%x", sha256.Sum256([]byte("reel"))),
		Window:   window,
		Rows:     rows,
		FPS:      48,
		Lead:     shift,
		Gauge:    gauge.Gauge{Profile: "bench", Lanes: [2]gauge.Range{{Dark: 10, Clear: 100}, {Dark: 20, Clear: 200}}},
		Pictures: make([]parcel.Picture, 0, pictures),
	}
	_, index.Coverage = sampleIndex(window, pictures)
	sheet := fmt.Sprintf("%x", sha256.Sum256([]byte("sheet")))
	for i := 0; i < pictures; i++ {
		pic := parcel.Picture{Frame: window.Start + i, Sample: i * rows}
		if i != 1 {
			pic.Sheet = sheet
		}
		index.Pictures = append(index.Pictures, pic)
	}
	return index
}

func TestFreezeRoundTrip(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 2, End: 6}
	samples, _ := sampleIndex(window, 4)
	receipt, err := store.PublishFreeze(fixture(window, 4), rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Index.Version != parcel.VersionFLAC || receipt.Media == nil || receipt.Wave != nil {
		t.Fatalf("unexpected receipt shape: %+v", receipt)
	}
	if receipt.Media.Frames != len(samples)/2 || receipt.Media.Rate != rate {
		t.Fatalf("media header = %+v", receipt.Media)
	}
	if receipt.Audio.SampleFrames != len(samples)/2 {
		t.Fatalf("audio identity = %+v", receipt.Audio)
	}
	stored, err := store.Read(receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	verified, decoded, err := parcel.Inspect(stored)
	if err != nil {
		t.Fatal(err)
	}
	if verified.ID != receipt.ID || verified.Archive != receipt.ID {
		t.Fatal("archive identity changed on read")
	}
	if !equal(decoded, samples) {
		t.Fatal("decoded samples differ from the frozen render")
	}
	if verified.Audio.Content != digestSamples(samples) {
		t.Fatal("content identity does not describe the decoded samples")
	}
	names := make([]string, 0, len(verified.Checks))
	for _, check := range verified.Checks {
		names = append(names, check.Name)
	}
	for _, want := range []string{"archive", "encoding", "content", "frames", "clock"} {
		if !contains(names, want) {
			t.Fatalf("missing %q check in %v", want, names)
		}
	}
}

func TestEncodingAndContentIdentitiesDiffer(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 0, End: 3}
	samples, _ := sampleIndex(window, 3)
	receipt, err := store.PublishFreeze(fixture(window, 3), rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	// The same audio stored as WAV has a different encoding identity but the
	// same content identity.
	wavReceipt, err := store.Publish(fixture(window, 3), wave.Encode(rate, samples))
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Audio.Encoding == wavReceipt.Audio.Encoding {
		t.Fatal("different encodings share an encoding identity")
	}
	if receipt.Audio.Content != wavReceipt.Audio.Content {
		t.Fatal("same samples produced different content identities")
	}
	if receipt.ID == wavReceipt.ID {
		t.Fatal("different archives share an identifier")
	}
	// Readable zero samples are genuine content, so they are hashed like any
	// other sample rather than being treated as gaps.
	zeroRow := 5
	if samples[2*zeroRow] != 0 || samples[2*zeroRow+1] != 0 {
		t.Fatal("fixture did not place a readable zero sample")
	}
	other := append([]int16(nil), samples...)
	other[2*zeroRow], other[2*zeroRow+1] = 1, 1
	if wave.DigestPCM(other) == wave.DigestPCM(samples) {
		t.Fatal("content identity ignored a readable zero sample")
	}
}

func TestFrameIndexes(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 1, End: 5}
	samples, _ := sampleIndex(window, 4)
	receipt, err := store.PublishFreeze(fixture(window, 4), rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.Read(receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	withZip(t, data, func(archive *zip.Reader) {
		media := archive.File[1]
		if media.Name != "sound.flac" {
			t.Fatalf("media entry = %q", media.Name)
		}
	})
	spans, err := flac.FrameSpans(mustMedia(t, data))
	if err != nil {
		t.Fatal(err)
	}
	index := receipt.Index
	if len(index.Frames) != len(spans) {
		t.Fatalf("%d media frame digests for %d encoded frames", len(index.Frames), len(spans))
	}
	if len(index.ContentFrames) != window.End-window.Start {
		t.Fatalf("%d content frame digests for %d picture frames", len(index.ContentFrames), window.End-window.Start)
	}
	pcm := samplesBytes(samples)
	for i := range index.ContentFrames {
		part := pcm[i*rows*4 : (i+1)*rows*4]
		if index.ContentFrames[i] != fmt.Sprintf("%x", sha256.Sum256(part)) {
			t.Fatalf("picture frame %d content digest mismatch", i)
		}
	}
}

func TestTamperedMediaRejected(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 0, End: 4}
	samples, _ := sampleIndex(window, 4)
	receipt, err := store.PublishFreeze(fixture(window, 4), rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.Read(receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Rebuild a ZIP with one flipped audio byte; Verify must reject the archive
	// media even though the ZIP structure is intact.
	tampered := rebuild(t, data, func(name string, content []byte) []byte {
		if name == "sound.flac" {
			content = append([]byte(nil), content...)
			content[len(content)/2] ^= 0x08
		}
		return content
	})
	if _, err := parcel.Verify(tampered); err == nil {
		t.Fatal("tampered FLAC media was accepted")
	}
	// A valid ZIP whose audio content was replaced but whose index still
	// carries the old digests must also fail.
	forged := rebuild(t, data, func(name string, content []byte) []byte {
		if name != "sound.flac" {
			return content
		}
		other := make([]int16, len(samples))
		for i := range other {
			other[i] = samples[i] + 1
		}
		media, err := flac.Encode(rate, other)
		if err != nil {
			t.Fatal(err)
		}
		return media
	})
	if _, err := parcel.Verify(forged); err == nil {
		t.Fatal("re-encoded media was accepted against the old index")
	}
}

func TestLegacyFixtureVerifies(t *testing.T) {
	path := filepath.Join("..", "..", "examples", "fixtures", "legacy-cinder-a-1-4-soft.zip")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("legacy fixture unavailable: %v", err)
	}
	receipt, samples, err := parcel.Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != receipt.ID || receipt.ID != receipt.Archive {
		t.Fatal("legacy archive identity changed")
	}
	if receipt.Index.Version != parcel.VersionPCM || receipt.Media != nil {
		t.Fatalf("legacy parcel is not version 1: version=%d media=%+v", receipt.Index.Version, receipt.Media)
	}
	if receipt.Wave == nil || receipt.Wave.Rate != 48000 || receipt.Wave.Frames != 6000 {
		t.Fatalf("legacy wave header = %+v", receipt.Wave)
	}
	if len(samples) != 12000 {
		t.Fatalf("legacy decoded %d samples", len(samples))
	}
	// The legacy WAV payload must decode to the identity recorded in the index.
	if digestSamples(samples) != receipt.Audio.Content {
		t.Fatal("legacy content identity mismatch")
	}
}

func TestLegacyPublishIsByteIdentical(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 1, End: 4}
	samples, _ := sampleIndex(window, 3)
	audio := wave.Encode(rate, samples)
	index := fixture(window, 3)
	receipt, err := store.Publish(index, audio)
	if err != nil {
		t.Fatal(err)
	}
	// Republishing the identical index and WAV bytes must produce the exact
	// same archive, so existing identifiers keep resolving.
	again, err := store.Publish(index, audio)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != receipt.ID || again.Bytes != receipt.Bytes {
		t.Fatalf("repeat publish changed identity: %s vs %s", receipt.ID, again.ID)
	}
}

func TestRejectsBrokenIndexes(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 1, End: 4}
	samples, _ := sampleIndex(window, 3)
	valid, err := store.PublishFreeze(fixture(window, 3), rate, samples)
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.Read(valid.ID)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(map[string]any){
		"wrong version":  func(i map[string]any) { i["version"] = 9 },
		"audio identity": func(i map[string]any) { i["audio_sha256"] = fmt.Sprintf("%064d", 1) },
		"coverage silence": func(i map[string]any) {
			// Turn a readable run into a gap; its real samples then contradict
			// the "missing" claim, which must be rejected.
			coverage := i["coverage"].([]any)
			coverage[len(coverage)-1].(map[string]any)["status"] = "missing_sheet"
		},
		"picture index":  func(i map[string]any) { i["pictures"].([]any)[1].(map[string]any)["sample_start"] = 7 },
		"content digest": func(i map[string]any) { i["content_frames"].([]any)[2] = fmt.Sprintf("%064d", 2) },
		"frame count":    func(i map[string]any) { i["pictures"] = i["pictures"].([]any)[:2] },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			broken := rebuild(t, data, func(entry string, content []byte) []byte {
				if entry != "register.json" {
					return content
				}
				var table map[string]any
				if err := json.Unmarshal(content, &table); err != nil {
					t.Fatal(err)
				}
				mutate(table)
				encoded, err := json.Marshal(table)
				if err != nil {
					t.Fatal(err)
				}
				return encoded
			})
			if _, err := parcel.Verify(broken); err == nil {
				t.Fatalf("%s: broken index was accepted", name)
			}
		})
	}
}

func TestGapSilenceIsEnforced(t *testing.T) {
	store := parcel.Store{Root: t.TempDir()}
	window := register.Window{Start: 0, End: 3}
	samples, _ := sampleIndex(window, 3)
	// Put audible content into the missing run; PublishFreeze must refuse it.
	samples[2*(rows/2+1)] = 99
	if _, err := store.PublishFreeze(fixture(window, 3), rate, samples); err == nil {
		t.Fatal("nonzero audio in a missing run was accepted")
	}
}

func samplesBytes(samples []int16) []byte {
	out := make([]byte, 2*len(samples))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(out[2*i:], uint16(sample))
	}
	return out
}

func digestSamples(samples []int16) string { return wave.DigestPCM(samples) }

func equal(a, b []int16) bool {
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

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func withZip(t *testing.T, data []byte, check func(*zip.Reader)) {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	check(archive)
}

func rebuild(t *testing.T, data []byte, mutate func(name string, content []byte) []byte) []byte {
	t.Helper()
	source, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, entry := range source.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		var content bytes.Buffer
		if _, err := content.ReadFrom(reader); err != nil {
			t.Fatal(err)
		}
		reader.Close()
		w, err := writer.CreateHeader(&zip.FileHeader{Name: entry.Name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(mutate(entry.Name, content.Bytes())); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func mustMedia(t *testing.T, data []byte) []byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range archive.File {
		if entry.Name == "sound.flac" {
			reader, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			var content bytes.Buffer
			if _, err := content.ReadFrom(reader); err != nil {
				t.Fatal(err)
			}
			return content.Bytes()
		}
	}
	t.Fatal("no sound.flac entry")
	return nil
}
