package capture

import "errors"

// Plate is a cropped read view of one frame's picture page. It references the
// registered sheet without copying pixels, so every rendering pass samples
// the same page bytes. A frame without a registered page still yields a
// Plate carrying the requested geometry: Present is false, and readers can
// lay out placeholders and synchronized sound around the gap.
type Plate struct {
	Sheet   Sheet
	Present bool
	Columns Span
	Rows    Span
}

// Plate resolves the scan page registered for frame and crops it to columns
// and rows, both in sheet coordinates. Columns must lie inside the reel's
// picture span and rows inside the frame height.
func (r *Reel) Plate(frame int, columns, rows Span) (Plate, error) {
	if frame < 0 || frame >= r.Frames {
		return Plate{}, errors.New("picture frame outside capture")
	}
	if columns.X0 < r.Picture.X0 || columns.X1 > r.Picture.X1 || columns.X1 <= columns.X0 {
		return Plate{}, errors.New("columns outside picture span")
	}
	if !rows.inside(r.Rows) {
		return Plate{}, errors.New("rows outside picture frame")
	}
	sheet, present := r.Sheets[frame]
	return Plate{Sheet: sheet, Present: present, Columns: columns, Rows: rows}, nil
}

// Column maps the i-th of n output slots to its source sheet column. n must
// be positive.
func (p Plate) Column(i, n int) int {
	return p.Columns.X0 + i*p.Columns.Width()/n
}

// RowRun maps the i-th of n output slots to its half-open source row run.
// n must be positive.
func (p Plate) RowRun(i, n int) Span {
	return Span{
		X0: p.Rows.X0 + i*p.Rows.Width()/n,
		X1: p.Rows.X0 + (i+1)*p.Rows.Width()/n,
	}
}

// Gray reads the scanner-native intensity at sheet coordinates. Call it only
// when Present; a missing plate has no page to read.
func (p Plate) Gray(column, row int) uint16 {
	return p.Sheet.Gray(column, row)
}
