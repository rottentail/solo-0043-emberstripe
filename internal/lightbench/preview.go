package lightbench

import (
	"net/http"
	"strconv"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

// soundMixed marks a frame whose rows do not share one sound-lane status,
// for example a reel-tail frame split between missing pages and readable rows.
const soundMixed = "mixed"

// frameSegment is a half-open picture-frame interval classified by the
// independent picture-page and offset sound-lane states of its rows.
type frameSegment struct {
	Start        int    `json:"start_frame"`
	End          int    `json:"end_frame"`
	PictureGap   bool   `json:"picture_gap"`
	SoundStatus  string `json:"sound_status"`
	ReadableRows int    `json:"readable_rows"`
}

type previewDiff struct {
	AddedReadableRows int            `json:"added_readable_rows"`
	LostReadableRows  int            `json:"lost_readable_rows"`
	AddedSegments     []frameSegment `json:"added_segments"`
	RemovedSegments   []frameSegment `json:"removed_segments"`
}

type previewReadout struct {
	Reel      string          `json:"reel"`
	Source    string          `json:"source_sha256"`
	Base      register.Window `json:"base"`
	Candidate register.Window `json:"candidate"`
	Profile   string          `json:"profile"`
	Frames    []frameCoverage `json:"frames"`
	Coverage  []register.Run  `json:"coverage"`
	Diff      previewDiff     `json:"diff"`
}

// preview answers window-edge drags with coverage mapping only. It never
// extracts PCM or renders envelopes, so rapid drags stay cheap while still
// using the same immutable reel snapshot as the applied window endpoint.
func (b *bench) preview(w http.ResponseWriter, r *http.Request) {
	reel, ok := b.reel(w, r)
	if !ok {
		return
	}
	candidate, ok := requestedWindow(r, reel.Header)
	if !ok {
		problem(w, http.StatusBadRequest, "请填写卷内的起止画格，每窗最多 48 格。")
		return
	}
	profile := r.URL.Query().Get("profile")
	if _, err := gauge.Measure(reel, profile); err != nil {
		problem(w, http.StatusUnprocessableEntity, "该标定缺少参考页或灰阶对比不足。")
		return
	}
	if profile == "" {
		profile = reel.Profiles[0].ID
	}
	base, baseGiven, ok := optionalWindow(r, reel.Header)
	if !ok {
		problem(w, http.StatusBadRequest, "基准窗起止画格无效。")
		return
	}
	if !baseGiven {
		base = candidate
	}

	result := previewReadout{
		Reel: reel.Name, Source: reel.Digest, Base: base, Candidate: candidate,
		Profile: profile, Coverage: register.Coverage(reel, candidate),
	}
	for frame := candidate.Start; frame < candidate.End; frame++ {
		sheet := reel.Sheets[frame]
		coverage := frameCoverage{Frame: frame, Depth: sheet.Depth, Source: sheet.Digest}
		first, last := frame*reel.Rows, (frame+1)*reel.Rows
		for _, run := range result.Coverage {
			count := max(0, min(run.End, last)-max(run.Start, first))
			switch run.Status {
			case register.Readable:
				coverage.Readable += count
			case register.Missing:
				coverage.Missing += count
			case register.Outside:
				coverage.Outside += count
			}
		}
		result.Frames = append(result.Frames, coverage)
	}
	result.Diff = diffWindows(reel, base, candidate, result.Coverage)
	writeJSON(w, http.StatusOK, result)
}

// optionalWindow reads base_start/base_end. Missing parameters mean no base
// window was supplied; present but malformed parameters are an explicit error.
func optionalWindow(r *http.Request, h capture.Header) (register.Window, bool, bool) {
	query := r.URL.Query()
	rawStart, hasStart := query["base_start"]
	rawEnd, hasEnd := query["base_end"]
	if !hasStart || !hasEnd {
		return register.Window{}, false, true
	}
	start, startErr := strconv.Atoi(rawStart[0])
	end, endErr := strconv.Atoi(rawEnd[0])
	window := register.Window{Start: start, End: end}
	if startErr != nil || endErr != nil || register.Validate(h, window) != nil {
		return register.Window{}, true, false
	}
	return window, true, true
}

// diffWindows classifies every frame that belongs to exactly one of the two
// windows. Picture-page presence and offset sound coverage stay independent,
// so a newly included frame can surface either sound-without-picture or
// picture-without-sound stretches. Adjacent frames sharing the same pair of
// states merge into one half-open frame segment.
func diffWindows(reel *capture.Reel, base, candidate register.Window, candidateRuns []register.Run) previewDiff {
	diff := previewDiff{AddedSegments: []frameSegment{}, RemovedSegments: []frameSegment{}}
	baseRuns := register.Coverage(reel, base)
	lo := min(base.Start, candidate.Start)
	hi := max(base.End, candidate.End)
	for frame := lo; frame < hi; frame++ {
		inBase := frame >= base.Start && frame < base.End
		inCandidate := frame >= candidate.Start && frame < candidate.End
		if inBase == inCandidate {
			continue
		}
		first, last := frame*reel.Rows, (frame+1)*reel.Rows
		runs := candidateRuns
		if inBase {
			runs = baseRuns
		}
		segment := frameSegment{
			Start: frame, End: frame + 1,
			PictureGap:   !hasSheet(reel, frame),
			SoundStatus:  frameSoundStatus(runs, first, last),
			ReadableRows: countRows(runs, first, last, register.Readable),
		}
		if inCandidate {
			diff.AddedReadableRows += segment.ReadableRows
			diff.AddedSegments = appendSegment(diff.AddedSegments, segment)
		} else {
			diff.LostReadableRows += segment.ReadableRows
			diff.RemovedSegments = appendSegment(diff.RemovedSegments, segment)
		}
	}
	return diff
}

// frameSoundStatus reports the single sound status covering the frame, or
// soundMixed when the frame rows span more than one coverage status.
func frameSoundStatus(runs []register.Run, first, last int) string {
	status := ""
	for _, run := range runs {
		if min(run.End, last) <= max(run.Start, first) {
			continue
		}
		if status == "" {
			status = run.Status
		} else if status != run.Status {
			return soundMixed
		}
	}
	if status == "" {
		return register.Outside
	}
	return status
}

func hasSheet(reel *capture.Reel, frame int) bool {
	_, ok := reel.Sheets[frame]
	return ok
}

func countRows(runs []register.Run, first, last int, status string) int {
	total := 0
	for _, run := range runs {
		if run.Status != status {
			continue
		}
		total += max(0, min(run.End, last)-max(run.Start, first))
	}
	return total
}

// appendSegment merges two neighboring frames when their independent
// picture/sound states match, keeping the half-open frame range exact.
func appendSegment(segments []frameSegment, next frameSegment) []frameSegment {
	if n := len(segments); n > 0 {
		prev := &segments[n-1]
		if prev.End == next.Start && prev.PictureGap == next.PictureGap && prev.SoundStatus == next.SoundStatus {
			prev.End = next.End
			prev.ReadableRows += next.ReadableRows
			return segments
		}
	}
	return append(segments, next)
}
