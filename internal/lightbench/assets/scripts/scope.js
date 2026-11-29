import { compactNumber, position, statusName } from './client.js';
import { context, fraction, vertical } from './canvas.js';

const fills = { readable: '#29392f', missing_sheet: '#58352e', outside_capture: '#484741' };

export function scope(root, onPosition, level) {
  const canvas = root.querySelector('#waveform');
  const clock = root.querySelector('#scope-clock');
  const list = root.querySelector('#coverage-list');
  const readout = root.querySelector('#scope-level');
  let data, cursor, playhead;
  const first = () => data.window.start * data.rows_per_frame;
  const length = () => (data.window.end - data.window.start) * data.rows_per_frame;

  function locate(absolute) {
    onPosition(Math.floor(absolute / data.rows_per_frame), absolute % data.rows_per_frame);
  }

  function draw() {
    const { paint, width, height } = context(canvas);
    if (!data || !width || !height) return;
    const x = (absolute) => (absolute - first()) * width / length();
    // The energy scale is shared with the scale panel; zero-fill rows and
    // saturated rows never define it, so a mostly-missing window still shows
    // readable material at a usable height.
    const span = Math.max(1, level ? level() : 0) || 1;
    const laneHeight = height / 2;
    for (const run of data.coverage) {
      paint.fillStyle = fills[run.status];
      paint.fillRect(x(run.picture_row_start), 0, Math.max(0, x(run.picture_row_end) - x(run.picture_row_start)), height);
    }
    for (let frame = data.window.start + 1; frame < data.window.end; frame++) {
      vertical(paint, x(frame * data.rows_per_frame), height, '#858477', true);
    }
    for (let channel = 0; channel < 2; channel++) {
      const top = channel * laneHeight;
      const middle = top + laneHeight / 2;
      const reach = laneHeight * .43;
      paint.fillStyle = '#748276';
      paint.fillRect(0, middle, width, 1);
      paint.save();
      paint.beginPath();
      for (const run of data.coverage) {
        if (run.status === 'readable') {
          paint.rect(x(run.picture_row_start), 0, x(run.picture_row_end) - x(run.picture_row_start), height);
        }
      }
      paint.clip();
      for (const bin of data.envelope) {
        if (!bin.readable) continue;
        const binX = x(bin.start);
        const binWidth = Math.max(1, x(bin.end) - binX);
        // Clamp into the lane so a saturated lane cannot bleed into its
        // neighbour; saturation is shown by colour rather than overflow.
        const low = Math.max(top + 1, middle - bin.max[channel] / span * reach);
        const high = Math.min(top + laneHeight - 1, middle - bin.min[channel] / span * reach);
        paint.fillStyle = bin.clipped[channel]
          ? (channel === 0 ? '#f0695c' : '#e8a08e')
          : (channel === 0 ? '#efa66e' : '#a7ccaa');
        paint.fillRect(binX, low, binWidth, Math.max(1, high - low));
      }
      paint.restore();
      // Reference level marker: where full scale sits under the current
      // scale. Readable material above it (saturation) still draws red.
      paint.fillStyle = '#5f6b62';
      paint.fillRect(0, middle - reach, width, 1);
      paint.font = '10px ui-monospace, monospace';
      paint.fillStyle = '#a7a99c';
      paint.fillText(`${channel === 0 ? '左' : '右'} ±${compactNumber(span)}`, 4, channel ? height - 3 : 12);
    }
    if (cursor !== undefined) vertical(paint, Math.max(1, x(cursor + .5)), height, '#f6a069');
    if (playhead !== undefined) vertical(paint, x(playhead), height, '#fbf5e6', true);
  }

  canvas.addEventListener('click', (event) => {
    if (data) locate(first() + Math.min(length() - 1, Math.floor(fraction(event, canvas) * length())));
  });
  new ResizeObserver(draw).observe(canvas);

  return {
    setWindow(windowData) {
      data = windowData;
      cursor = playhead = undefined;
      clock.textContent = `${compactNumber(length())} 个采样位置 · ${compactNumber(length() * 1000 / data.rate)} 毫秒`;
      const clipped = data.scale.lanes.reduce((total, lane) => total + lane.clipped, 0);
      readout.textContent = clipped
        ? `可读 ${compactNumber(data.scale.readable_rows)} 行 · 补零 ${compactNumber(data.scale.zero_fill_rows)} 行不计刻度 · 削顶 ${compactNumber(clipped)} 行`
        : `可读 ${compactNumber(data.scale.readable_rows)} 行 · 补零 ${compactNumber(data.scale.zero_fill_rows)} 行不计刻度`;
      const runs = data.coverage.map((run) => {
        const button = document.createElement('button');
        button.type = 'button';
        button.textContent = `${statusName[run.status]} · ${position(run.picture_row_start, data.rows_per_frame)}起 · ${run.picture_row_end - run.picture_row_start} 行`;
        button.addEventListener('click', () => locate(run.picture_row_start));
        return button;
      });
      list.replaceChildren(...runs);
      draw();
    },
    select(frame, row) { cursor = frame * data.rows_per_frame + row; draw(); },
    playback(absolute) { playhead = absolute; draw(); },
    redraw: draw,
  };
}
