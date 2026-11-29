// Package parcel publishes and verifies immutable sound handoff bundles.
//
// New handoffs use lossless FLAC to save archive capacity (index version 2).
// Parcels published earlier carry an uncompressed WAV entry; they remain
// readable, verifiable, and byte-for-byte unchanged (index version 1).
package parcel

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/rottentail/solo-0043-emberstripe/internal/flac"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
	"github.com/rottentail/solo-0043-emberstripe/internal/wave"
)

const maxBytes = 2 << 20

const (
	// VersionPCM is the original uncompressed parcel layout.
	VersionPCM = 1
	// VersionFLAC is the capacity-saving layout that keeps the decoded sample
	// identity of the frozen audio.
	VersionFLAC = 2

	pcmEntry  = "sound.wav"
	flacEntry = "sound.flac"
)

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Picture struct {
	Frame  int    `json:"frame"`
	Sample int    `json:"sample_start"`
	Sheet  string `json:"sheet_sha256,omitempty"`
}

// Identity separates how the archive bytes are encoded from what audio they
// represent. Encoding is the digest of the stored media entry exactly as
// archived; Content is the digest of the decoded interleaved little-endian
// 16-bit PCM. SampleFrames counts stereo frames on the picture clock.
type Identity struct {
	Encoding     string `json:"encoding_sha256"`
	Content      string `json:"content_sha256"`
	SampleFrames int    `json:"sample_frames"`
}

type Index struct {
	Version  int             `json:"version"`
	Capture  string          `json:"capture"`
	Source   string          `json:"source_sha256"`
	Window   register.Window `json:"window"`
	Rows     int             `json:"rows_per_frame"`
	FPS      int             `json:"fps"`
	Lead     int             `json:"lead_rows"`
	Gauge    gauge.Gauge     `json:"gauge"`
	Coverage []register.Run  `json:"coverage"`
	Pictures []Picture       `json:"pictures"`
	Audio    string          `json:"audio_sha256"`
	// Media names the audio entry and Identity records the two kinds of audio
	// identity. Both are absent from version 1 parcels.
	Media    string    `json:"media,omitempty"`
	Identity *Identity `json:"identity,omitempty"`
	// Frames holds one digest per encoded FLAC frame so damage inside the
	// compressed entry can be localized without trusting the whole stream.
	Frames []string `json:"media_frames,omitempty"`
	// ContentFrames holds one digest per picture frame of decoded stereo PCM,
	// binding the audio content to the same frame clock as Pictures.
	ContentFrames []string `json:"content_frames,omitempty"`
}

// Check records one completed integrity dimension of a verified parcel.
type Check struct {
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

type Receipt struct {
	ID      string       `json:"id"`
	Bytes   int          `json:"bytes"`
	Index   Index        `json:"index"`
	Archive string       `json:"archive_sha256"`
	Audio   Identity     `json:"audio"`
	Wave    *wave.Header `json:"wave,omitempty"`
	Media   *flac.Header `json:"media,omitempty"`
	Checks  []Check      `json:"checks"`
}

type Store struct{ Root string }

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// PublishFreeze writes a new FLAC handoff for already rendered samples.
func (s Store) PublishFreeze(index Index, rate int, samples []int16) (Receipt, error) {
	media, err := flac.Encode(rate, samples)
	if err != nil {
		return Receipt{}, err
	}
	content := wave.DigestPCM(samples)
	index.Version = VersionFLAC
	index.Media = flacEntry
	index.Audio = content
	index.Identity = &Identity{Encoding: digest(media), Content: content, SampleFrames: len(samples) / 2}
	spans, err := flac.FrameSpans(media)
	if err != nil {
		return Receipt{}, err
	}
	index.Frames = make([]string, len(spans))
	for i, span := range spans {
		index.Frames[i] = digest(media[span.Start:span.End])
	}
	index.ContentFrames = frameContentDigests(samples, index.Rows, index.Window)
	return s.publish(index, flacEntry, media)
}

// Publish keeps the original WAV entry layout. Existing callers and stored
// parcels keep their exact bytes and identifiers.
func (s Store) Publish(index Index, audio []byte) (Receipt, error) {
	header, err := wave.Inspect(audio)
	if err != nil {
		return Receipt{}, err
	}
	if header.Frames*4 != len(wave.PCM(audio)) {
		return Receipt{}, errors.New("PCM container length disagrees with header")
	}
	index.Version = VersionPCM
	index.Media = ""
	index.Identity = nil
	index.Frames = nil
	index.ContentFrames = nil
	index.Audio = digest(audio)
	return s.publish(index, pcmEntry, audio)
}

func (s Store) publish(index Index, entry string, media []byte) (Receipt, error) {
	table, err := json.Marshal(index)
	if err != nil {
		return Receipt{}, err
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, item := range []struct {
		name string
		data []byte
	}{{"register.json", table}, {entry, media}} {
		w, err := archive.CreateHeader(&zip.FileHeader{Name: item.name, Method: zip.Store})
		if err != nil {
			return Receipt{}, err
		}
		if _, err = w.Write(item.data); err != nil {
			return Receipt{}, err
		}
	}
	if err := archive.Close(); err != nil {
		return Receipt{}, err
	}
	data := out.Bytes()
	receipt, _, err := Inspect(data)
	if err != nil {
		return Receipt{}, err
	}
	// Build fully, then make the digest reachable with a same-filesystem rename.
	temp, err := os.CreateTemp(s.Root, ".deposit-*")
	if err != nil {
		return Receipt{}, err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = temp.Sync()
	}
	if err = errors.Join(writeErr, syncErr, temp.Close()); err != nil {
		return Receipt{}, err
	}
	if err := os.Rename(temp.Name(), filepath.Join(s.Root, receipt.ID+".zip")); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}

func (s Store) Read(id string) ([]byte, error) {
	if !digestPattern.MatchString(id) {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(s.Root, id+".zip"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes || digest(data) != id {
		return nil, errors.New("stored parcel digest mismatch")
	}
	return data, nil
}

// Verify checks a complete archive without re-reading the current capture.
func Verify(data []byte) (Receipt, error) {
	receipt, _, err := Inspect(data)
	return receipt, err
}

// Inspect verifies an archive and returns its decoded stereo samples so callers
// can compare the frozen audio with freshly rendered material.
func Inspect(data []byte) (Receipt, []int16, error) {
	if len(data) > maxBytes {
		return Receipt{}, nil, errors.New("parcel exceeds size limit")
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(r.File) != 2 {
		return Receipt{}, nil, errors.New("expected a two-entry sound parcel")
	}
	files := make(map[string][]byte, 2)
	for _, f := range r.File {
		if (f.Name != "register.json" && f.Name != pcmEntry && f.Name != flacEntry) || files[f.Name] != nil || f.UncompressedSize64 > maxBytes {
			return Receipt{}, nil, errors.New("invalid parcel entry")
		}
		src, err := f.Open()
		if err != nil {
			return Receipt{}, nil, err
		}
		content, readErr := io.ReadAll(io.LimitReader(src, maxBytes+1))
		if err = errors.Join(readErr, src.Close()); err != nil {
			return Receipt{}, nil, err
		}
		if len(content) > maxBytes {
			return Receipt{}, nil, errors.New("oversized parcel entry")
		}
		files[f.Name] = content
	}
	var idx Index
	if err := json.Unmarshal(files["register.json"], &idx); err != nil {
		return Receipt{}, nil, err
	}
	receipt := Receipt{ID: digest(data), Bytes: len(data), Index: idx, Archive: digest(data)}
	var decoded []int16
	switch idx.Version {
	case VersionPCM:
		pcm, ok := files[pcmEntry]
		if !ok || files[flacEntry] != nil {
			return Receipt{}, nil, errors.New("PCM parcel must contain only sound.wav")
		}
		header, err := wave.Inspect(pcm)
		if err != nil {
			return Receipt{}, nil, err
		}
		samples := make([]int16, 2*header.Frames)
		for i := range samples {
			samples[i] = int16(binary.LittleEndian.Uint16(wave.PCM(pcm)[2*i:]))
		}
		if idx.Audio != digest(pcm) {
			return Receipt{}, nil, errors.New("PCM entry digest mismatch")
		}
		if err := verifyClock(idx, header, samples); err != nil {
			return Receipt{}, nil, err
		}
		receipt.Wave = &header
		decoded = samples
		receipt.Audio = Identity{Encoding: idx.Audio, Content: wave.DigestPCM(samples), SampleFrames: header.Frames}
		receipt.Checks = []Check{
			{Name: "archive", Detail: "zip bytes match the parcel identifier"},
			{Name: "encoding", Detail: "sound.wav bytes match audio_sha256"},
			{Name: "content", Detail: "decoded PCM matches the wave header and length"},
			{Name: "clock", Detail: "headers, picture index, coverage and gap silence agree"},
		}
	case VersionFLAC:
		media, ok := files[flacEntry]
		if !ok || files[pcmEntry] != nil {
			return Receipt{}, nil, errors.New("FLAC parcel must contain only sound.flac")
		}
		if idx.Media != flacEntry || idx.Identity == nil {
			return Receipt{}, nil, errors.New("FLAC parcel lacks a media identity")
		}
		samples, header, err := flac.Decode(media)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err := verifyIdentity(idx, media, header, samples); err != nil {
			return Receipt{}, nil, err
		}
		if err := verifyClock(idx, wave.Header{Rate: header.Rate, Frames: header.Frames, Channels: header.Channels}, samples); err != nil {
			return Receipt{}, nil, err
		}
		decoded = samples
		receipt.Media = &header
		receipt.Audio = *idx.Identity
		receipt.Checks = []Check{
			{Name: "archive", Detail: "zip bytes match the parcel identifier"},
			{Name: "encoding", Detail: "sound.flac bytes match encoding_sha256"},
			{Name: "content", Detail: "decoded PCM matches content_sha256 and STREAMINFO MD5"},
			{Name: "frames", Detail: "every encoded frame digest matches the media index"},
			{Name: "clock", Detail: "headers, picture index, coverage and gap silence agree"},
		}
	default:
		return Receipt{}, nil, errors.New("unsupported parcel version")
	}
	return receipt, decoded, nil
}

// frameContentDigests hashes the decoded samples of each picture frame in the
// window. Readable zero samples hash like any other value; only coverage marks
// gaps.
func frameContentDigests(samples []int16, rows int, w register.Window) []string {
	count := w.End - w.Start
	if rows <= 0 || count <= 0 || len(samples) < count*rows*2 {
		return nil
	}
	digests := make([]string, count)
	for i := range digests {
		start := i * rows * 2
		end := start + rows*2
		digests[i] = digest(samplesBytes(samples[start:end]))
	}
	return digests
}

func samplesBytes(samples []int16) []byte {
	b := make([]byte, 2*len(samples))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(sample))
	}
	return b
}

// verifyIdentity checks both the compressed encoding identity and the decoded
// audio identity, including every per-frame media digest.
func verifyIdentity(idx Index, media []byte, header flac.Header, samples []int16) error {
	identity := idx.Identity
	if identity.SampleFrames != header.Frames || identity.SampleFrames*2 != len(samples) || identity.Content != wave.DigestPCM(samples) || identity.Encoding != digest(media) || idx.Audio != identity.Content {
		return errors.New("FLAC encoding and content identities disagree")
	}
	spans, err := flac.FrameSpans(media)
	if err != nil || len(spans) != len(idx.Frames) {
		return errors.New("FLAC frame index does not cover the media")
	}
	total := 0
	for i, span := range spans {
		if digest(media[span.Start:span.End]) != idx.Frames[i] {
			return fmt.Errorf("FLAC frame %d digest mismatch", i)
		}
		total += span.Samples
	}
	if total != header.Frames {
		return errors.New("FLAC frames do not cover the declared length")
	}
	want := frameContentDigests(samples, idx.Rows, idx.Window)
	if len(want) != idx.Window.End-idx.Window.Start || len(want) != len(idx.ContentFrames) {
		return errors.New("decoded audio lacks a picture-frame content index")
	}
	for i := range want {
		if want[i] != idx.ContentFrames[i] {
			return fmt.Errorf("picture frame %d content digest mismatch", idx.Window.Start+i)
		}
	}
	return nil
}

func verifyClock(idx Index, h wave.Header, samples []int16) error {
	w := idx.Window
	if (idx.Version != VersionPCM && idx.Version != VersionFLAC) || idx.Capture == "" || !digestPattern.MatchString(idx.Source) || idx.Rows < 8 || idx.Rows > 4096 || idx.FPS < 16 || idx.FPS > 60 || w.Start < 0 || w.End <= w.Start || w.End > 256 || w.End-w.Start > register.MaxFrames || h.Rate != idx.Rows*idx.FPS || h.Frames != (w.End-w.Start)*idx.Rows || len(idx.Pictures) != w.End-w.Start {
		return errors.New("audio and register disagree")
	}
	for i, p := range idx.Pictures {
		if p.Frame != w.Start+i || p.Sample != i*idx.Rows || (p.Sheet != "" && !digestPattern.MatchString(p.Sheet)) {
			return errors.New("invalid picture-to-sample index")
		}
	}
	first, end := w.Start*idx.Rows, w.End*idx.Rows
	next := first
	for _, c := range idx.Coverage {
		if c.Start != next || c.End <= c.Start || c.End > end {
			return errors.New("coverage must partition the picture window")
		}
		switch c.Status {
		case register.Readable:
		case register.Outside, register.Missing:
			for sample := c.Start - first; sample < c.End-first; sample++ {
				if samples[2*sample] != 0 || samples[2*sample+1] != 0 {
					return errors.New("unreadable coverage contains nonzero audio")
				}
			}
		default:
			return errors.New("unknown coverage status")
		}
		next = c.End
	}
	if next != end {
		return errors.New("incomplete coverage")
	}
	return nil
}
