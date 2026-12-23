# goldenframes

`frames/` is the copy of the golden wire frames that the Go sides read: the
protocol package's tests, qits-system-goservice and qits-system-runner-godaemon.

The Java runner (qits-system-runner-daemon) is being archived (qits-4294), and
its `golden-frames/` copy is no longer kept in step. A frame added since then,
such as `sign-in-progress-expired` (qits-4817), exists only here.

A new frame is written by hand: one compact JSON line and a trailing newline.
`go test ./protocol/...` checks that it decodes into its Go type and re-encodes
to the same bytes.
