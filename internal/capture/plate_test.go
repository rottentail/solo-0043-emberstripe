package capture

import (
	"image"
	"image/color"
	"testing"
)

// plateReel is a three-frame reel with a 16-bit page on frame 0, no page on
// frame 1, and an 8-bit page on frame 2. Pixel values encode their own
// coordinates: the intensity at (x, y) is x*1000+y.
func plateReel() *Reel {
	bitmap := image.NewGray16(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			bitmap.SetGray16(x, y, color.Gray16{Y: uint16(x*1000 + y)})
		}
	}
	return &Reel{
		Header: Header{
			Name: "plate-test", Width: 16, Rows: 16, FPS: 24, Frames: 3,
			Picture: Span{X0: 4, X1: 12},
			Lanes:   [2]Span{{X0: 12, X1: 14}, {X0: 14, X1: 16}},
		},
		Sheets: map[int]Sheet{
			0: {Bitmap: bitmap, Depth: 16, Digest: "frame-zero"},
			2: {Bitmap: image.NewGray(image.Rect(0, 0, 16, 16)), Depth: 8, Digest: "frame-two"},
		},
	}
}

func TestPlateLookupStates(t *testing.T) {
	reel := plateReel()
	full := Span{X0: 0, X1: reel.Rows}

	plate, err := reel.Plate(0, reel.Picture, full)
	if err != nil || !plate.Present {
		t.Fatalf("registered page: Present=%v err=%v", plate.Present, err)
	}
	if plate.Sheet.Digest != "frame-zero" || plate.Columns != reel.Picture || plate.Rows != full {
		t.Fatalf("registered page: unexpected plate %+v", plate)
	}

	// A missing page keeps the requested geometry so readers can lay out
	// placeholders and synchronized sound around the gap.
	plate, err = reel.Plate(1, reel.Picture, full)
	if err != nil || plate.Present {
		t.Fatalf("missing page: Present=%v err=%v", plate.Present, err)
	}
	if plate.Columns != reel.Picture || plate.Rows != full {
		t.Fatalf("missing page: geometry lost: %+v", plate)
	}

	for _, frame := range []int{-1, 3} {
		if _, err = reel.Plate(frame, reel.Picture, full); err == nil {
			t.Fatalf("frame %d: expected outside-capture error", frame)
		}
	}
}

func TestPlateRejectsBadGeometry(t *testing.T) {
	reel := plateReel()
	full := Span{X0: 0, X1: reel.Rows}
	for _, columns := range []Span{{X0: 2, X1: 12}, {X0: 4, X1: 14}, {X0: 8, X1: 8}, {X0: 10, X1: 6}} {
		if _, err := reel.Plate(0, columns, full); err == nil {
			t.Fatalf("columns %+v: expected picture-span error", columns)
		}
	}
	for _, rows := range []Span{{X0: -1, X1: 8}, {X0: 0, X1: 17}, {X0: 4, X1: 4}} {
		if _, err := reel.Plate(0, reel.Picture, rows); err == nil {
			t.Fatalf("rows %+v: expected frame-height error", rows)
		}
	}
	if _, err := reel.Plate(0, Span{X0: 6, X1: 10}, Span{X0: 4, X1: 12}); err != nil {
		t.Fatalf("valid sub-region rejected: %v", err)
	}
}

func TestPlateMappingRules(t *testing.T) {
	reel := plateReel()
	plate, err := reel.Plate(0, reel.Picture, Span{X0: 0, X1: reel.Rows})
	if err != nil {
		t.Fatal(err)
	}
	// One output slot per source column.
	for i := 0; i < 8; i++ {
		if got := plate.Column(i, 8); got != 4+i {
			t.Fatalf("Column(%d, 8) = %d, want %d", i, got, 4+i)
		}
	}
	// Two source columns per output slot take the run's first column.
	for i := 0; i < 4; i++ {
		if got := plate.Column(i, 4); got != 4+2*i {
			t.Fatalf("Column(%d, 4) = %d, want %d", i, got, 4+2*i)
		}
	}
	// Row runs partition the range; uneven splits stay contiguous.
	runs := []Span{{X0: 0, X1: 5}, {X0: 5, X1: 10}, {X0: 10, X1: 16}}
	for i, want := range runs {
		if got := plate.RowRun(i, 3); got != want {
			t.Fatalf("RowRun(%d, 3) = %+v, want %+v", i, got, want)
		}
	}
}

// TestPlateReadsPartialRegion exercises the shared reading logic on a cropped
// column span and row range, the shape a display theme will request.
func TestPlateReadsPartialRegion(t *testing.T) {
	reel := plateReel()
	plate, err := reel.Plate(0, Span{X0: 6, X1: 10}, Span{X0: 4, X1: 12})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{6, 7, 8, 9} {
		if got := plate.Column(i, 4); got != want {
			t.Fatalf("Column(%d, 4) = %d, want %d", i, got, want)
		}
	}
	for i, want := range []Span{{X0: 4, X1: 8}, {X0: 8, X1: 12}} {
		if got := plate.RowRun(i, 2); got != want {
			t.Fatalf("RowRun(%d, 2) = %+v, want %+v", i, got, want)
		}
	}
	if got := plate.Gray(9, 11); got != 9*1000+11 {
		t.Fatalf("Gray(9, 11) = %d, want %d", got, 9*1000+11)
	}
}

func TestPlateSharesRegisteredPage(t *testing.T) {
	reel := plateReel()
	plate, err := reel.Plate(0, reel.Picture, Span{X0: 0, X1: reel.Rows})
	if err != nil {
		t.Fatal(err)
	}
	if plate.Sheet.Bitmap != reel.Sheets[0].Bitmap {
		t.Fatal("plate must reference the registered page, not a copy")
	}
}

// TestSheetGrayNativeDepths pins the shared gray reading rule: 8-bit pages
// expand to the common 16-bit scale by 257, 16-bit pages read natively.
func TestSheetGrayNativeDepths(t *testing.T) {
	eight := image.NewGray(image.Rect(0, 0, 2, 2))
	eight.SetGray(1, 1, color.Gray{Y: 200})
	if got := (Sheet{Bitmap: eight}).Gray(1, 1); got != 200*257 {
		t.Fatalf("8-bit page: Gray = %d, want %d", got, 200*257)
	}
	sixteen := image.NewGray16(image.Rect(0, 0, 2, 2))
	sixteen.SetGray16(1, 1, color.Gray16{Y: 40000})
	if got := (Sheet{Bitmap: sixteen}).Gray(1, 1); got != 40000 {
		t.Fatalf("16-bit page: Gray = %d, want %d", got, 40000)
	}
}
