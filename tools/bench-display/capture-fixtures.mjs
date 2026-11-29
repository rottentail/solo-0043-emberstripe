// Captures workbench-shaped responses from a running station so the headless
// display transcript can be replayed without a server. Fixtures contain the
// same data the browser receives from /lightbench/{reel}/window and the
// capture endpoints the panels call.
//
//   node tools/bench-display/capture-fixtures.mjs http://127.0.0.1:7431 > fixture.json

const server = process.argv[2] ?? 'http://127.0.0.1:7431';

const reels = {
  'cinder-a': {
    params: { start: '1', end: '4', profile: 'bench' },
    railFrame: 2,
    stripFraction: 0.9,
    coverageIndex: 1,
    field: { frame: 1, row: 1769 },
    waveFraction: 0.6,
    order: [{ frame: 1, row: 0 }, { frame: 1, row: 1769 }],
    next: { start: '3', end: '6', profile: 'bench' },
  },
  'vireo-b': {
    params: { start: '2', end: '5', profile: 'bench' },
    railFrame: 3,
    stripFraction: 0.9,
    coverageIndex: 1,
    field: { frame: 3, row: 0 },
    extraField: { frame: 4, row: 0 },
    waveFraction: 0.6,
    order: [{ frame: 2, row: 0 }, { frame: 3, row: 0 }],
    next: { start: '0', end: '3', profile: 'bench' },
  },
};

async function json(path) {
  const response = await fetch(server + path, { method: 'GET' });
  if (!response.ok) throw new Error(`${path} -> ${response.status}`);
  return response.json();
}

async function windowAt(reel, params) {
  const query = new URLSearchParams(params);
  return json(`/lightbench/${reel}/window?${query}`);
}

function locate(window, absolute) {
  const rows = window.rows_per_frame;
  return { frame: Math.floor(absolute / rows), row: absolute % rows };
}

function stripTarget(window, frame, fraction) {
  const rows = window.rows_per_frame;
  return { frame, row: Math.min(rows - 1, Math.floor(fraction * rows)) };
}

function waveTarget(window, fraction) {
  const rows = window.rows_per_frame;
  const first = window.window.start * rows;
  const span = (window.window.end - window.window.start) * rows;
  return locate(window, Math.min(window.window.end * rows - 1, first + Math.floor(fraction * span)));
}

// The first readable sound row inside a frame whose picture page is missing.
function openTarget(window) {
  const rows = window.rows_per_frame;
  for (const entry of window.frames) {
    if (entry.depth !== 0 || entry.readable === 0) continue;
    const first = entry.frame * rows;
    for (const run of window.coverage) {
      if (run.status !== 'readable') continue;
      const start = Math.max(run.picture_row_start, first);
      const end = Math.min(run.picture_row_end, first + rows);
      if (start < end) return locate(window, start);
    }
  }
  throw new Error('no frame with a missing picture page and readable sound');
}

  const output = { reels: {} };
for (const [reel, config] of Object.entries(reels)) {
  const window = await windowAt(reel, config.params);
  const nextWindow = await windowAt(reel, config.next);
  const rows = window.rows_per_frame;
  config.open = openTarget(window);

  const targets = new Map();
  const remember = (target) => { if (target) targets.set(`${target.frame}:${target.row}`, target); };
  remember(locate(window, window.window.start * rows));
  remember({ frame: config.railFrame, row: 0 });
  remember(stripTarget(window, config.railFrame, config.stripFraction));
  const run = window.coverage[config.coverageIndex];
  remember(locate(window, run.picture_row_start));
  remember(config.field);
  if (config.extraField) remember(config.extraField);
  remember(waveTarget(window, config.waveFraction));
  remember(config.open);
  for (const probe of config.order) remember(probe);
  // The first row of a re-applied window needs its own trace too.
  remember(locate(nextWindow, nextWindow.window.start * nextWindow.rows_per_frame));

  const profile = window.profile.profile;
  const traces = {};
  for (const target of targets.values()) {
    traces[`${target.frame}:${target.row}`] =
      await json(`/captures/${reel}/trace?frame=${target.frame}&row=${target.row}&profile=${profile}`);
  }

  const against = window.profile.profile === 'bench' ? 'soft' : 'bench';
  const params = new URLSearchParams(config.params);
  const comparison = await json(`/captures/${reel}/compare?${params}&against=${against}`);
  const receiptResponse = await fetch(server + `/captures/${reel}/release?${params}`, { method: 'POST' });
  if (!receiptResponse.ok) throw new Error(`release ${reel} -> ${receiptResponse.status}`);
  const receipt = await receiptResponse.json();

  output.reels[reel] = {
    reel,
    params: config.params,
    interactions: config,
    window,
    nextWindow,
    traces,
    comparison,
    against,
    receipt,
  };
}

process.stdout.write(JSON.stringify(output, null, 2));
