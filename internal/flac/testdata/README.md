# FLAC codec fixtures

`cinder-window.flac` is frame window 1–4 of the `cinder-a` sample reel, measured
with the `bench` calibration and encoded by `internal/flac`. It intentionally
spans the missing sheet in the middle of the window, a nonzero window start,
and readable zero samples, so an independent decoder can confirm the encoded
stream matches the WAV audition byte for byte.

Regenerate with `sh internal/flac/testdata/generate_reference.sh` from the
repository root. That script encodes the window, then decodes it with the
stdlib-only `examples/flac_decode.py` and prints the archive bytes, frame count,
encoding digest, and decoded PCM digest. Keep those printed values in sync with
the constants in `golden_test.go`.
