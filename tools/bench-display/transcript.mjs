// Headless transcript of the workbench display panels.
//
// The production sandbox maps absolute row addresses to panel-local display
// values; the panels render whatever they are handed. This driver mounts the
// real panel modules in a minimal DOM, feeds them the same station responses
// the browser receives, runs a fixed interaction script and prints a
// deterministic transcript of visible panel state after each step.
//
//   node tools/bench-display/transcript.mjs <scripts-dir> <fixtures.json> [scenario] [mode]
//
// <scripts-dir> holds the panel modules to load. mode is "bench" (default: the
// refactored entry point, where all displays share the bench funnel) or
// "legacy" (the pre-refactor wiring, where main.js distributed each position
// to every panel itself). Both modes print the same shape, so a legacy and a
// refactored tree can be diffed line for line.
//
// Scenarios: baseline (default), order (out-of-order probe responses), open
// (sound readable while the picture page is missing), window (invalid window
// keeps the previous applied window, then a valid replacement applies).

import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import path from 'node:path';
import { resolve } from 'node:path';
import {
  Document, Select, element, form, readings, installGlobals,
} from './dom.mjs';

const scripts = resolve(process.argv[2]);
const fixtures = JSON.parse(readFileSync(process.argv[3], 'utf8'));
const scenario = process.argv[4] ?? 'baseline';
const mode = process.argv[5] ?? 'bench';
if (!['bench', 'legacy'].includes(mode)) throw new Error(`unknown mode ${mode}`);

const record = [];
const pick = (id) => document.getElementById(id)?.textContent ?? '';
const values = (id, keys) => keys.map((key) => document.getElementById(id)?.querySelector(`[data-value="${key}"]`)?.textContent ?? '');

function snapshot(label, extra = {}) {
  record.push({
    label,
    window: pick('window-status'),
    probeBadge: pick('probe-badge'),
    probe: values('probe-values', ['position', 'source', 'gray', 'sample', 'clipped']).join(' | '),
    probeFrame: document.getElementById('probe-form')?.elements?.frame?.value ?? '',
    probeRow: document.getElementById('probe-form')?.elements?.row?.value ?? '',
    summary: pick('frame-summary'),
    strip: pick('strip-status'),
    picture: document.getElementById('scan-picture')?.getAttribute('src') ?? '',
    pictureHidden: document.getElementById('scan-picture')?.hidden ?? null,
    activeProfile: pick('active-profile'),
    readings: values('calibration-readings', ['left', 'right']).join(' | '),
    scopeClock: pick('scope-clock'),
    coverage: (document.getElementById('coverage-list')?.children ?? []).map((node) => node.textContent),
    auditionButtonDisabled: document.getElementById('audition-button')?.disabled ?? null,
    auditionStatus: pick('audition-status'),
    auditionHidden: document.getElementById('audition-media')?.hidden ?? null,
    handoff: pick('handoff-scope'),
    releaseDisabled: document.getElementById('release-button')?.disabled ?? null,
    verifyHidden: document.getElementById('verify-button')?.hidden ?? null,
    downloadHref: document.getElementById('parcel-download')?.getAttribute('href') ?? '',
    parcelStatus: pick('parcel-status'),
    compare: pick('compare-result'),
    rail: (document.getElementById('film-rail')?.children ?? []).map((node) => ({
      text: node.textContent.slice(0, 6),
      note: node.children[0]?.textContent ?? '',
      gap: node.hasAttribute('data-gap'),
      pressed: node.getAttribute('aria-pressed'),
    })),
    ...extra,
  });
}

async function flush() {
  for (let index = 0; index < 16; index += 1) await new Promise((done) => setImmediate(done));
  await new Promise((done) => setTimeout(done, 0));
}

async function mount(fixture) {
  const hold = new Map();
  const queues = new Map();
  const serve = (url, body, status = 200) => {
    hold.set(url, () => ({ ok: status < 400, status, json: async () => body }));
  };
  const serveDeferred = (url, body, status = 200) => {
    const entry = { body, status, resolve: null };
    entry.promise = new Promise((done) => { entry.resolve = done; });
    if (!queues.has(url)) queues.set(url, []);
    queues.get(url).push(entry);
    return entry;
  };
  const fetchImpl = (url) => {
    const entry = (queues.get(url) ?? []).shift();
    if (!entry) {
      const prepared = hold.get(url);
      if (prepared) return Promise.resolve(prepared());
      return Promise.resolve({ ok: false, status: 500, json: async () => ({ error: 'unexpected' }) });
    }
    const response = () => ({ ok: entry.status < 400, status: entry.status, json: async () => entry.body });
    return entry.promise ? entry.promise.then(response) : Promise.resolve(response());
  };

  const doc = new Document();
  installGlobals(doc, fetchImpl);
  const main = element(doc, 'main', '');
  main.dataset.reel = fixture.reel;
  doc.main = main;

  const windowForm = form(doc, 'window-form', {
    start: element(doc, 'input', ''),
    end: element(doc, 'input', ''),
    profile: new Select(doc, [{ value: 'bench' }, { value: 'soft' }, { value: 'flat', disabled: true }], 'bench'),
  }, '应用区间');
  const windowStatus = element(doc, 'p', 'window-status');
  const rail = element(doc, 'div', 'film-rail');
  const summary = element(doc, 'span', 'frame-summary');
  const picture = element(doc, 'img', 'scan-picture', { hidden: true });
  const stripStatus = element(doc, 'p', 'strip-status');
  const marker = element(doc, 'canvas', 'strip-marker');
  const waveform = element(doc, 'canvas', 'waveform');
  const scopeClock = element(doc, 'span', 'scope-clock');
  const coverageList = element(doc, 'div', 'coverage-list');
  const auditionButton = element(doc, 'button', 'audition-button', { disabled: true });
  const auditionMedia = element(doc, 'audio', 'audition-media', { hidden: true });
  const auditionStatus = element(doc, 'span', 'audition-status');
  const probeForm = form(doc, 'probe-form', {
    frame: element(doc, 'input', ''),
    row: element(doc, 'input', ''),
  }, '定位');
  const probeBadge = element(doc, 'span', 'probe-badge');
  const probeValues = readings(doc, 'probe-values', ['position', 'source', 'gray', 'sample', 'clipped']);
  const activeProfile = element(doc, 'span', 'active-profile');
  const calibration = readings(doc, 'calibration-readings', ['left', 'right']);
  const compareForm = form(doc, 'compare-form', {
    against: new Select(doc, [{ value: 'bench' }, { value: 'soft' }], 'bench'),
  }, '比较');
  const compareResult = element(doc, 'output', 'compare-result');
  const handoffScope = element(doc, 'p', 'handoff-scope');
  const releaseButton = element(doc, 'button', 'release-button', { disabled: true });
  const verifyButton = element(doc, 'button', 'verify-button', { hidden: true });
  const download = element(doc, 'a', 'parcel-download', { hidden: true });
  const parcelStatus = element(doc, 'p', 'parcel-status');

  main.append(windowForm, windowStatus, rail, summary, picture, stripStatus, marker,
    waveform, scopeClock, coverageList, auditionButton, auditionMedia, auditionStatus,
    probeForm, probeBadge, probeValues, activeProfile, calibration, compareForm,
    compareResult, handoffScope, releaseButton, verifyButton, download, parcelStatus);

  const url = (name) => pathToFileURL(path.join(scripts, name)).href;
  const names = ['session', 'film', 'scope', 'probe', 'audition', 'comparison', 'handoff'];
  if (mode === 'bench') names.push('bench');
  const modules = {};
  for (const name of names) modules[name] = await import(url(`${name}.js`));

  // Every placement the rail renders is recorded once, so the transcript's
  // selected sequence is comparable across wiring styles.
  const selected = [];
  const railPanel = modules.film.film(main, (frame, row) => route(frame, row));
  const renderRail = railPanel.select;
  railPanel.select = (frame, row) => { selected.push([frame, row]); renderRail(frame, row); };

  const waveformPanel = modules.scope.scope(main, (frame, row) => route(frame, row));
  const probePanel = modules.probe.probe(main, (frame, row) => route(frame, row));
  const audioPanel = modules.audition.audition(main, waveformPanel.playback);
  const comparePanel = modules.comparison.comparison(main);
  const parcelPanel = modules.handoff.handoff(main);

  let route;
  let session;
  if (mode === 'legacy') {
    // The pre-refactor entry point distributed each target by hand.
    route = (frame, row) => {
      railPanel.select(frame, row);
      waveformPanel.select(frame, row);
      audioPanel.select(frame, row);
      probePanel.select(frame, row);
    };
    session = modules.session.windowController(main, (data) => {
      for (const panel of [railPanel, waveformPanel, probePanel, audioPanel, comparePanel, parcelPanel]) panel.setWindow(data);
      route(data.window.start, 0);
    });
  } else {
    // The refactored entry point reports into one funnel. The bench calls the
    // wrapped rail.select below, which is also where each placement is logged.
    const workspace = modules.bench.bench(
      [railPanel, waveformPanel, audioPanel, probePanel],
      [comparePanel, parcelPanel],
    );
    route = workspace.place;
    session = modules.session.windowController(main, workspace.apply);
  }

  const enterWindow = (params) => {
    windowForm.elements.start.value = String(params.start);
    windowForm.elements.end.value = String(params.end);
    windowForm.elements.profile.value = params.profile;
  };
  const windowURL = (params) => `/lightbench/${fixture.reel}/window?${new URLSearchParams(params)}`;

  return {
    doc, serve, serveDeferred, rail, summary, picture, stripStatus, marker, waveform,
    scopeClock, coverageList, auditionButton, auditionMedia, auditionStatus, probeForm,
    probeBadge, probeValues, activeProfile, calibration, compareForm, compareResult,
    handoffScope, releaseButton, verifyButton, download, parcelStatus, windowStatus,
    windowForm, selected, session, enterWindow, windowURL,
    clickRail(frame) {
      const label = `第 ${String(frame).padStart(2, '0')} 格`;
      const node = rail.children.find((button) => button.textContent.startsWith(label));
      if (!node) throw new Error(`no rail button for frame ${frame}`);
      node.dispatch('click');
    },
    clickCoverage(index) { coverageList.children[index].dispatch('click'); },
    clickStrip(fraction) { marker.dispatch('click', { clientX: fraction * marker.getBoundingClientRect().width }); },
    clickWave(fraction) { waveform.dispatch('click', { clientX: fraction * waveform.getBoundingClientRect().width }); },
    submitProbe(frame, row) {
      probeForm.elements.frame.value = String(frame);
      probeForm.elements.row.value = String(row);
      probeForm.dispatch('submit');
    },
  };
}

function serveFixture(page, fixture) {
  page.serve(page.windowURL(fixture.params), fixture.window);
  for (const [key, trace] of Object.entries(fixture.traces)) {
    const [frame, row] = key.split(':');
    page.serve(`/captures/${fixture.reel}/trace?frame=${frame}&row=${row}&profile=${fixture.window.profile.profile}`, trace);
  }
  page.serve(`/captures/${fixture.reel}/compare?start=${fixture.params.start}&end=${fixture.params.end}&profile=${fixture.window.profile.profile}&against=${fixture.against}`, fixture.comparison);
  page.serve(`/captures/${fixture.reel}/release?start=${fixture.params.start}&end=${fixture.params.end}&profile=${fixture.window.profile.profile}`, fixture.receipt, 201);
}

const runs = [];
for (const fixture of Object.values(fixtures.reels)) {
  const page = await mount(fixture);
  const interaction = fixture.interactions;
  const profile = fixture.window.profile.profile;
  const traceURL = (frame, row) => `/captures/${fixture.reel}/trace?frame=${frame}&row=${row}&profile=${profile}`;

  serveFixture(page, fixture);
  page.enterWindow(fixture.params);
  page.session.start();
  await flush();
  if (page.rail.children.length === 0) {
    throw new Error(`${fixture.reel}: initial window did not render the rail: ${pick('window-status')}`);
  }
  snapshot(`${fixture.reel} initial`);

  page.clickRail(interaction.railFrame);
  await flush();
  snapshot(`${fixture.reel} rail frame ${interaction.railFrame}`);

  page.clickCoverage(interaction.coverageIndex);
  await flush();
  snapshot(`${fixture.reel} coverage ${interaction.coverageIndex}`);

  page.clickStrip(interaction.stripFraction);
  await flush();
  snapshot(`${fixture.reel} strip ${interaction.stripFraction}`);

  page.submitProbe(interaction.field.frame, interaction.field.row);
  await flush();
  snapshot(`${fixture.reel} probe field ${interaction.field.frame}/${interaction.field.row}`);

  if (interaction.extraField) {
    page.submitProbe(interaction.extraField.frame, interaction.extraField.row);
    await flush();
    snapshot(`${fixture.reel} probe field ${interaction.extraField.frame}/${interaction.extraField.row}`);
  }

  page.clickWave(interaction.waveFraction);
  await flush();
  snapshot(`${fixture.reel} wave ${interaction.waveFraction}`);

  page.auditionButton.dispatch('click');
  await flush();
  page.auditionMedia.readyState = 1;
  page.auditionMedia.dispatch('loadedmetadata');
  snapshot(`${fixture.reel} audition loaded`, {
    mediaSrc: page.auditionMedia.getAttribute('src'),
    currentTime: page.auditionMedia.currentTime,
  });
  page.auditionMedia.currentTime = 0.25;
  page.auditionMedia.dispatch('timeupdate');
  await flush();
  snapshot(`${fixture.reel} audition timeupdate`, { currentTime: page.auditionMedia.currentTime });

  page.compareForm.dispatch('submit');
  await flush();
  snapshot(`${fixture.reel} compare`);

  page.releaseButton.dispatch('click');
  await flush();
  snapshot(`${fixture.reel} release`);

  if (scenario === 'order') {
    // Two probes are in flight at once; the server answers the second first.
    // The later selection must win and the stale answer must not paint over it.
    const [first, second] = interaction.order;
    const pendingFirst = page.serveDeferred(traceURL(first.frame, first.row), fixture.traces[`${first.frame}:${first.row}`]);
    const pendingSecond = page.serveDeferred(traceURL(second.frame, second.row), fixture.traces[`${second.frame}:${second.row}`]);
    page.submitProbe(first.frame, first.row);
    await flush();
    page.submitProbe(second.frame, second.row);
    await flush();
    pendingSecond.resolve();
    await flush();
    snapshot(`${fixture.reel} order: second answered first`);
    pendingFirst.resolve();
    await flush();
    snapshot(`${fixture.reel} order: stale answered last`);
  }

  if (scenario === 'open') {
    // The picture page is missing but the offset sound is readable.
    const { frame, row } = interaction.open;
    page.submitProbe(frame, row);
    await flush();
    snapshot(`${fixture.reel} open: sound without picture`, { pictureFrame: frame, targetRow: row });
  }

  if (scenario === 'window') {
    // Re-applying an invalid window keeps the previous applied window.
    const bad = { start: interaction.next.start, end: interaction.next.start, profile };
    page.enterWindow(bad);
    page.serve(page.windowURL(bad), { error: '请填写卷内的起止画格，每窗最多 48 格。' }, 400);
    page.windowForm.dispatch('submit');
    await flush();
    snapshot(`${fixture.reel} invalid window kept`);

    // A valid replacement applies and resets the probe to its first row.
    page.enterWindow(interaction.next);
    page.serve(page.windowURL(interaction.next), fixture.nextWindow);
    page.windowForm.dispatch('submit');
    await flush();
    snapshot(`${fixture.reel} next window applied`);
  }

  runs.push({ reel: fixture.reel, scenario, record: record.splice(0), selected: page.selected, errors: page.doc.errors });
}

process.stdout.write(JSON.stringify({ scenario, mode, runs }, null, 2));
