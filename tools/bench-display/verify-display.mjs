// Replay the committed workbench fixtures through the current panel modules
// and compare the transcript with the golden (pre-refactor) transcript.
//
//   node tools/bench-display/verify-display.mjs
//
// The golden transcripts in evidence/golden were produced from the pre-refactor
// modules; any change in visible panel state fails the check. To author a new
// golden deliberately, run transcript.mjs against a legacy scripts directory.

import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '../..');
const scripts = path.join(root, 'internal/lightbench/assets/scripts');
const fixtures = path.join(here, 'evidence/fixtures.json');
const scenarios = ['baseline', 'order', 'open', 'window'];

const normalize = (value) => {
  const { mode: _mode, ...rest } = value;
  return rest;
};

let failed = 0;
for (const scenario of scenarios) {
  const actual = normalize(JSON.parse(execFileSync(
    process.execPath,
    [path.join(here, 'transcript.mjs'), scripts, fixtures, scenario, 'bench'],
    { encoding: 'utf8' },
  )));
  const golden = normalize(JSON.parse(readFileSync(path.join(here, 'evidence/golden', `${scenario}.json`), 'utf8')));
  if (JSON.stringify(actual) === JSON.stringify(golden)) {
    console.log(JSON.stringify({ scenario, result: 'identical', snapshots: actual.runs.reduce((n, run) => n + run.record.length, 0) }));
    continue;
  }
  failed += 1;
  console.error(JSON.stringify({ scenario, result: 'differs' }));
  for (const [index, run] of actual.runs.entries()) {
    const expectedRun = golden.runs[index];
    for (const [step, snapshot] of run.record.entries()) {
      const expected = expectedRun?.record[step];
      if (JSON.stringify(snapshot) === JSON.stringify(expected)) continue;
      for (const key of Object.keys(snapshot)) {
        if (JSON.stringify(snapshot[key]) === JSON.stringify(expected?.[key])) continue;
        console.error(`  ${run.reel} / ${snapshot.label} / ${key}`);
        console.error(`    golden: ${JSON.stringify(expected?.[key])}`);
        console.error(`    actual: ${JSON.stringify(snapshot[key])}`);
      }
    }
  }
}
process.exitCode = failed === 0 ? 0 : 1;
