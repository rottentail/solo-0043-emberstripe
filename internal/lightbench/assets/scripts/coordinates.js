// Window geometry and target-position semantics shared by every probe source.
//
// An applied window is a half-open frame range on the native picture clock.
// All panels and any future input device convert between absolute picture rows
// and (frame, row) targets here, so pointer positions, typed input and device
// events speak the same language.

// windowSpan describes the applied window in absolute picture rows.
export function windowSpan(data) {
  const rows = data.rows_per_frame;
  const { start, end } = data.window;
  return { start, end, rows, first: start * rows, length: (end - start) * rows };
}

// absoluteRow maps a window target to the absolute picture row shown in the
// probe clock. It intentionally does not clamp typed input.
export function absoluteRow(data, frame, row) {
  return frame * data.rows_per_frame + row;
}

// targetAt maps an absolute picture row back to a window target.
export function targetAt(data, absolute) {
  const rows = data.rows_per_frame;
  return { frame: Math.floor(absolute / rows), row: absolute % rows };
}

// sampleOffset locates a target inside the rendered window PCM, with the
// window's first frame as sample zero.
export function sampleOffset(data, frame, row) {
  return (frame - data.window.start) * data.rows_per_frame + row;
}

// rowAtFraction maps a vertical pointer fraction inside one scan strip to a
// frame row. The bottom edge stays on the last row.
export function rowAtFraction(data, fraction) {
  return Math.min(data.rows_per_frame - 1, Math.floor(fraction * data.rows_per_frame));
}

// absoluteAtFraction maps a horizontal pointer fraction across the waveform to
// an absolute picture row. The right edge stays on the last visible row.
export function absoluteAtFraction(data, fraction) {
  const { first, length } = windowSpan(data);
  return first + Math.min(length - 1, Math.floor(fraction * length));
}

// absoluteAtTime maps a playback position in the window WAV to an absolute
// picture row. The window's first frame is time zero.
export function absoluteAtTime(data, seconds) {
  return data.window.start * data.rows_per_frame + Math.round(seconds * data.rate);
}
