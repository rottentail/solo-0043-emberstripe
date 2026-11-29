package view

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

var (
	missing = color.RGBA{R: 119, G: 46, B: 56, A: 255}
	outside = color.RGBA{R: 72, G: 71, B: 65, A: 255}
	grid    = color.RGBA{R: 43, G: 48, B: 52, A: 255}
	trace   = color.RGBA{R: 241, G: 175, B: 79, A: 255}
	clip    = color.RGBA{R: 255, G: 71, B: 87, A: 255}
)

var probeShades = [MaxProbes]color.RGBA{
	{R: 56, G: 189, B: 248, A: 255},
	{R: 244, G: 114, B: 182, A: 255},
}

// rowBounds maps one output pixel row to the half-open picture rows it shows.
// With native height every pixel row shows exactly one picture row.
func rowBounds(g geometry, y int) (int, int) {
	first := g.start + y*(g.end-g.start)/g.height
	last := g.start + (y+1)*(g.end-g.start)/g.height
	if last <= first {
		last = first + 1
	}
	if last > g.end {
		last = g.end
	}
	return first, last
}

// pixelRow maps a picture row onto the output pixel row that contains it.
func pixelRow(g geometry, row int) int {
	y := (row - g.start) * g.height / (g.end - g.start)
	if y < 0 {
		y = 0
	}
	if y >= g.height {
		y = g.height - 1
	}
	return y
}

func render(reel *capture.Reel, g gauge.Gauge, geom geometry, probes []ProbeEvidence) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, geom.width, geom.height))
	picture := reel.Picture
	for y := 0; y < geom.height; y++ {
		first, last := rowBounds(geom, y)
		renderPictureRow(dst, reel, geom, picture, y, first, last)
		for lane := range 2 {
			renderLaneRow(dst, reel, g, geom, lane, y, first, last)
		}
	}
	paintProbes(dst, geom, probes)
	var b bytes.Buffer
	if err := png.Encode(&b, dst); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// renderPictureRow averages every picture pixel that falls inside this output
// pixel, so a downscaled export still shows the same exposure envelope.
func renderPictureRow(dst *image.RGBA, reel *capture.Reel, geom geometry, picture capture.Span, y, first, last int) {
	sheet, ok := reel.Sheets[geom.frame]
	for x := 0; x < geom.picturePixels; x++ {
		if !ok {
			dst.SetRGBA(x, y, missing)
			continue
		}
		x0 := picture.X0 + x*picture.Width()/geom.picturePixels
		x1 := picture.X0 + (x+1)*picture.Width()/geom.picturePixels
		x0, x1 = min(x0, picture.X1-1), max(x1, x0+1)
		x1 = min(x1, picture.X1)
		var total, count uint64
		for row := first; row < last; row++ {
			for column := x0; column < x1; column++ {
				total += uint64(sheet.Gray(column, row))
				count++
			}
		}
		shade := color.RGBA{A: 255}
		if count > 0 {
			// Truncate like the scanner's own 16-to-8 bit readout so a
			// native-height export stays pixel-identical to the old view.
			v := uint8((total / count) >> 8)
			shade = color.RGBA{R: v, G: v, B: v, A: 255}
		}
		dst.SetRGBA(x, y, shade)
	}
}

// renderLaneRow compresses the selected sound rows into one output pixel row.
// Readable extrema are kept so activity survives downscaling; coverage states
// stay distinct even when several source rows share a pixel.
func renderLaneRow(dst *image.RGBA, reel *capture.Reel, g gauge.Gauge, geom geometry, lane, y, first, last int) {
	base := geom.picturePixels
	if lane == 1 {
		base += geom.lanePixels[0]
	}
	readable, clipped, outsideRows := false, false, false
	minSample, maxSample := int16(32767), int16(-32768)
	for row := first; row < last; row++ {
		value := readout.Trace(reel, g, geom.frame*reel.Rows+row)
		switch value.Status {
		case register.Readable:
			readable = true
			minSample = min(minSample, value.Sample[lane])
			maxSample = max(maxSample, value.Sample[lane])
			clipped = clipped || value.Clipped[lane]
		case register.Outside:
			outsideRows = true
		}
	}
	band := grid
	switch {
	case !readable && outsideRows:
		band = outside
	case !readable:
		band = missing
	}
	for x := 0; x < geom.lanePixels[lane]; x++ {
		dst.SetRGBA(base+x, y, band)
	}
	if !readable {
		return
	}
	startX := samplePixel(minSample, geom.lanePixels[lane])
	endX := samplePixel(maxSample, geom.lanePixels[lane])
	if endX < startX {
		startX, endX = endX, startX
	}
	paint := trace
	if clipped {
		paint = clip
	}
	for x := startX; x <= endX; x++ {
		dst.SetRGBA(base+x, y, paint)
	}
}

func samplePixel(sample int16, width int) int {
	if width < 2 {
		return 0
	}
	x := (int(sample) + 32767) * (width - 1) / 65534
	if x < 0 {
		x = 0
	}
	if x >= width {
		x = width - 1
	}
	return x
}

// paintProbes draws the read addresses as full width rules. When two probes
// share one output pixel the rule is split into two colors so the shared pixel
// is visible at a glance; the independent readout lives in the evidence.
func paintProbes(dst *image.RGBA, geom geometry, probes []ProbeEvidence) {
	var visible []ProbeEvidence
	for _, probe := range probes {
		if probe.Visible {
			visible = append(visible, probe)
		}
	}
	switch len(visible) {
	case 0:
		return
	case 1:
		paintRule(dst, 0, geom.width, visible[0].Pixel.Y, shadeOf(visible[0]))
	default:
		first, second := visible[0], visible[1]
		if first.Pixel.Y == second.Pixel.Y {
			half := geom.width / 2
			paintRule(dst, 0, half, first.Pixel.Y, shadeOf(first))
			paintRule(dst, half, geom.width, second.Pixel.Y, shadeOf(second))
			return
		}
		paintRule(dst, 0, geom.width, first.Pixel.Y, shadeOf(first))
		paintRule(dst, 0, geom.width, second.Pixel.Y, shadeOf(second))
	}
}

func shadeOf(probe ProbeEvidence) color.RGBA {
	for index, shade := range probeShades {
		if probe.Color == probeColors[index] {
			return shade
		}
	}
	return probeShades[0]
}

func paintRule(dst *image.RGBA, from, to, y int, paint color.RGBA) {
	for x := from; x < to; x++ {
		dst.SetRGBA(x, y, paint)
	}
}
