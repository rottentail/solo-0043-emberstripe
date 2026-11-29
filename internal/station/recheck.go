package station

import (
	"errors"
	"fmt"
	"sort"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/parcel"
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

// RecheckConflict reports a frozen parcel whose clock geometry no longer
// matches the currently registered capture, so no row-by-row check is possible.
type RecheckConflict struct{ Cause error }

func (e *RecheckConflict) Error() string { return e.Cause.Error() }
func (e *RecheckConflict) Unwrap() error { return e.Cause }

// Audible run kinds: the frozen PCM matches the fresh render, either because
// both sides hold sound or because both sides keep the same silence.
const (
	AudibleSound   = "sound"
	AudibleSilence = "silence"
)

// Confirmation bases: the supplying page digest still matches the frozen
// index, or the readings reproduce without touching the output rails.
const (
	BasisPosition = "position"
	BasisReading  = "reading"
)

// Weak-evidence reasons left for the foreman's keep / supplement / refreeze call.
const (
	WeakDifferent   = "different_sound"
	WeakNewMaterial = "new_material"
	WeakNowSilent   = "now_silent"
	WeakRail        = "rail_match"
	WeakSilence     = "silence_match"
)

// Picture page states observed against the frozen picture index.
const (
	PictureReplaced   = "replaced"
	PictureAdded      = "added"
	PictureRemoved    = "removed"
	PictureUnrecorded = "unrecorded"
)

// RecheckRun is a half-open interval of absolute picture rows. Each list fills
// only its own discriminator: Kind for audible runs, Basis for confirmed runs
// and Reason for weak-evidence runs.
type RecheckRun struct {
	RowStart int    `json:"row_start"`
	RowEnd   int    `json:"row_end"`
	Kind     string `json:"kind,omitempty"`
	Basis    string `json:"basis,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type RecheckPicture struct {
	Frame   int    `json:"frame"`
	State   string `json:"state"`
	Frozen  string `json:"frozen_sheet,omitempty"`
	Current string `json:"current_sheet,omitempty"`
}

type RecheckTotals struct {
	Rows      int `json:"rows"`
	Audible   int `json:"audible_rows"`
	Sound     int `json:"sound_rows"`
	Confirmed int `json:"confirmed_rows"`
	Weak      int `json:"weak_rows"`
}

type RecheckReport struct {
	Parcel        string           `json:"parcel"`
	Capture       string           `json:"capture"`
	Segment       register.Window  `json:"segment"`
	RowsPerFrame  int              `json:"rows_per_frame"`
	Profile       string           `json:"profile"`
	FrozenProfile string           `json:"frozen_profile"`
	GaugeSame     bool             `json:"gauge_same"`
	ReelSame      bool             `json:"reel_same"`
	Totals        RecheckTotals    `json:"totals"`
	Audible       []RecheckRun     `json:"audible"`
	Confirmed     []RecheckRun     `json:"confirmed"`
	Weak          []RecheckRun     `json:"weak"`
	Pictures      []RecheckPicture `json:"pictures"`
}

// runAcc merges consecutive rows carrying the same key into half-open runs.
type runAcc struct {
	runs []RecheckRun
	key  string
	tag  func(*RecheckRun, string)
}

func (a *runAcc) step(key string, row int) {
	if key == a.key {
		return
	}
	if a.key != "" {
		a.runs[len(a.runs)-1].RowEnd = row
	}
	if key != "" {
		run := RecheckRun{RowStart: row}
		a.tag(&run, key)
		a.runs = append(a.runs, run)
	}
	a.key = key
}

func (a *runAcc) close(row int) {
	if a.key != "" {
		a.runs[len(a.runs)-1].RowEnd = row
	}
	a.key = ""
}

func atRail(sample int16) bool { return sample == 32767 || sample == -32767 }

// Recheck replays a frozen parcel segment against the currently registered
// capture. Every picture row is classified by how strongly current material
// supports the frozen sound: re-heard identically, confirming the original
// scan position or readings, or intact but weakly evidenced.
func Recheck(reel *capture.Reel, receipt parcel.Receipt, frozen []int16, segment register.Window, profile string) (RecheckReport, error) {
	idx := receipt.Index
	if profile == "" {
		profile = idx.Gauge.Profile
	}
	result := RecheckReport{
		Parcel: receipt.ID, Capture: idx.Capture, Segment: segment, RowsPerFrame: idx.Rows,
		Profile: profile, FrozenProfile: idx.Gauge.Profile, ReelSame: idx.Source == reel.Digest,
		Audible: []RecheckRun{}, Confirmed: []RecheckRun{}, Weak: []RecheckRun{}, Pictures: []RecheckPicture{},
	}
	if idx.Rows != reel.Rows || idx.FPS != reel.FPS || idx.Lead != reel.Lead {
		return result, &RecheckConflict{Cause: errors.New("capture geometry or lead changed since freeze")}
	}
	if segment.Start < idx.Window.Start || segment.End > idx.Window.End {
		return result, fmt.Errorf("recheck segment must stay inside the frozen window %d-%d", idx.Window.Start, idx.Window.End)
	}
	if err := register.Validate(reel.Header, segment); err != nil {
		return result, err
	}
	g, err := gauge.Measure(reel, profile)
	if err != nil {
		return result, err
	}
	result.GaugeSame = g.Lanes == idx.Gauge.Lanes

	render := readout.Extract(reel, g, segment)
	rows := reel.Rows
	first, last := segment.Start*rows, segment.End*rows
	origin := idx.Window.Start * rows

	audible := &runAcc{runs: []RecheckRun{}, tag: func(r *RecheckRun, key string) { r.Kind = key }}
	confirmed := &runAcc{runs: []RecheckRun{}, tag: func(r *RecheckRun, key string) { r.Basis = key }}
	weak := &runAcc{runs: []RecheckRun{}, tag: func(r *RecheckRun, key string) { r.Reason = key }}
	frozenRun, currentRun := 0, 0
	for row := first; row < last; row++ {
		for row >= idx.Coverage[frozenRun].End {
			frozenRun++
		}
		for row >= render.Coverage[currentRun].End {
			currentRun++
		}
		frozenStatus, currentStatus := idx.Coverage[frozenRun].Status, render.Coverage[currentRun].Status
		var aKey, cKey, wKey string
		switch {
		case frozenStatus != register.Readable && currentStatus != register.Readable:
			aKey, wKey = AudibleSilence, WeakSilence
		case frozenStatus != register.Readable:
			wKey = WeakNewMaterial
		case currentStatus != register.Readable:
			wKey = WeakNowSilent
		default:
			fi, ci := (row-origin)*2, (row-first)*2
			switch {
			case frozen[fi] != render.Samples[ci] || frozen[fi+1] != render.Samples[ci+1]:
				wKey = WeakDifferent
			case atRail(frozen[fi]) || atRail(frozen[fi+1]):
				// Both sides sit on the output rails: the same sound comes out,
				// but the original readings cannot be confirmed from a clipped match.
				aKey, wKey = AudibleSound, WeakRail
			default:
				aKey = AudibleSound
				source := (row + reel.Lead) / rows
				if recorded := source - idx.Window.Start; recorded >= 0 && recorded < len(idx.Pictures) && idx.Pictures[recorded].Sheet != "" && idx.Pictures[recorded].Sheet == reel.Sheets[source].Digest {
					cKey = BasisPosition
				} else {
					cKey = BasisReading
				}
			}
		}
		audible.step(aKey, row)
		confirmed.step(cKey, row)
		weak.step(wKey, row)
		result.Totals.Rows++
		if aKey != "" {
			result.Totals.Audible++
			if aKey == AudibleSound {
				result.Totals.Sound++
			}
		}
		if cKey != "" {
			result.Totals.Confirmed++
		}
		if wKey != "" {
			result.Totals.Weak++
		}
	}
	audible.close(last)
	confirmed.close(last)
	weak.close(last)
	result.Audible, result.Confirmed, result.Weak = audible.runs, confirmed.runs, weak.runs
	result.Pictures = recheckPictures(reel, idx, segment)
	return result, nil
}

// recheckPictures compares the frozen picture index against the pages now
// registered for every frame that shows or supplies sound for the segment.
// Frames identical at both times (present or absent) are not listed.
func recheckPictures(reel *capture.Reel, idx parcel.Index, segment register.Window) []RecheckPicture {
	rows := reel.Rows
	seen := make(map[int]bool)
	frames := make([]int, 0, 2*(segment.End-segment.Start))
	add := func(frame int) {
		if frame >= 0 && frame < reel.Frames && !seen[frame] {
			seen[frame] = true
			frames = append(frames, frame)
		}
	}
	for frame := segment.Start; frame < segment.End; frame++ {
		add(frame)
	}
	low, high := segment.Start*rows+reel.Lead, segment.End*rows-1+reel.Lead
	for frame := low / rows; frame <= high/rows; frame++ {
		add(frame)
	}
	sort.Ints(frames)
	notes := make([]RecheckPicture, 0)
	for _, frame := range frames {
		note := RecheckPicture{Frame: frame}
		frozenSheet := ""
		if recorded := frame - idx.Window.Start; recorded >= 0 && recorded < len(idx.Pictures) {
			frozenSheet = idx.Pictures[recorded].Sheet
		} else {
			note.State = PictureUnrecorded
		}
		sheet, exists := reel.Sheets[frame]
		if note.State == "" {
			switch {
			case frozenSheet == "" && !exists:
				continue
			case frozenSheet == "":
				note.State = PictureAdded
			case !exists:
				note.State = PictureRemoved
			case frozenSheet == sheet.Digest:
				continue
			default:
				note.State = PictureReplaced
			}
		}
		note.Frozen = frozenSheet
		if exists {
			note.Current = sheet.Digest
		}
		notes = append(notes, note)
	}
	return notes
}
