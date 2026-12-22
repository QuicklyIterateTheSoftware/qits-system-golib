# goldenframes

`frames/` is a copy of qits-system-runner-daemon's
`system-runner-protocol/src/test/resources/golden-frames/`, and the two copies
must stay identical: change both in the same campaign.

The Java codec is the authority. Its `GoldenFramesTest` writes the files from
its catalog of frames (`./mvnw -pl system-runner-protocol test
-Dtest=GoldenFramesTest -Dgolden.update=true`); copy them here, then
`go test ./protocol/...` checks that every frame decodes into its Go type and
re-encodes to the same bytes.
