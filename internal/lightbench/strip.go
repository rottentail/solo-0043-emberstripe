package lightbench

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strconv"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
)

// strip projects a scan horizontally so the browser can map pointer position
// to picture rows. Each output column averages only its own source interval.
func (b *bench) strip(w http.ResponseWriter, r *http.Request) {
	reel, ok := b.reel(w, r)
	if !ok {
		return
	}
	frame, err := strconv.Atoi(r.URL.Query().Get("frame"))
	if err != nil {
		problem(w, http.StatusBadRequest, "画格超出扫描卷范围。")
		return
	}
	plate, err := reel.Plate(frame, reel.Picture, capture.Span{X0: 0, X1: reel.Rows})
	if err != nil {
		problem(w, http.StatusBadRequest, "画格超出扫描卷范围。")
		return
	}
	if !plate.Present {
		problem(w, http.StatusNotFound, "此画格没有扫描页。")
		return
	}
	etag := fmt.Sprintf(`"%s-%s-strip-v1"`, reel.Digest, plate.Sheet.Digest)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	strip := project(plate, min(plate.Rows.Width(), 768), min(plate.Columns.Width(), 144))
	var data bytes.Buffer
	if err := png.Encode(&data, strip); err != nil {
		problem(w, http.StatusInternalServerError, "暂时无法绘制画格。")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(data.Len()))
	_, _ = w.Write(data.Bytes())
}

// project folds each output column's source row run into one 8-bit sample.
// Every intensity is read straight from the registered page; no full
// resolution copy of the picture is allocated.
func project(plate capture.Plate, width, height int) *image.Gray {
	strip := image.NewGray(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		run := plate.RowRun(x, width)
		for y := 0; y < height; y++ {
			column := plate.Column(y, height)
			var sum uint64
			for row := run.X0; row < run.X1; row++ {
				sum += uint64(plate.Gray(column, row))
			}
			strip.Pix[y*strip.Stride+x] = uint8(sum / uint64(run.Width()) / 257)
		}
	}
	return strip
}
