package lightbench

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strconv"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
	"github.com/rottentail/solo-0043-emberstripe/internal/station"
	"github.com/rottentail/solo-0043-emberstripe/internal/wave"
)

type patchGeometry struct {
	Kind    string       `json:"kind"`
	Frame   int          `json:"frame"`
	Rows    capture.Span `json:"rows"`
	Present bool         `json:"present"`
	Depth   int          `json:"depth,omitempty"`
}

type referenceCard struct {
	Profile string           `json:"profile"`
	Usable  bool             `json:"usable"`
	Reason  string           `json:"reason,omitempty"`
	Lanes   [2]capture.Span  `json:"lanes"`
	Patches [2]patchGeometry `json:"patches"`
}

func (b *bench) reference(w http.ResponseWriter, r *http.Request) {
	reel, ok := b.reel(w, r)
	if !ok {
		return
	}
	profile, found := findProfile(reel, r.URL.Query().Get("profile"))
	if !found {
		problem(w, http.StatusBadRequest, "标定不存在。")
		return
	}
	card := referenceCard{Profile: profile.ID, Lanes: reel.Lanes}
	for index, patch := range []capture.Patch{profile.Dark, profile.Clear} {
		geometry := patchGeometry{Kind: []string{"dark", "clear"}[index], Frame: patch.Frame, Rows: patch.Rows}
		if sheet, present := reel.Sheets[patch.Frame]; present {
			geometry.Present, geometry.Depth = true, sheet.Depth
		}
		card.Patches[index] = geometry
	}
	if _, err := gauge.Measure(reel, profile.ID); err != nil {
		card.Reason = err.Error()
	} else {
		card.Usable = true
	}
	writeJSON(w, http.StatusOK, card)
}

const referenceColumnWidth = 96

// referenceSheet renders the lane bands of one reference frame so the browser
// can show the real scanned page behind the calibration patches. Rows keep the
// native picture-row scale used by the patch geometry and exclusion circles.
func (b *bench) referenceSheet(w http.ResponseWriter, r *http.Request) {
	reel, ok := b.reel(w, r)
	if !ok {
		return
	}
	frame, err := strconv.Atoi(r.URL.Query().Get("frame"))
	if err != nil || frame < 0 || frame >= reel.Frames {
		problem(w, http.StatusBadRequest, "参考页超出扫描卷范围。")
		return
	}
	sheet, present := reel.Sheets[frame]
	if !present {
		problem(w, http.StatusNotFound, "该参考页没有扫描页。")
		return
	}
	profile, found := findProfile(reel, r.URL.Query().Get("profile"))
	if !found {
		problem(w, http.StatusBadRequest, "标定不存在。")
		return
	}
	gap := reel.Lanes[1].X0 - reel.Lanes[0].X1
	span := capture.Span{X0: reel.Lanes[0].X0, X1: reel.Lanes[1].X1}
	width := 2*referenceColumnWidth + max(0, gap)
	canvas := image.NewRGBA(image.Rect(0, 0, width, reel.Rows))
	bounds := color.RGBA{R: 246, G: 160, B: 105, A: 255}
	for row := 0; row < reel.Rows; row++ {
		for x := 0; x < width; x++ {
			value := uint8(sheet.Gray(span.X0+x, row) >> 8)
			canvas.SetRGBA(x, row, color.RGBA{value, value, value, 255})
		}
		for lane := range reel.Lanes {
			if marked(profile.Dark, frame, row) || marked(profile.Clear, frame, row) {
				edge := referenceColumnWidth
				if lane == 1 {
					edge = width - referenceColumnWidth
				}
				canvas.SetRGBA(edge, row, bounds)
			}
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, canvas); err != nil {
		problem(w, http.StatusInternalServerError, "暂时无法绘制参考页。")
		return
	}
	etag := fmt.Sprintf(`"%s-%d-reference-v1"`, reel.Digest, frame)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(data.Len()))
	_, _ = w.Write(data.Bytes())
}

func marked(patch capture.Patch, frame, row int) bool {
	return patch.Frame == frame && row >= patch.Rows.X0 && row < patch.Rows.X1
}

func findProfile(reel *capture.Reel, id string) (capture.Profile, bool) {
	if id == "" && len(reel.Profiles) > 0 {
		return reel.Profiles[0], true
	}
	for _, profile := range reel.Profiles {
		if profile.ID == id {
			return profile, true
		}
	}
	return capture.Profile{}, false
}

type inspectionResponse struct {
	Window  register.Window       `json:"window"`
	Rate    int                   `json:"rate"`
	Current gauge.Gauge           `json:"current"`
	Avoided gauge.Gauge           `json:"avoided"`
	Details gauge.InspectResult   `json:"inspection"`
	Whole   readout.Difference    `json:"window_comparison"`
	Probe   station.ProbeAudition `json:"probe_audition"`
}

func (b *bench) inspect(w http.ResponseWriter, r *http.Request) {
	reel, ok := b.reel(w, r)
	if !ok {
		return
	}
	window, ok := requestedWindow(r, reel.Header)
	if !ok {
		problem(w, http.StatusBadRequest, "请填写卷内的起止画格，每窗最多 48 格。")
		return
	}
	query := r.URL.Query()
	exclusions, ok := parseExclusions(query, reel)
	if !ok {
		problem(w, http.StatusBadRequest, "圈选范围需要有效的参考页、行段和声槽。")
		return
	}
	probeFrame, probeRow, ok := parseProbe(query, reel, window)
	if !ok {
		problem(w, http.StatusBadRequest, "探针需要位于当前画格窗内。")
		return
	}
	result, err := station.Inspect(reel, window, query.Get("profile"), exclusions, probeFrame, probeRow)
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, "该标定缺少参考页或灰阶对比不足，无法查验。")
		return
	}
	writeJSON(w, http.StatusOK, inspectionResponse{
		Window: result.Window, Rate: register.Rate(reel.Header), Current: result.Current,
		Avoided: result.Avoided, Details: result.Details, Whole: result.Whole, Probe: result.Probe,
	})
}

func (b *bench) inspectAudition(w http.ResponseWriter, r *http.Request) {
	reel, ok := b.reel(w, r)
	if !ok {
		return
	}
	window, ok := requestedWindow(r, reel.Header)
	if !ok {
		problem(w, http.StatusBadRequest, "请填写卷内的起止画格，每窗最多 48 格。")
		return
	}
	query := r.URL.Query()
	exclusions, ok := parseExclusions(query, reel)
	if !ok {
		problem(w, http.StatusBadRequest, "圈选范围需要有效的参考页、行段和声槽。")
		return
	}
	avoided, _, err := station.AvoidedGauge(reel, query.Get("profile"), exclusions)
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, "避开后有槽缺少有效参考，请送回实物复查。")
		return
	}
	render := readout.Extract(reel, avoided, window)
	data := wave.Encode(register.Rate(reel.Header), render.Samples)
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}
