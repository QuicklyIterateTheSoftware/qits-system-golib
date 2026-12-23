# goldenframes

`frames/` is the source of the target runner's golden wire frames: one JSON
file per frame variant, edited by hand. qits-system-goservice and the Go runner
(qits-system-runner-godaemon) both read them from this module, through
`goldenframes.FS`; neither keeps a copy of its own.

To add or change a frame, edit its JSON file here and the codec in `protocol`
in the same change, then run golib's tests (`go test ./...`):
`go test ./protocol/...` checks that every frame decodes into its Go type and
re-encodes to the same bytes.

The frames were first written by the Java runner's codec, which this package
was ported from; that runner was archived on 2026-12-23 (qits-4294) and is
no longer the authority for them.
