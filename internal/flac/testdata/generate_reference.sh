#!/bin/sh
# Regenerate the FLAC reference fixture with the independent Python decoder
# shipped for the walkthrough. Run from the repository root.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go run ./cmd/samples -out "$tmp/scans"
go run ./internal/flac/testdata/emit -scans "$tmp/scans" -out internal/flac/testdata/cinder-window.flac
python3 - "$root/internal/flac/testdata/cinder-window.flac" <<'PY'
import hashlib, sys, json
sys.path.insert(0, 'examples')
import flac_decode
path = sys.argv[1]
data = open(path, 'rb').read()
decoded = flac_decode.decode(data)
print(json.dumps({'bytes': len(data), 'frames': decoded['frames'],
                  'sha256': hashlib.sha256(data).hexdigest(),
                  'pcm_sha256': hashlib.sha256(flac_decode.pcm_bytes(decoded['samples'])).hexdigest()}))
PY
