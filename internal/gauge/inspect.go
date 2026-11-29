package gauge

import (
	"errors"
	"fmt"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
)

// Exclusion is a rectangle the operator circled on a rendered reference sheet.
// Rows are half-open picture rows on the named frame; Lanes selects the sound
// lanes the circle touches, so a circle crossing both lanes excludes both.
type Exclusion struct {
	Frame int
	Rows  capture.Span
	Lanes [2]bool
}

// Entry carries the as-is and avoided means for one endpoint of one lane.
type Entry struct {
	Kind     string   `json:"kind"`
	Cells    int      `json:"cells"`
	Excluded int      `json:"excluded_cells"`
	Mean     float64  `json:"mean"`
	Adjusted *float64 `json:"adjusted_mean"`
	Status   string   `json:"status"`
}

// LaneInspect explains whether an avoidance can be trusted for one sound lane.
type LaneInspect struct {
	Lane     int      `json:"lane"`
	Entries  [2]Entry `json:"entries"`
	Contrast float64  `json:"contrast_after"`
	// Status is "supported" when remaining references explain the change,
	// "empty" when avoidance leaves no reference cell, or "low_contrast"
	// when the surviving cells cannot span the required 1024-level range.
	Status string `json:"status"`
}

type InspectResult struct {
	Profile string         `json:"profile"`
	Lanes   [2]LaneInspect `json:"lanes"`
}

const (
	StatusSupported   = "supported"
	StatusEmpty       = "empty_reference"
	StatusLowContrast = "low_contrast"

	minContrast = 1024
)

// Inspect measures the profile while pretending the excluded rectangles are
// dust. Each lane keeps an independent verdict because a circle may touch only
// one lane, and one lane may run out of reference while the other still works.
func Inspect(reel *capture.Reel, id string, exclusions []Exclusion) (InspectResult, error) {
	if id == "" {
		id = reel.Profiles[0].ID
	}
	var profile capture.Profile
	found := false
	for _, candidate := range reel.Profiles {
		if candidate.ID == id {
			profile, found = candidate, true
			break
		}
	}
	if !found {
		return InspectResult{}, fmt.Errorf("unknown profile %q", id)
	}
	if _, ok := reel.Sheets[profile.Dark.Frame]; !ok {
		return InspectResult{}, errors.New("dark reference sheet missing")
	}
	if _, ok := reel.Sheets[profile.Clear.Frame]; !ok {
		return InspectResult{}, errors.New("clear reference sheet missing")
	}
	result := InspectResult{Profile: id}
	for lane, columns := range reel.Lanes {
		dark := inspectEntry(reel, "dark", lane, columns, profile.Dark, exclusions)
		clear := inspectEntry(reel, "clear", lane, columns, profile.Clear, exclusions)
		inspection := LaneInspect{Lane: lane, Entries: [2]Entry{dark, clear}}
		switch {
		case dark.Status == StatusEmpty || clear.Status == StatusEmpty:
			inspection.Status = StatusEmpty
		case dark.Adjusted == nil || clear.Adjusted == nil:
			inspection.Status = StatusEmpty
		default:
			inspection.Contrast = *clear.Adjusted - *dark.Adjusted
			if inspection.Contrast < minContrast {
				inspection.Status = StatusLowContrast
			} else {
				inspection.Status = StatusSupported
			}
		}
		result.Lanes[lane] = inspection
	}
	return result, nil
}

func inspectEntry(reel *capture.Reel, kind string, lane int, columns capture.Span, patch capture.Patch, exclusions []Exclusion) Entry {
	sheet := reel.Sheets[patch.Frame]
	entry := Entry{Kind: kind, Cells: columns.Width() * patch.Rows.Width(), Mean: Mean(sheet, columns, patch.Rows)}
	total, kept := meanAvoiding(sheet, lane, columns, patch, exclusions)
	entry.Excluded = entry.Cells - kept
	if kept == 0 {
		entry.Status = StatusEmpty
		return entry
	}
	adjusted := total / float64(kept)
	entry.Adjusted = &adjusted
	entry.Status = StatusSupported
	return entry
}

func meanAvoiding(sheet capture.Sheet, lane int, columns capture.Span, patch capture.Patch, exclusions []Exclusion) (sum float64, kept int) {
	for y := patch.Rows.X0; y < patch.Rows.X1; y++ {
		for x := columns.X0; x < columns.X1; x++ {
			skip := false
			for _, exclusion := range exclusions {
				if exclusion.Lanes[lane] && exclusion.Frame == patch.Frame && y >= exclusion.Rows.X0 && y < exclusion.Rows.X1 {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
			sum += float64(sheet.Gray(x, y))
			kept++
		}
	}
	return sum, kept
}
