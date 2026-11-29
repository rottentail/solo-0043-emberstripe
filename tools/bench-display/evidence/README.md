# Display baseline evidence

These goldens record what the workbench panels showed **before** the
window/target-position refactor, so the refactor can be checked against it.

## What is here

- `fixtures.json` — responses captured from the production station for both
  sample reels (`cinder-a`, `vireo-b`): the applied window readout, a set of
  `/captures/{reel}/trace` results, one compare result and one release receipt.
  It contains no environment-specific data; every response is public HTTPS
  output of the local station.
- `golden/baseline.json`, `order.json`, `open.json`, `window.json` — headless
  transcripts produced by `tools/bench-display/transcript.mjs` from the
  pre-refactor panel modules at revision `47e6b8e` (the `legacy` mode).

## Scenarios

| File | What it pins |
| --- | --- |
| `baseline` | rail click, coverage run click, strip click, typed target, waveform click, audition load/seek, compare, release |
| `order` | two probes in flight, the **second answered first** and the stale one answered last |
| `open` | a frame with **no picture page but readable, offset sound** |
| `window` | an invalid window request **keeps the previous applied window**, then a valid one applies |

## Reproduce

```sh
node tools/bench-display/check-coordinates.mjs
node tools/bench-display/verify-display.mjs
```

`verify-display.mjs` replays `fixtures.json` through the current panel modules
and compares each snapshot and the placement sequence with the goldens. To
regenerate a golden deliberately, check out the baseline revision's scripts
into a directory and run:

```sh
mkdir -p /tmp/legacy && git archive 47e6b8e internal/lightbench/assets/scripts | tar -x -C /tmp/legacy
node tools/bench-display/transcript.mjs /tmp/legacy/internal/lightbench/assets/scripts \
  tools/bench-display/evidence/fixtures.json <scenario> legacy \
  > tools/bench-display/evidence/golden/<scenario>.json
```

To capture a fresh `fixtures.json` from a running station:

```sh
go run ./cmd/samples -out var/scans
go run ./cmd/emberstripe -addr 127.0.0.1:7431 -scans var/scans -parcels var/parcels &
node tools/bench-display/capture-fixtures.mjs http://127.0.0.1:7431 \
  > tools/bench-display/evidence/fixtures.json
```
