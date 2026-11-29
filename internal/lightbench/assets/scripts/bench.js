import { targetAt, windowSpan } from './coordinates.js';

// The bench owns the applied window and the target position. Displays and
// input sources never hold their own copy: they render or report through this
// one funnel, so a rail click, strip point, typed target or a future device
// all mean the same target on the same window.
//
//   positionPanels  render the current target (image, waveform, playback, probe)
//   windowPanels    render the applied window and calibration (comparison, handoff)
export function bench(positionPanels, windowPanels) {
  let current;
  let target;

  function place(frame, row) {
    if (!current) return;
    target = { frame, row };
    for (const panel of positionPanels) panel.select(frame, row);
  }

  function apply(data) {
    current = data;
    for (const panel of [...positionPanels, ...windowPanels]) panel.setWindow(data);
    place(data.window.start, 0);
  }

  return {
    // place is the single entry point for every probe source.
    place,
    // placeRow accepts a source that speaks absolute picture rows, such as a
    // device tracking the whole scan, and converts once for every display.
    placeRow(absolute) {
      if (!current) return;
      const point = targetAt(current, absolute);
      place(point.frame, point.row);
    },
    apply,
    window: () => current,
    position: () => (target ? { ...target } : undefined),
    span: () => (current ? windowSpan(current) : undefined),
  };
}
