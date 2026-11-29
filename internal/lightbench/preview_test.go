package lightbench

import (
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

func fixtureReel(rows, frames, lead int, sheets ...int) *capture.Reel {
	available := make(map[int]capture.Sheet, len(sheets))
	for _, frame := range sheets {
		available[frame] = capture.Sheet{Depth: 16}
	}
	return &capture.Reel{
		Header: capture.Header{Name: "test-reel", Rows: rows, FPS: 24, Frames: frames, Lead: lead},
		Sheets: available,
		Digest: "fixture-digest",
	}
}

func TestDiffWindowsClassifiesIndependentPictureAndSound(t *testing.T) {
	// Frame 2 has no scanned picture page; lead +3 shifts every sound window.
	reel := fixtureReel(10, 5, 3, 0, 1, 3, 4)
	base := register.Window{Start: 1, End: 4}
	candidate := register.Window{Start: 1, End: 5}
	runs := register.Coverage(reel, candidate)
	diff := diffWindows(reel, base, candidate, runs)

	if diff.LostReadableRows != 0 || len(diff.RemovedSegments) != 0 {
		t.Fatalf("expected no removed rows, got %+v", diff.RemovedSegments)
	}
	if len(diff.AddedSegments) != 1 {
		t.Fatalf("expected one added segment, got %+v", diff.AddedSegments)
	}
	segment := diff.AddedSegments[0]
	// Frame 4 keeps its picture page while seven sound rows stay on the sheet
	// and the remaining three fall past the reel tail.
	if segment.Start != 4 || segment.End != 5 || segment.PictureGap {
		t.Fatalf("unexpected segment: %+v", segment)
	}
	if segment.SoundStatus != soundMixed || segment.ReadableRows != 7 {
		t.Fatalf("expected mixed reel-tail status with 7 readable rows, got %+v", segment)
	}
	if diff.AddedReadableRows != 7 {
		t.Fatalf("expected 7 added readable rows, got %d", diff.AddedReadableRows)
	}
}

func TestDiffWindowsSoundWithoutPicture(t *testing.T) {
	// Adding the gap frame 2: no picture page, but three offset sound rows land
	// on the scanned frame 3, so audible rows arrive without a picture.
	reel := fixtureReel(10, 5, 3, 0, 1, 3, 4)
	base := register.Window{Start: 3, End: 4}
	candidate := register.Window{Start: 1, End: 4}
	diff := diffWindows(reel, base, candidate, register.Coverage(reel, candidate))

	if diff.AddedReadableRows != 10 {
		t.Fatalf("expected 10 added readable rows, got %d", diff.AddedReadableRows)
	}
	var gap *frameSegment
	for i := range diff.AddedSegments {
		if diff.AddedSegments[i].Start == 2 {
			gap = &diff.AddedSegments[i]
		}
	}
	if gap == nil {
		t.Fatalf("gap frame segment missing: %+v", diff.AddedSegments)
	}
	if !gap.PictureGap || gap.ReadableRows != 3 || gap.SoundStatus != soundMixed {
		t.Fatalf("expected sound-without-picture segment, got %+v", gap)
	}
}

func TestDiffWindowsPictureWithoutSound(t *testing.T) {
	// A lead equal to the whole reel length pushes every source row outside.
	// The added frame keeps its picture but contributes no audible rows.
	reel := fixtureReel(10, 2, 20, 0, 1)
	base := register.Window{Start: 0, End: 1}
	candidate := register.Window{Start: 0, End: 2}
	diff := diffWindows(reel, base, candidate, register.Coverage(reel, candidate))

	if len(diff.AddedSegments) != 1 {
		t.Fatalf("expected one added segment, got %+v", diff.AddedSegments)
	}
	segment := diff.AddedSegments[0]
	if segment.PictureGap || segment.SoundStatus != register.Outside || segment.ReadableRows != 0 {
		t.Fatalf("expected picture-without-sound segment, got %+v", segment)
	}
}

func TestDiffWindowsMergesMatchingNeighborsAndPricesRemovals(t *testing.T) {
	// With no lead and every page scanned, shrinking the window merges the two
	// fully readable removed frames into one half-open segment.
	reel := fixtureReel(10, 5, 0, 0, 1, 2, 3, 4)
	base := register.Window{Start: 0, End: 4}
	candidate := register.Window{Start: 2, End: 4}
	diff := diffWindows(reel, base, candidate, register.Coverage(reel, candidate))

	if len(diff.RemovedSegments) != 1 {
		t.Fatalf("expected merged removed segment, got %+v", diff.RemovedSegments)
	}
	segment := diff.RemovedSegments[0]
	if segment.Start != 0 || segment.End != 2 || segment.PictureGap {
		t.Fatalf("unexpected merged segment: %+v", segment)
	}
	if segment.SoundStatus != register.Readable || segment.ReadableRows != 20 {
		t.Fatalf("expected 20 lost readable rows, got %+v", segment)
	}
	if diff.LostReadableRows != 20 || diff.AddedReadableRows != 0 {
		t.Fatalf("unexpected diff totals: %+v", diff)
	}
}

func TestDiffWindowsIdenticalWindows(t *testing.T) {
	reel := fixtureReel(10, 5, 3, 0, 1, 3, 4)
	window := register.Window{Start: 1, End: 4}
	diff := diffWindows(reel, window, window, register.Coverage(reel, window))
	if diff.AddedReadableRows != 0 || diff.LostReadableRows != 0 {
		t.Fatalf("identical windows must not diff: %+v", diff)
	}
	if len(diff.AddedSegments) != 0 || len(diff.RemovedSegments) != 0 {
		t.Fatalf("identical windows must have no segments: %+v", diff)
	}
}
