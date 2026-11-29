package view

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

const (
	// laneWidth is the native width of each sound lane beside the picture.
	laneWidth = 48

	// MinExportWidth keeps a local export wide enough for both sound lanes.
	MinExportWidth = 8
	// MaxExportWidth matches the scanner width ceiling.
	MaxExportWidth = 1024
	// MaxExportHeight bounds a local row range rendered at output resolution.
	MaxExportHeight = 4096
	// MaxProbes is the two independent read addresses the bench can circle.
	MaxProbes = 2

	EvidenceKeyword = "emberstripe.evidence"
)

var probeColors = [MaxProbes]string{"#38bdf8", "#f472b6"}

// ProbeSpec is one independent picture row inside the exported frame.
type ProbeSpec struct {
	Frame int
	Row   int
}

// Spec selects a local row range, an output size and optional probes.
// Zero width or height keeps the scanner-native diagnostic size.
type Spec struct {
	Frame  int
	Start  int
	End    int
	Width  int
	Height int
	Probes []ProbeSpec
}

// SheetRef identifies the registered scanner page bytes needed to reproduce a
// location. A page that was missing at export time still appears, so the
// recipient knows the position is only an annotation on the old image.
type SheetRef struct {
	Frame     int    `json:"frame"`
	Available bool   `json:"available"`
	Depth     int    `json:"depth,omitempty"`
	Sha256    string `json:"sha256,omitempty"`
}

// Need names why a sheet digest matters: picture pixels or sound samples.
type Need struct {
	Role string `json:"role"`
	SheetRef
}

type Pixel struct {
	Y         int    `json:"y"`
	Rows      [2]int `json:"rows"`
	Collapsed bool   `json:"collapsed"`
}

type Readout struct {
	Status  string            `json:"status"`
	Source  *register.Address `json:"source,omitempty"`
	Gray    [2]float64        `json:"gray"`
	Sample  [2]int16          `json:"sample"`
	Clipped [2]bool           `json:"clipped"`
}

// ProbeEvidence is one read address with its own readout and lineage. The
// address and readout stay independent even when two rows share a pixel.
type ProbeEvidence struct {
	ID             string    `json:"id"`
	Frame          int       `json:"frame"`
	Row            int       `json:"row"`
	PictureRow     int       `json:"picture_row"`
	Color          string    `json:"color"`
	Visible        bool      `json:"visible"`
	Pixel          *Pixel    `json:"pixel,omitempty"`
	Readout        Readout   `json:"readout"`
	Picture        SheetRef  `json:"picture"`
	Sound          *SheetRef `json:"sound,omitempty"`
	Reproduce      Reproduce `json:"reproduce"`
	AnnotationOnly bool      `json:"annotation_only"`
}

// Reproduce says whether the exact source bytes behind a location were
// recorded in the exported snapshot. The recipient still has to compare those
// digests with their own catalog, because a rescan can reuse the same name.
type Reproduce struct {
	Picture bool `json:"picture"`
	Sound   bool `json:"sound"`
}

type CollisionRead struct {
	ID     string   `json:"id"`
	Row    int      `json:"row"`
	Status string   `json:"status"`
	Sample [2]int16 `json:"sample"`
}

// PixelCollision records two probes that collapsed onto one display pixel.
// The read addresses and samples remain separate; only the picture position
// is shared.
type PixelCollision struct {
	SharedPixel        bool            `json:"shared_pixel"`
	PixelY             int             `json:"pixel_y"`
	Probes             []string        `json:"probes"`
	Rows               []int           `json:"rows"`
	IndependentReadout bool            `json:"independent_readout"`
	Reads              []CollisionRead `json:"reads"`
}

type CaptureEvidence struct {
	Name         string `json:"name"`
	Sha256       string `json:"sha256"`
	Frames       int    `json:"frames"`
	RowsPerFrame int    `json:"rows_per_frame"`
	FPS          int    `json:"fps"`
	LeadRows     int    `json:"lead_rows"`
}

type ExportGeometry struct {
	RowStart      int     `json:"row_start"`
	RowEnd        int     `json:"row_end"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	NativeWidth   int     `json:"native_width"`
	NativeHeight  int     `json:"native_height"`
	PicturePixels int     `json:"picture_pixels"`
	LanePixels    [2]int  `json:"lane_pixels"`
	RowsPerPixel  float64 `json:"rows_per_pixel"`
}

// Evidence travels with every PNG so a recipient can tell which positions are
// reproducible from matching materials and which are only marks on an older
// snapshot.
type Evidence struct {
	Version        int             `json:"version"`
	Capture        CaptureEvidence `json:"capture"`
	Frame          int             `json:"frame"`
	Export         ExportGeometry  `json:"export"`
	Picture        SheetRef        `json:"picture"`
	Coverage       []register.Run  `json:"coverage"`
	Materials      []Need          `json:"materials"`
	Probes         []ProbeEvidence `json:"probes"`
	PixelCollision *PixelCollision `json:"pixel_collision,omitempty"`
}

// Result carries the encoded PNG and the exact evidence bytes embedded in it.
type Result struct {
	PNG      []byte
	Evidence []byte
	Text     Evidence
}

// Plan validates a local export and reports its output pixel size.
func Plan(reel *capture.Reel, spec Spec) (width, height int, err error) {
	g, err := plan(reel, spec)
	if err != nil {
		return 0, 0, err
	}
	return g.width, g.height, nil
}

type geometry struct {
	frame         int
	start         int
	end           int
	width         int
	height        int
	nativeWidth   int
	picturePixels int
	lanePixels    [2]int
	rowsPerPixel  float64
}

func plan(reel *capture.Reel, spec Spec) (geometry, error) {
	if spec.Frame < 0 || spec.Frame >= reel.Frames {
		return geometry{}, errors.New("picture frame outside capture")
	}
	if spec.Start < 0 || spec.End <= spec.Start || spec.End > reel.Rows {
		return geometry{}, fmt.Errorf("expected 0 <= row_start < row_end <= %d", reel.Rows)
	}
	if spec.Width != 0 && (spec.Width < MinExportWidth || spec.Width > MaxExportWidth) {
		return geometry{}, fmt.Errorf("width must be %d–%d pixels", MinExportWidth, MaxExportWidth)
	}
	if spec.Height != 0 && (spec.Height < 1 || spec.Height > MaxExportHeight) {
		return geometry{}, fmt.Errorf("height must be 1–%d pixels", MaxExportHeight)
	}
	if len(spec.Probes) > MaxProbes {
		return geometry{}, fmt.Errorf("at most %d probes are supported", MaxProbes)
	}
	for _, probe := range spec.Probes {
		if probe.Frame != spec.Frame {
			return geometry{}, errors.New("probes must address the exported picture frame")
		}
		if probe.Row < 0 || probe.Row >= reel.Rows {
			return geometry{}, fmt.Errorf("probe row must be within 0–%d", reel.Rows-1)
		}
	}
	g := geometry{frame: spec.Frame, start: spec.Start, end: spec.End, nativeWidth: reel.Picture.Width() + 2*laneWidth}
	g.width, g.height = spec.Width, spec.Height
	if g.width == 0 {
		g.width = g.nativeWidth
	}
	if g.height == 0 {
		g.height = g.end - g.start
	}
	g.picturePixels = g.width * reel.Picture.Width() / g.nativeWidth
	if g.picturePixels < 1 {
		g.picturePixels = 1
	}
	if g.picturePixels > g.width-2 {
		g.picturePixels = g.width - 2
	}
	remaining := g.width - g.picturePixels
	g.lanePixels[0] = remaining / 2
	g.lanePixels[1] = remaining - g.lanePixels[0]
	if g.lanePixels[0] < 1 || g.lanePixels[1] < 1 {
		return geometry{}, fmt.Errorf("width %d is too narrow for two sound lanes", g.width)
	}
	g.rowsPerPixel = float64(g.end-g.start) / float64(g.height)
	return g, nil
}

func sheetRef(reel *capture.Reel, frame int) SheetRef {
	sheet, ok := reel.Sheets[frame]
	if !ok {
		return SheetRef{Frame: frame}
	}
	return SheetRef{Frame: frame, Available: true, Depth: sheet.Depth, Sha256: sheet.Digest}
}

// Export renders one local diagnostic export and builds its evidence.
func Export(reel *capture.Reel, g gauge.Gauge, spec Spec) (Result, error) {
	geom, err := plan(reel, spec)
	if err != nil {
		return Result{}, err
	}
	probes := make([]ProbeEvidence, 0, len(spec.Probes))
	for index, probe := range spec.Probes {
		probes = append(probes, inspectProbe(reel, g, geom, index, probe))
	}
	collision := detectCollision(probes)
	if collision != nil {
		fixCollapsed(probes, collision)
	}
	evidence := Evidence{
		Version:        1,
		Capture:        CaptureEvidence{Name: reel.Name, Sha256: reel.Digest, Frames: reel.Frames, RowsPerFrame: reel.Rows, FPS: reel.FPS, LeadRows: reel.Lead},
		Frame:          spec.Frame,
		Export:         exportGeometry(geom),
		Picture:        sheetRef(reel, spec.Frame),
		Coverage:       localCoverage(reel, geom),
		Probes:         probes,
		Materials:      materials(probes, sheetRef(reel, spec.Frame)),
		PixelCollision: collision,
	}
	base, err := render(reel, g, geom, probes)
	if err != nil {
		return Result{}, err
	}
	text, err := json.Marshal(evidence)
	if err != nil {
		return Result{}, err
	}
	stamped, err := stampPNG(base, EvidenceKeyword, text)
	if err != nil {
		return Result{}, err
	}
	return Result{PNG: stamped, Evidence: text, Text: evidence}, nil
}

func exportGeometry(g geometry) ExportGeometry {
	return ExportGeometry{
		RowStart: g.start, RowEnd: g.end, Width: g.width, Height: g.height,
		NativeWidth: g.nativeWidth, NativeHeight: g.end - g.start,
		PicturePixels: g.picturePixels, LanePixels: g.lanePixels, RowsPerPixel: g.rowsPerPixel,
	}
}

func inspectProbe(reel *capture.Reel, g gauge.Gauge, geom geometry, index int, probe ProbeSpec) ProbeEvidence {
	row := probe.Frame*reel.Rows + probe.Row
	value := readout.Trace(reel, g, row)
	picture := sheetRef(reel, probe.Frame)
	result := ProbeEvidence{
		ID: fmt.Sprintf("p%d", index+1), Frame: probe.Frame, Row: probe.Row, PictureRow: row,
		Color: probeColors[index], Picture: picture,
		Readout: Readout{Status: value.Status, Source: value.Source, Gray: value.Gray, Sample: value.Sample, Clipped: value.Clipped},
	}
	if value.Source != nil {
		sound := sheetRef(reel, value.Source.Frame)
		result.Sound = &sound
	}
	result.Reproduce.Picture = picture.Available
	result.Reproduce.Sound = result.Sound != nil && result.Sound.Available
	result.AnnotationOnly = !picture.Available
	if probe.Row >= geom.start && probe.Row < geom.end {
		y := pixelRow(geom, probe.Row)
		first, last := rowBounds(geom, y)
		result.Visible = true
		result.Pixel = &Pixel{Y: y, Rows: [2]int{first, last}}
	}
	return result
}

func detectCollision(probes []ProbeEvidence) *PixelCollision {
	var visible []ProbeEvidence
	for _, probe := range probes {
		if probe.Visible {
			visible = append(visible, probe)
		}
	}
	if len(visible) < 2 {
		return nil
	}
	first := visible[0]
	for _, other := range visible[1:] {
		if other.Pixel.Y != first.Pixel.Y {
			continue
		}
		reads := make([]CollisionRead, 0, 2)
		for _, probe := range []ProbeEvidence{first, other} {
			reads = append(reads, CollisionRead{ID: probe.ID, Row: probe.Row, Status: probe.Readout.Status, Sample: probe.Readout.Sample})
		}
		return &PixelCollision{
			SharedPixel: true, PixelY: first.Pixel.Y,
			Probes: []string{first.ID, other.ID}, Rows: []int{first.Row, other.Row},
			IndependentReadout: true, Reads: reads,
		}
	}
	return nil
}

func fixCollapsed(probes []ProbeEvidence, collision *PixelCollision) {
	shared := make(map[string]bool, len(collision.Probes))
	for _, id := range collision.Probes {
		shared[id] = true
	}
	for index := range probes {
		if probes[index].Pixel != nil && shared[probes[index].ID] {
			probes[index].Pixel.Collapsed = true
		}
	}
}

func localCoverage(reel *capture.Reel, g geometry) []register.Run {
	first, last := g.frame*reel.Rows+g.start, g.frame*reel.Rows+g.end
	runs := register.Coverage(reel, register.Window{Start: g.frame, End: g.frame + 1})
	result := make([]register.Run, 0, len(runs))
	for _, run := range runs {
		start, end := max(first, run.Start), min(last, run.End)
		if end <= start {
			continue
		}
		result = append(result, register.Run{Start: start, End: end, Status: run.Status})
	}
	return result
}

// materials lists every distinct sheet digest the evidence relies on, so the
// recipient can check a same-named rescan page by page.
func materials(probes []ProbeEvidence, picture SheetRef) []Need {
	seen := make(map[string]Need)
	add := func(role string, ref SheetRef) {
		key := fmt.Sprintf("%s/%d/%s", role, ref.Frame, ref.Sha256)
		seen[key] = Need{Role: role, SheetRef: ref}
	}
	add("picture", picture)
	for _, probe := range probes {
		add("picture", probe.Picture)
		if probe.Sound != nil {
			add("sound", *probe.Sound)
		}
	}
	result := make([]Need, 0, len(seen))
	for _, need := range seen {
		result = append(result, need)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Role != result[j].Role {
			return result[i].Role < result[j].Role
		}
		return result[i].Frame < result[j].Frame
	})
	return result
}
