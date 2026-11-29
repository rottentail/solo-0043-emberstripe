package lightbench

import (
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

const targetBins = 256

// scaleBuckets holds |sample| magnitudes 0..32767. A magnitude of 32767 is
// treated as saturated and kept out of the robust level so one clipped lane
// cannot pin the automatic scale.
const scaleBuckets = 32768

// scalePercentile keeps isolated loud transients from flattening a short view
// while still following the energy of the readable material.
const scalePercentile = 99

type amplitudeBin struct {
	Start    int      `json:"start"`
	End      int      `json:"end"`
	Readable int      `json:"readable"`
	Min      [2]int16 `json:"min"`
	Max      [2]int16 `json:"max"`
	Clipped  [2]bool  `json:"clipped"`
}

type laneScale struct {
	Level   int `json:"level"`
	Clipped int `json:"clipped"`
}

// amplitudeScale describes the automatic, per-window reference level. Only
// readable rows contribute; missing-sheet and outside-capture zero fill are
// counted separately and never define the scale.
type amplitudeScale struct {
	Auto     int          `json:"auto"`
	Readable int          `json:"readable_rows"`
	ZeroFill int          `json:"zero_fill_rows"`
	Lanes    [2]laneScale `json:"lanes"`
}

// summarize walks runs and PCM in the same absolute row space. An unreadable
// interval keeps its full width but contributes no synthetic zero extrema and
// no scale evidence.
func summarize(render readout.Render, origin int) ([]amplitudeBin, amplitudeScale) {
	length := len(render.Samples) / 2
	count := min(length, targetBins)
	bins := make([]amplitudeBin, 0, count)
	var scale amplitudeScale
	histogram := [2][]int{make([]int, scaleBuckets), make([]int, scaleBuckets)}
	held := [2]int{}
	runIndex := 0
	for index := 0; index < count; index++ {
		bin := amplitudeBin{Start: origin + index*length/count, End: origin + (index+1)*length/count}
		for row := bin.Start; row < bin.End; row++ {
			for row >= render.Coverage[runIndex].End {
				runIndex++
			}
			if render.Coverage[runIndex].Status != register.Readable {
				continue
			}
			offset := (row - origin) * 2
			local := row - origin
			bin.Readable++
			scale.Readable++
			for channel := range 2 {
				sample := render.Samples[offset+channel]
				if bin.Readable == 1 {
					bin.Min[channel], bin.Max[channel] = sample, sample
				} else {
					bin.Min[channel] = min(bin.Min[channel], sample)
					bin.Max[channel] = max(bin.Max[channel], sample)
				}
				if clipped(render.ClipMask, channel, local) {
					scale.Lanes[channel].Clipped++
					bin.Clipped[channel] = true
					continue
				}
				histogram[channel][magnitude(sample)]++
				held[channel]++
			}
		}
		bins = append(bins, bin)
	}
	for channel := range 2 {
		scale.Lanes[channel].Level = percentile(histogram[channel], held[channel])
		if scale.Lanes[channel].Level > scale.Auto {
			scale.Auto = scale.Lanes[channel].Level
		}
	}
	if scale.Auto == 0 && scale.Lanes[0].Clipped+scale.Lanes[1].Clipped > 0 {
		// Every readable sample saturated: amplitude is known only as "full
		// scale", so the display falls back to the PCM ceiling.
		scale.Auto = 32767
	}
	scale.ZeroFill = length - scale.Readable
	return bins, scale
}

func clipped(mask [2][]bool, channel, row int) bool {
	return channel < len(mask) && row >= 0 && row < len(mask[channel]) && mask[channel][row]
}

// percentile returns the nearest-rank percentile of a magnitude histogram.
// A lane whose readable rows are all saturated has no usable level and reports
// zero, letting the other lane define the shared automatic scale.
func percentile(histogram []int, count int) int {
	if count == 0 {
		return 0
	}
	target := (count*scalePercentile + 99) / 100
	seen := 0
	for value, bucket := range histogram {
		seen += bucket
		if seen >= target {
			return value
		}
	}
	return len(histogram) - 1
}

func magnitude(sample int16) int {
	if sample < 0 {
		return -int(sample)
	}
	return int(sample)
}
