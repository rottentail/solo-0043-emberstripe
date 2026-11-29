package station

import (
	"errors"
	"math"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

// ProbeAudition compares the current and avoided calibrations on the readable
// rows immediately around the probe, on the same picture clock as the window.
type ProbeAudition struct {
	Center   int          `json:"center_row"`
	Span     register.Run `json:"span"`
	Compared int          `json:"compared_frames"`
	Changed  [2]int       `json:"changed_samples"`
	Peak     [2]int       `json:"peak_delta"`
	RMS      [2]float64   `json:"rms_delta"`
	Status   string       `json:"status"`
}

type Inspection struct {
	Window  register.Window     `json:"window"`
	Current gauge.Gauge         `json:"current"`
	Avoided gauge.Gauge         `json:"avoided"`
	Details gauge.InspectResult `json:"inspection"`
	Whole   readout.Difference  `json:"window_comparison"`
	Probe   ProbeAudition       `json:"probe_audition"`
}

const probeRows = 120

// Inspect reruns the window calibration while excluding the circled rectangles.
// Lanes without enough surviving reference keep their original endpoints and
// are reported for physical recheck rather than producing a fake comparison.
func Inspect(reel *capture.Reel, w register.Window, profile string, exclusions []gauge.Exclusion, probeFrame, probeRow int) (Inspection, error) {
	if err := register.Validate(reel.Header, w); err != nil {
		return Inspection{}, err
	}
	current, baseline, err := RenderWindow(reel, w, profile)
	if err != nil {
		return Inspection{}, err
	}
	details, err := gauge.Inspect(reel, current.Profile, exclusions)
	if err != nil {
		return Inspection{}, err
	}
	avoided := current
	for lane, inspection := range details.Lanes {
		if inspection.Status != gauge.StatusSupported {
			// Keep the as-is endpoints: this lane cannot explain its own change.
			avoided.Lanes[lane] = current.Lanes[lane]
			continue
		}
		avoided.Lanes[lane] = gauge.Range{
			Dark:  *inspection.Entries[0].Adjusted,
			Clear: *inspection.Entries[1].Adjusted,
		}
	}
	alternative := readout.Extract(reel, avoided, w)
	origin := w.Start * reel.Rows
	result := Inspection{
		Window: w, Current: current, Avoided: avoided, Details: details,
		Whole: readout.Compare(baseline, alternative, origin),
	}
	result.Probe = compareProbe(reel, baseline, alternative, origin, w, probeFrame, probeRow)
	return result, nil
}

// AvoidedGauge builds the calibration that survives the exclusions. Lanes
// without a supported verdict are reported as errors so audition callers never
// serve a WAV pretending an unresolved lane was re-calibrated.
func AvoidedGauge(reel *capture.Reel, profile string, exclusions []gauge.Exclusion) (gauge.Gauge, gauge.InspectResult, error) {
	current, err := gauge.Measure(reel, profile)
	if err != nil {
		return gauge.Gauge{}, gauge.InspectResult{}, err
	}
	details, err := gauge.Inspect(reel, current.Profile, exclusions)
	if err != nil {
		return gauge.Gauge{}, gauge.InspectResult{}, err
	}
	for _, inspection := range details.Lanes {
		if inspection.Status != gauge.StatusSupported {
			return gauge.Gauge{}, details, errors.New("inspection leaves a lane without enough reference")
		}
	}
	avoided := current
	for lane, inspection := range details.Lanes {
		avoided.Lanes[lane] = gauge.Range{
			Dark:  *inspection.Entries[0].Adjusted,
			Clear: *inspection.Entries[1].Adjusted,
		}
	}
	return avoided, details, nil
}

func compareProbe(reel *capture.Reel, baseline, alternative readout.Render, origin int, w register.Window, probeFrame, probeRow int) ProbeAudition {
	center := probeFrame*reel.Rows + probeRow
	center = max(origin, min(origin+len(baseline.Samples)/2-1, center))
	start := max(origin, center-probeRows)
	end := min(origin+len(baseline.Samples)/2, center+probeRows+1)
	audit := ProbeAudition{Center: center, Span: register.Run{Start: start, End: end}, Status: gauge.StatusSupported}
	readable := map[int]bool{}
	for _, run := range baseline.Coverage {
		if run.Status != register.Readable {
			continue
		}
		for row := max(start, run.Start); row < min(end, run.End); row++ {
			readable[row] = true
		}
	}
	if len(readable) == 0 {
		audit.Status = "no_readable_neighborhood"
		return audit
	}
	for row := range readable {
		audit.Compared++
		offset := (row - origin) * 2
		for lane := 0; lane < 2; lane++ {
			index := offset + lane
			step := int(baseline.Samples[index]) - int(alternative.Samples[index])
			if step != 0 {
				audit.Changed[lane]++
			}
			audit.Peak[lane] = max(audit.Peak[lane], int(math.Abs(float64(step))))
			audit.RMS[lane] += float64(step) * float64(step)
		}
	}
	for lane := range audit.RMS {
		audit.RMS[lane] = math.Sqrt(audit.RMS[lane] / float64(audit.Compared))
	}
	return audit
}
