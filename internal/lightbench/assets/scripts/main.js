import { windowController } from './session.js';
import { film } from './film.js';
import { scope } from './scope.js';
import { probe } from './probe.js';
import { audition } from './audition.js';
import { comparison } from './comparison.js';
import { handoff } from './handoff.js';
import { energyScale } from './scale.js';

const root = document.querySelector('main[data-reel]');
let waveform, inspector;
const scale = energyScale(root, (level) => {
  waveform?.redraw();
  inspector?.setScale(level);
});
const rail = film(root, select);
waveform = scope(root, select, scale.level);
inspector = probe(root, select);
const audio = audition(root, waveform.playback);
const compare = comparison(root);
const parcel = handoff(root);

function select(frame, row) {
  rail.select(frame, row);
  waveform.select(frame, row);
  audio.select(frame, row);
  inspector.select(frame, row);
}

const session = windowController(root, (data) => {
  scale.setWindow(data);
  for (const panel of [rail, waveform, inspector, audio, compare, parcel]) panel.setWindow(data);
  select(data.window.start, 0);
});
session.start();
