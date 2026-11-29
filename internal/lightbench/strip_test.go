package lightbench

import (
	"image"
	"image/color"
	"runtime"
	"testing"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
)

var projected *image.Gray

// scaleReel is a one-frame 16-bit reel whose picture rows exercise the
// strip's 8-bit conversion. Each band separates the strip's rule — average
// the run's 16-bit intensities, then divide by 257 — from taking the high
// byte of each sample:
//
//	rows  0– 3: 256    averages to 0;   high byte would give 1
//	rows  4– 7: 60000  averages to 233; high byte would give 234
//	rows  8–11: 100, 412, 412, 100 — a mixed run averaging to 256, i.e. 0;
//	           the high byte of that average would give 1
//	rows 12–15: 65535  full scale 255, where both rules agree
func scaleReel() *capture.Reel {
	bands := []struct {
		first, last int
		values      [4]uint16
	}{
		{0, 4, [4]uint16{256, 256, 256, 256}},
		{4, 8, [4]uint16{60000, 60000, 60000, 60000}},
		{8, 12, [4]uint16{100, 412, 412, 100}},
		{12, 16, [4]uint16{65535, 65535, 65535, 65535}},
	}
	bitmap := image.NewGray16(image.Rect(0, 0, 16, 16))
	for _, band := range bands {
		for row := band.first; row < band.last; row++ {
			for x := 0; x < 16; x++ {
				bitmap.SetGray16(x, row, color.Gray16{Y: band.values[row-band.first]})
			}
		}
	}
	return &capture.Reel{
		Header: capture.Header{
			Name: "scale-test", Width: 16, Rows: 16, FPS: 24, Frames: 1,
			Picture: capture.Span{X0: 0, X1: 8},
			Lanes:   [2]capture.Span{{X0: 8, X1: 12}, {X0: 12, X1: 16}},
		},
		Sheets: map[int]capture.Sheet{0: {Bitmap: bitmap, Depth: 16, Digest: "scale-page"}},
	}
}

func fullPlate(t *testing.T, reel *capture.Reel) capture.Plate {
	t.Helper()
	plate, err := reel.Plate(0, reel.Picture, capture.Span{X0: 0, X1: reel.Rows})
	if err != nil {
		t.Fatal(err)
	}
	if !plate.Present {
		t.Fatal("expected a registered page")
	}
	return plate
}

func columnPixels(strip *image.Gray, y int) []byte {
	row := make([]byte, strip.Bounds().Dx())
	for x := range row {
		row[x] = strip.Pix[y*strip.Stride+x]
	}
	return row
}

func TestProjectAveragesThenScales(t *testing.T) {
	plate := fullPlate(t, scaleReel())

	// One source row per output column pins the 16-bit to 8-bit scaling.
	strip := project(plate, 16, 8)
	want := []byte{0, 0, 0, 0, 233, 233, 233, 233, 0, 1, 1, 0, 255, 255, 255, 255}
	for y := 0; y < 8; y++ {
		if got := columnPixels(strip, y); !equalBytes(got, want) {
			t.Fatalf("single-row runs, y=%d: got %v, want %v (high-byte rule would give [1 1 1 1 234 234 234 234 0 1 1 0 255 255 255 255])", y, got, want)
		}
	}

	// Four-row runs pin averaging before scaling: the mixed band sums to
	// 1024, averages to 256, and divides to 0 — not the high byte 1.
	strip = project(plate, 4, 8)
	want = []byte{0, 233, 0, 255}
	for y := 0; y < 8; y++ {
		if got := columnPixels(strip, y); !equalBytes(got, want) {
			t.Fatalf("four-row runs, y=%d: got %v, want %v (high-byte rule would give [1 234 1 255])", y, got, want)
		}
	}
}

func equalBytes(a, b []byte) bool {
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

// allocReel mirrors the sample captures: one 64×2000 16-bit page.
func allocReel() *capture.Reel {
	bitmap := image.NewGray16(image.Rect(0, 0, 128, 2000))
	for i := range bitmap.Pix {
		bitmap.Pix[i] = byte(i * 31)
	}
	return &capture.Reel{
		Header: capture.Header{
			Name: "alloc-test", Width: 128, Rows: 2000, FPS: 24, Frames: 1,
			Picture: capture.Span{X0: 0, X1: 64},
			Lanes:   [2]capture.Span{{X0: 72, X1: 88}, {X0: 92, X1: 108}},
		},
		Sheets: map[int]capture.Sheet{0: {Bitmap: bitmap, Depth: 16, Digest: "alloc-page"}},
	}
}

// TestProjectAllocatesOnlyThumbnail guards the strip's memory shape: each
// render reads the registered page in place and allocates only its 768×64
// output. Materializing the 64×2000 16-bit page would add 256 KiB per render.
func TestProjectAllocatesOnlyThumbnail(t *testing.T) {
	reel := allocReel()
	plate := fullPlate(t, reel)
	if plate.Sheet.Bitmap != reel.Sheets[0].Bitmap {
		t.Fatal("projection must read the registered page, not a copy")
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	const runs = 16
	for i := 0; i < runs; i++ {
		projected = project(plate, 768, 64)
	}
	runtime.ReadMemStats(&after)
	perRun := (after.TotalAlloc - before.TotalAlloc) / runs
	if budget := uint64(96 << 10); perRun > budget {
		t.Fatalf("projection allocated %d bytes per run; thumbnail output is 48 KiB, budget %d", perRun, budget)
	}
}

func BenchmarkProject(b *testing.B) {
	reel := allocReel()
	plate, err := reel.Plate(0, reel.Picture, capture.Span{X0: 0, X1: reel.Rows})
	if err != nil {
		b.Fatal(err)
	}
	// The projection reads every picture pixel of the page exactly once.
	b.SetBytes(int64(64 * 2000 * 2))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		projected = project(plate, 768, 64)
	}
}
