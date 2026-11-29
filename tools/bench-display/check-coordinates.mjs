// Coordinate semantics shared by every probe source. This check pins the
// window conversions independently of the DOM so both the workbench and a
// future input device can rely on them.
//
//   node tools/bench-display/check-coordinates.mjs

import assert from 'node:assert/strict';
import {
  absoluteAtFraction,
  absoluteAtTime,
  absoluteRow,
  rowAtFraction,
  sampleOffset,
  targetAt,
  windowSpan,
} from '../../internal/lightbench/assets/scripts/coordinates.js';

const window = {
  reel: 'cinder-a',
  window: { start: 1, end: 4 },
  rows_per_frame: 2000,
  rate: 48000,
};

assert.deepEqual(windowSpan(window), { start: 1, end: 4, rows: 2000, first: 2000, length: 6000 });
assert.equal(absoluteRow(window, 3, 1999), 7999);
assert.deepEqual(targetAt(window, 2000), { frame: 1, row: 0 });
assert.deepEqual(targetAt(window, 7999), { frame: 3, row: 1999 });
assert.equal(sampleOffset(window, 1, 0), 0);
assert.equal(sampleOffset(window, 3, 1999), 5999);
assert.equal(rowAtFraction(window, 0), 0);
assert.equal(rowAtFraction(window, 0.5), 1000);
assert.equal(rowAtFraction(window, 1), 1999);
assert.equal(absoluteAtFraction(window, 0), 2000);
assert.equal(absoluteAtFraction(window, 0.5), 5000);
assert.equal(absoluteAtFraction(window, 1), 7999);
assert.equal(absoluteAtTime(window, 0), 2000);
assert.equal(absoluteAtTime(window, 0.25), 14000);

// The negative-lead reel starts the window at frame 0.
const leading = { window: { start: 0, end: 3 }, rows_per_frame: 1920, rate: 48000 };
assert.equal(rowAtFraction(leading, 1), 1919);
assert.equal(absoluteAtFraction(leading, 1), 5759);
assert.deepEqual(targetAt(leading, 0), { frame: 0, row: 0 });

console.log(JSON.stringify({ coordinates: 'ok', cases: 16 }));
