import { bench } from './bench.js';
import { windowController } from './session.js';
import { film } from './film.js';
import { scope } from './scope.js';
import { probe } from './probe.js';
import { audition } from './audition.js';
import { comparison } from './comparison.js';
import { handoff } from './handoff.js';

const root = document.querySelector('main[data-reel]');

// Displays render the applied window. They report targets through the bench,
// which is the only path from a probe source to the shared position. A new
// input device joins by reporting into workspace.place with the same target.
const place = (frame, row) => workspace.place(frame, row);

const rail = film(root, place);
const waveform = scope(root, place);
const inspector = probe(root, place);
const audio = audition(root, waveform.playback);
const compare = comparison(root);
const parcel = handoff(root);

const workspace = bench(
  [rail, waveform, audio, inspector],
  [compare, parcel],
);

const session = windowController(root, workspace.apply);
session.start();
