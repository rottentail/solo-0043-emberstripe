import { compactNumber, position, statusName } from './client.js';
import { context, fraction, vertical } from './canvas.js';

const fills = { readable: '#29392f', missing_sheet: '#58352e', outside_capture: '#484741' };
const activeLane = Object.freeze({ left: 0, right: 1 });

export function scope(root, onPosition) {
  const canvas = root.querySelector('#waveform');
  const clock = root.querySelector('#scope-clock');
  const list = root.querySelector('#coverage-list');
  const laneLabels = [...root.querySelectorAll('.lane-labels [data-lane]')];
  let data, cursor, playhead, route = 'stereo';
  const first = () => data.window.start * data.rows_per_frame;
  const length = () => (data.window.end - data.window.start) * data.rows_per_frame;

  function locate(absolute) {
    onPosition(Math.floor(absolute / data.rows_per_frame), absolute % data.rows_per_frame);
  }

  function draw() {
    const { paint, width, height } = context(canvas);
    if (!data || !width || !height) return;
    const x = (absolute) => (absolute - first()) * width / length();
    for (const run of data.coverage) {
      paint.fillStyle = fills[run.status];
      paint.fillRect(x(run.picture_row_start), 0, x(run.picture_row_end) - x(run.picture_row_start), height);
    }
    for (let frame = data.window.start + 1; frame < data.window.end; frame++) {
      vertical(paint, x(frame * data.rows_per_frame), height, '#858477', true);
    }
    for (let channel = 0; channel < 2; channel++) {
      const middle = (channel * .5 + .25) * height;
      paint.globalAlpha = route === 'stereo' || activeLane[route] === channel ? 1 : .22;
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
        const y = middle - bin.max[channel] / 32767 * height * .215;
        const extent = (bin.max[channel] - bin.min[channel]) / 32767 * height * .215;
        paint.fillStyle = channel === 0 ? '#efa66e' : '#a7ccaa';
        paint.fillRect(binX, y, Math.max(1, x(bin.end) - binX), Math.max(1, extent));
      }
      paint.restore();
      paint.globalAlpha = 1;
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
      const runs = data.coverage.map((run) => {
        const button = document.createElement('button');
        button.type = 'button';
        button.textContent = `${statusName[run.status]} · ${position(run.picture_row_start, data.rows_per_frame)}起 · ${run.picture_row_end - run.picture_row_start} 行`;
        button.addEventListener('click', () => locate(run.picture_row_start));
        return button;
      });
      list.replaceChildren(...runs);
      syncLabels();
      draw();
    },
    select(frame, row) { cursor = frame * data.rows_per_frame + row; draw(); },
    playback(absolute) { playhead = absolute; draw(); },
    route(next) {
      route = next;
      syncLabels();
      draw();
    },
  };

  function syncLabels() {
    const solo = activeLane[route];
    laneLabels.forEach((label, channel) => {
      const active = route === 'stereo' || solo === channel;
      label.classList.toggle('lane-active', active);
      label.classList.toggle('lane-muted', !active);
      label.textContent = channel === 0 ? '左' : '右';
      if (route !== 'stereo') label.append(`槽${solo === channel ? '·在听' : ''}`);
    });
  }
}
