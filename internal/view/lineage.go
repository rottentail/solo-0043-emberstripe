package view

import (
	"errors"
	"fmt"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
)

const (
	// StatusMatch means the evidence and the current registration name the
	// same sheet bytes, so the position can be reproduced exactly.
	StatusMatch = "match"
	// StatusRescan means the same capture, frame and role exist now, but with
	// different bytes. A recipient must not reuse the old annotation as proof.
	StatusRescan = "rescan"
	// StatusMissing means the current registration has no page for that frame.
	StatusMissing = "missing"
	// StatusNotCaptured means the snapshot itself had no page; the export only
	// records the absence, so nothing can be reproduced from bytes.
	StatusNotCaptured = "not_captured"
	// StatusFilled means the snapshot had no page but the current catalog does.
	// The annotation points at rows the old export never turned into pixels.
	StatusFilled = "filled"
)

// SheetCheck is one material comparison between exported evidence and the
// catalog a recipient currently has loaded.
type SheetCheck struct {
	Role           string `json:"role"`
	Frame          int    `json:"frame"`
	EvidenceSHA256 string `json:"evidence_sha256,omitempty"`
	CurrentSHA256  string `json:"current_sha256,omitempty"`
	Status         string `json:"status"`
}

type MaterialCheck struct {
	SheetCheck
	Depth int `json:"depth,omitempty"`
}

// ProbeCheck classifies one read address for the recipient.
type ProbeCheck struct {
	ID           string         `json:"id"`
	Frame        int            `json:"frame"`
	Row          int            `json:"row"`
	Picture      MaterialCheck  `json:"picture"`
	Sound        *MaterialCheck `json:"sound,omitempty"`
	Reproduce    Reproduce      `json:"reproduce"`
	Reproducible bool           `json:"reproducible"`
	Status       string         `json:"status"`
	Collapsed    bool           `json:"shared_pixel,omitempty"`
}

// Check is the recipient-facing verdict for one exported diagnostic image.
type Check struct {
	Version        int             `json:"version"`
	Capture        CaptureCheck    `json:"capture"`
	Frame          int             `json:"frame"`
	Export         ExportGeometry  `json:"export"`
	Picture        SheetCheck      `json:"picture"`
	Materials      []MaterialCheck `json:"materials"`
	Probes         []ProbeCheck    `json:"probes"`
	PixelCollision *PixelCollision `json:"pixel_collision,omitempty"`
	Summary        CheckSummary    `json:"summary"`
}

type CaptureCheck struct {
	Name           string `json:"name"`
	EvidenceSHA256 string `json:"evidence_sha256"`
	CurrentSHA256  string `json:"current_sha256"`
	Match          bool   `json:"match"`
}

type CheckSummary struct {
	Reproducible   int `json:"reproducible"`
	Partial        int `json:"partial"`
	AnnotationOnly int `json:"annotation_only"`
	Rescanned      int `json:"rescanned"`
	PendingRescan  int `json:"pending_rescan"`
}

const (
	verdictExact      = "exact"
	verdictPartial    = "partial"
	verdictAnnotation = "annotation_only"
	verdictRescanned  = "rescanned"
	verdictPending    = "pending_rescan"
)

// Compare tells a recipient which positions in an exported diagnostic image
// can be reproduced from the catalog currently loaded, and which are only marks
// on an older snapshot after a same-named rescan.
func Compare(evidence Evidence, reel *capture.Reel) (Check, error) {
	if evidence.Version != 1 {
		return Check{}, errors.New("unsupported evidence version")
	}
	if evidence.Capture.Name == "" || evidence.Capture.Name != reel.Name {
		return Check{}, fmt.Errorf("evidence belongs to capture %q, not %q", evidence.Capture.Name, reel.Name)
	}
	if evidence.Frame < 0 || evidence.Frame >= reel.Frames {
		return Check{}, errors.New("evidence frame outside current capture")
	}
	result := Check{
		Version:        1,
		Capture:        CaptureCheck{Name: reel.Name, EvidenceSHA256: evidence.Capture.Sha256, CurrentSHA256: reel.Digest, Match: evidence.Capture.Sha256 == reel.Digest},
		Frame:          evidence.Frame,
		Export:         evidence.Export,
		Picture:        checkSheet("picture", evidence.Frame, evidence.Picture.Sha256, reel),
		Materials:      make([]MaterialCheck, 0, len(evidence.Materials)),
		PixelCollision: evidence.PixelCollision,
	}
	for _, need := range evidence.Materials {
		ref := need.SheetRef
		check := checkSheet(need.Role, ref.Frame, ref.Sha256, reel)
		result.Materials = append(result.Materials, MaterialCheck{SheetCheck: check, Depth: ref.Depth})
	}
	collapsed := make(map[string]bool)
	if evidence.PixelCollision != nil {
		for _, id := range evidence.PixelCollision.Probes {
			collapsed[id] = true
		}
	}
	for _, probe := range evidence.Probes {
		check := ProbeCheck{
			ID: probe.ID, Frame: probe.Frame, Row: probe.Row,
			Picture:   materialCheck("picture", probe.Picture, reel),
			Reproduce: probe.Reproduce,
			Collapsed: collapsed[probe.ID],
		}
		if probe.Sound != nil {
			sound := materialCheck("sound", *probe.Sound, reel)
			check.Sound = &sound
		}
		check.Reproducible, check.Status = classify(check)
		result.Probes = append(result.Probes, check)
		switch check.Status {
		case verdictExact:
			result.Summary.Reproducible++
		case verdictPartial:
			result.Summary.Partial++
		case verdictAnnotation:
			result.Summary.AnnotationOnly++
		case verdictRescanned:
			result.Summary.Rescanned++
		case verdictPending:
			result.Summary.PendingRescan++
		}
	}
	return result, nil
}

// classify decides one probe from the picture role and, when the probe read
// sound, the independently resolved source sheet.
//
//   - exact           at least one captured role still has the same bytes and
//     no captured role mismatched; uncaptured roles simply stay visible as
//     annotation-only picture sides;
//   - partial         one role matches and another was rescanned or went
//     missing, so only part of the position is reproducible;
//   - rescanned       no role matches; the same names now point at new bytes;
//   - pending_rescan  the old export had no page, but the current catalog does;
//   - annotation_only the export recorded absence only, so the mark cannot be
//     reproduced from old bytes.
func classify(check ProbeCheck) (bool, string) {
	statuses := []string{check.Picture.Status}
	if check.Sound != nil {
		statuses = append(statuses, check.Sound.Status)
	}
	match, stale, filled := 0, 0, 0
	for _, status := range statuses {
		switch status {
		case StatusMatch:
			match++
		case StatusRescan, StatusMissing:
			stale++
		case StatusFilled:
			filled++
		}
	}
	switch {
	case stale > 0 && match > 0:
		return false, verdictPartial
	case stale > 0:
		return false, verdictRescanned
	case match > 0:
		return true, verdictExact
	case filled > 0:
		return false, verdictPending
	default:
		return false, verdictAnnotation
	}
}

func materialCheck(role string, ref SheetRef, reel *capture.Reel) MaterialCheck {
	return MaterialCheck{SheetCheck: checkSheet(role, ref.Frame, ref.Sha256, reel), Depth: ref.Depth}
}

func checkSheet(role string, frame int, evidenceSHA string, reel *capture.Reel) SheetCheck {
	check := SheetCheck{Role: role, Frame: frame, EvidenceSHA256: evidenceSHA}
	sheet, ok := reel.Sheets[frame]
	if ok {
		check.CurrentSHA256 = sheet.Digest
	}
	switch {
	case evidenceSHA == "" && ok:
		check.Status = StatusFilled
	case evidenceSHA == "":
		check.Status = StatusNotCaptured
	case !ok:
		check.Status = StatusMissing
	case evidenceSHA == sheet.Digest:
		check.Status = StatusMatch
	default:
		check.Status = StatusRescan
	}
	return check
}
