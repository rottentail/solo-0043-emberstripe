package view

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
)

var testGauge = gauge.Gauge{Profile: "test", Lanes: [2]gauge.Range{
	{Dark: 6000, Clear: 60000},
	{Dark: 6000, Clear: 60000},
}}

// sheet builds a 16-bit page whose left lane reads as the gauge's clear end
// and whose right lane reads as its dark end. picture[row], when non-nil,
// fills the picture columns of that row.
func sheet(width, rows int, picture map[int]uint16) *image.Gray16 {
	bitmap := image.NewGray16(image.Rect(0, 0, width, rows))
	for y := 0; y < rows; y++ {
		for x := 0; x < width; x++ {
			value := uint16(0x2020)
			switch {
			case x >= 10 && x < 14:
				value = 60000
			case x >= 16 && x < 20:
				value = 6000
			case x < 8:
				if fill, ok := picture[y]; ok {
					value = fill
				}
			}
			bitmap.SetGray16(x, y, color.Gray16{Y: value})
		}
	}
	return bitmap
}

func decode(t *testing.T, data []byte) *image.RGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	bounds := img.Bounds()
	rgba, ok := img.(*image.RGBA)
	if !ok {
		converted := image.NewRGBA(bounds)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				converted.Set(x, y, img.At(x, y))
			}
		}
		rgba = converted
	}
	return rgba
}

func pixel(img *image.RGBA, x, y int) color.RGBA {
	return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
}

// TestOverlaySoundsWithoutPicture renders a frame whose page was never
// scanned. The picture area must show the missing-page shade while the sound
// lanes still render from the register: 缺画仍有声.
func TestOverlaySoundsWithoutPicture(t *testing.T) {
	reel := &capture.Reel{
		Header: capture.Header{
			Name: "view-test", Width: 24, Rows: 8, FPS: 24, Frames: 2, Lead: -8,
			Picture: capture.Span{X0: 0, X1: 8},
			Lanes:   [2]capture.Span{{X0: 10, X1: 14}, {X0: 16, X1: 20}},
		},
		// Frame 1 has no page; its picture rows map onto frame 0's sound.
		Sheets: map[int]capture.Sheet{0: {Bitmap: sheet(24, 8, nil), Depth: 16, Digest: "only-page"}},
	}
	data, err := Overlay(reel, testGauge, 1)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, data)
	if want := image.Rect(0, 0, 8+2*laneWidth, 8); img.Bounds() != want {
		t.Fatalf("bounds = %v, want %v", img.Bounds(), want)
	}
	for row := 0; row < 8; row++ {
		if got := pixel(img, 3, row); got != missing {
			t.Fatalf("picture area row %d = %v, want missing-page shade %v", row, got, missing)
		}
		// Lane backgrounds are drawn, not blanked with the picture.
		if got := pixel(img, 8+10, row); got != grid {
			t.Fatalf("left lane background row %d = %v, want grid %v", row, got, grid)
		}
		// Left lane reads the clear end (sample 32767 → rightmost slot),
		// right lane the dark end (sample −32767 → leftmost slot).
		if got := pixel(img, 8+laneWidth-1, row); got != trace {
			t.Fatalf("left lane trace row %d = %v, want trace %v", row, got, trace)
		}
		if got := pixel(img, 8+laneWidth, row); got != trace {
			t.Fatalf("right lane trace row %d = %v, want trace %v", row, got, trace)
		}
	}
	for _, frame := range []int{-1, 2} {
		if _, err := Overlay(reel, testGauge, frame); err == nil {
			t.Fatalf("frame %d: expected outside-capture error", frame)
		}
	}
}

// TestOverlayKeepsHighByte pins the diagnostic image's 16-bit to 8-bit
// conversion: the high byte of each picture sample. The strip's average-then-
// divide-by-257 rule would render the same page as 0, 233, 0, 255; the two
// exits keep their distinct conversions.
func TestOverlayKeepsHighByte(t *testing.T) {
	picture := map[int]uint16{0: 0x0100, 1: 0xEA60, 2: 0x00FF, 3: 0xFFFF}
	reel := &capture.Reel{
		Header: capture.Header{
			Name: "view-test", Width: 24, Rows: 4, FPS: 24, Frames: 1,
			Picture: capture.Span{X0: 0, X1: 8},
			Lanes:   [2]capture.Span{{X0: 10, X1: 14}, {X0: 16, X1: 20}},
		},
		Sheets: map[int]capture.Sheet{0: {Bitmap: sheet(24, 4, picture), Depth: 16, Digest: "scale-page"}},
	}
	data, err := Overlay(reel, testGauge, 0)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, data)
	want := []uint8{1, 234, 0, 255}
	for row, v := range want {
		for x := 0; x < 8; x++ {
			if got := pixel(img, x, row); got != (color.RGBA{R: v, G: v, B: v, A: 255}) {
				t.Fatalf("picture pixel (%d, %d) = %v, want gray %d", x, row, got, v)
			}
		}
	}
}
