package lightbench

import (
	"strconv"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

// parseExclusions reads the repeated exclusion parameters the browser derives
// from the drawn circle: exclusion_frame, exclusion_start, exclusion_end and
// exclusion_lanes ("left", "right", or "left,right").
func parseExclusions(query map[string][]string, reel *capture.Reel) ([]gauge.Exclusion, bool) {
	frames, hasFrame := query["exclusion_frame"]
	starts := query["exclusion_start"]
	ends := query["exclusion_end"]
	lanes := query["exclusion_lanes"]
	if !hasFrame {
		return nil, true
	}
	if len(frames) != len(starts) || len(frames) != len(ends) || len(frames) != len(lanes) || len(frames) == 0 {
		return nil, false
	}
	result := make([]gauge.Exclusion, 0, len(frames))
	for index := range frames {
		frame, errFrame := strconv.Atoi(frames[index])
		start, errStart := strconv.Atoi(starts[index])
		end, errEnd := strconv.Atoi(ends[index])
		if errFrame != nil || errStart != nil || errEnd != nil {
			return nil, false
		}
		if frame < 0 || frame >= reel.Frames || start < 0 || end <= start || end > reel.Rows {
			return nil, false
		}
		selection := gauge.Exclusion{Frame: frame, Rows: capture.Span{X0: start, X1: end}}
		switch lanes[index] {
		case "left":
			selection.Lanes = [2]bool{true, false}
		case "right":
			selection.Lanes = [2]bool{false, true}
		case "left,right":
			selection.Lanes = [2]bool{true, true}
		default:
			return nil, false
		}
		result = append(result, selection)
	}
	return result, true
}

func parseProbe(query map[string][]string, reel *capture.Reel, window register.Window) (int, int, bool) {
	frame, errFrame := strconv.Atoi(first(query, "probe_frame"))
	row, errRow := strconv.Atoi(first(query, "probe_row"))
	if errFrame != nil || errRow != nil {
		return 0, 0, false
	}
	if frame < window.Start || frame >= window.End || row < 0 || row >= reel.Rows {
		return 0, 0, false
	}
	return frame, row, true
}

func first(query map[string][]string, key string) string {
	if values := query[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}
