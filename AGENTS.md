# AGENTS.md: qits-system-golib

The Go client for qits-system's lease APIs. Read README.md for what each
package does; this file is the rules for changing it.

## Build

    go vet ./... && go test ./...

The `go` directive in `go.mod` follows the platform's ci-slot Go: raise it
when the ci-slot image moves, never above it. `leasepact` links libpact_ffi
0.5.x. No test skips: a test runs or fails (owner ruling).

## Rules

- **qits-system is the authority.** Paths, bodies, statuses and codes follow
  qits-system-service (`LeaseController`, `WorkVolumeController`,
  `TargetController`, `TargetViews`, `TargetRefusal`) and its golden masters.
  When qits-system changes, change this library in the same campaign.
- **The events follow qits-system's records** (`TargetLeaseChanged`,
  `TargetLoginChanged`) field for field, in order.
  `TestTheFieldsAreQitsSystemsComponents` holds them equal.
- **No HTTP or auth code of our own.** The bearer and the platform headers
  come from qits-integrations-golib (`httpx.NewClient`, `auth`). The one
  exception is `leasepact`'s fixed-header transport for the pact mock server.
- **The domain is written in go.mod and import paths only.**
  `modulepath_test.go` fails on any other place, docs included.
- **No secret in an error or log line.** A spec's env carries tokens:
  `LeaseSpec.String` prints keys only.
- **Lease placement only.** No admin or DIRECT placement, and nothing about
  qits-containers or Docker (owner ruling, epic qits-3328).
  The one exception is `protocol`, the target runner's wire (qits-4294): it
  carries the runner's docker frames, and never runs docker.
- **`protocol` and `protocol/goldenframes/frames/` are the source** of the
  runner wire: qits-system-goservice and the Go runner read both from here.
  The frames are edited by hand; to add or change one, edit its JSON and the
  codec in `protocol` in the same change, then run golib's tests. (The wire
  was ported from the Java runner, which was archived on 2026-12-23 (qits-4294);
  nothing is copied from it any more.)
- **`leasepact` is test-only.** It links pact-go (CGO); never import it from
  code a binary links.
- **Golden masters.** `testdata/golden-masters/qits-system` is a copy of
  qits-system-service's `golden-masters/`. Refresh it when qits-system records
  new states, then rewrite `leasepact/testdata/pacts` with
  `QITS_GOLDEN_UPDATE=true go test ./leasepact` and review the diff. When
  qits-system publishes a Go golden-masters module, require it in the tests
  instead of the copy.
- **Dependency bumps move internal `qits.<QITS_DOMAIN>/` modules only**, never
  third-party ones (owner ruling).
