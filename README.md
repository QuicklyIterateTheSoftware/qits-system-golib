# qits-system-golib

The Go client for qits-system's lease APIs, so a Go service does not write
its own. It is the Go side of the three Java copies in qits-workspaces, qits-ci
and qits-projects (epic qits-3328).

| Package | What it is |
| --- | --- |
| `leases` | The client: create, list, read, end, refresh and roll a lease; read a RELEASE step's log; hold and purge a work volume; list the targets and their capacity. |
| `targetevents` | The events `TargetLeaseChanged` and `TargetLoginChanged`, decoded from an eventstream `Frame`. |
| `leasepact` | For tests only: the consumer pact with qits-system, built from qits-system's golden masters, and the guard entry. |
| `protocol` | The target runner's control-socket wire (qits-4294): every frame in both directions as a typed Go value, and `Encode`/`Decode`, spelled byte for byte as the Java codec it was ported from spelled them. |
| `protocol/goldenframes` | The golden frames, one JSON file per frame variant, embedded as `goldenframes.FS`: the source, edited by hand, that qits-system-goservice and the Go runner read. |

Build and test: `go vet ./... && go test ./...` with the ci-slot image's Go.
`leasepact` links libpact_ffi 0.5.x through qits-integrations-golib's
`contracts` (its README says how to get it outside the ci-slot image).

## A service, start to finish

```go
import (
	"qits.<QITS_DOMAIN>/qits-integrations-golib/auth"
	"qits.<QITS_DOMAIN>/qits-system-golib/leases"
	"qits.<QITS_DOMAIN>/qits-system-golib/targetevents"
)

tokens, err := auth.FromEnv()                       // the service's own qits:system bearer
system, err := leases.New(leases.Options{Tokens: tokens})

lease, err := system.CreateLease(ctx, leases.CreateLease{
	SlotType: leases.SlotWorkspace, OwnerRef: "17", WorkKey: "ws-17", ProjectID: projectID,
	Spec: leases.LeaseSpec{Image: image, Env: env, User: "1000", Limits: &leases.Limits{Memory: "4g"}},
})
switch {
case leases.HasCode(err, leases.CodeLeaseExists):  // a live lease holds ws-17: find it in ListLeases
case err != nil:                                    // *leases.Refused: Status, Code, Message
}

l, found, err := system.GetLease(ctx, lease.ID)     // found = false: qits-system holds no such lease
_, found, err = system.EndLease(ctx, lease.ID, "stop-container by alice")
_, found, err = system.PurgeWorkVolume(ctx, "ws-17")
```

A durable listener reads the events with `targetevents`:

```go
eventstream.Listener{
	ConsumerID: "workspaces.target-lease-changed",
	Names:      []string{targetevents.NameTargetLeaseChanged},
	Handle: func(ctx context.Context, tx pgx.Tx, f eventstream.Frame) error {
		e, err := targetevents.LeaseChanged(f)
		…
	},
}
```

## leases

- **The address** is `Options.URL`, else `QITS_SYSTEM_URL`, else
  `https://system.qits.$QITS_DOMAIN`: scheme, host and port, no path.
  qits-system serves its own `/system/api`.
- **The bearer and the platform headers are qits-integrations-golib's.**
  Without `Options.Client`, `New` uses `httpx.NewClient(Options.Tokens)`. The
  client adds no HTTP or auth code of its own.
- **The owner is the caller.** qits-system names a lease's owner from the
  bearer and admits each application to one slot type. `ListLeases` answers
  a `qits:system` caller its own leases only.
- **Answers:**

  | Answer | Result |
  | --- | --- |
  | 2xx | the value |
  | 404 to `GetLease`, `EndLease` with `NO_SUCH_LEASE`, to `PurgeWorkVolume` with `NO_SUCH_WORK_VOLUME`; without a code, the exact sentence (`No lease <id>`, `No work volume <key>`) | `found = false`, no error |
  | another status | `*Refused` with `Status`, `Code`, `Message` (qits-system's `{code, message}`) |
  | no answer | `*Refused` with `Status` 0 (`Unreachable()`) and the transport error |
  | a 2xx that cannot be read, or names no lease | `*Refused` with the status and the decoding error |

  `Refused.Permanent()` is true for a 4xx other than 409: asking again will
  not help. The codes are `Code…` constants.
- **A reason** is cut to `ReasonMax` (500 UTF-16 units, as qits-system counts).
- **A spec's env holds tokens.** `LeaseSpec.String` prints the keys only. In
  every answer the env values read `<redacted>`.

- **RELEASE is counted in MB, not slots** (qits-3371). A target offers
  release memory in MB (`Target.ReleaseMemory`). A RELEASE lease sends
  `ReleaseMemory: leases.ReleaseMB(n)`, the MB it takes; qits-system sets its
  container's memory limit to `<n>m`. A lease of 0 MB is a checkout or
  dependency step: it takes none and runs under a small fixed limit (1g).
  Every RELEASE lease names the release request's work key. The request holds
  its volume first, with no lease, and purges it when it ends:

  ```go
  v, created, err := system.HoldWorkVolume(ctx, "rel-rr-1")   // 201 created, 200 already held
  build, err := system.CreateLease(ctx, leases.CreateLease{
  	SlotType: leases.SlotRelease, OwnerRef: "rr-1-build", WorkKey: "rel-rr-1",
  	Spec: spec, ReleaseMemory: leases.ReleaseMB(4000),
  })
  _, found, err := system.PurgeWorkVolume(ctx, "rel-rr-1")      // when the request ends
  ```

  `HoldWorkVolumeOn(ctx, key, targetID)` puts a new volume on that target
  (qits-3964): the owner moves a request that waits on a full node to one
  with room. The target takes it only while it takes one more request, by
  the check a new request is placed by; at its bound it answers
  `CodeReleaseTargetUnavailable` (qits-4022). `ForceWorkVolumeOn` puts it
  there whatever its load: a person's move by name. An existing volume is
  answered where it is. `Target.ReleaseMemory.RequestsFree` is how many more
  requests a target takes now (qits-4019).

  `TargetCapacity(ctx, leases.SlotRelease)` answers MB, not leases.

- **A RELEASE work key is `rel-<request>`** (qits-3408), with something after
  `rel-`; case counts. `CreateLease` of a RELEASE lease and `HoldWorkVolume`
  refuse another key before they ask, with a `*WorkKeyError`;
  qits-system's own 400 `NOT_A_RELEASE_WORK_KEY` is a `*Refused`. Both match
  `errors.Is(err, leases.ErrNotAReleaseWorkKey)`. `CheckReleaseWorkKey` is the
  same check.

- **An exited step says why** (qits-3408). `Lease.ExitCode` and
  `Lease.OOMKilled` (docker's `State.OOMKilled`) tell a step that failed (exit
  1, `false`) from one the OOM killer stopped (exit 137, `true`). `OOMKilled`
  is nil until a runner reported it. `targetevents.TargetLeaseChanged` carries
  both.

- **Memory resized in place** (qits-3601). `ResizeLeaseMemory(ctx, lease, mb)`:
  a smaller size at once, a larger one when the target has room, the lease
  RUNNING meanwhile with `ReleaseMemory` held and `ReleaseMemoryRequested`
  waiting. Start a lease with `ReleaseMB(0)`, grow it before the build step,
  shrink it after; it is never restarted for it. `MemoryLimitBytes` is what
  the runner applied.

- **A request re-ranked** (qits-3950). `SetLeasePriority(ctx, lease, n)` moves
  a live release lease, and every live lease of its request, to priority `n`:
  queued work and waiting growths move at once. It never makes a lease;
  `found` is false when the lease no longer waits or runs.

- **The standing preparer** (qits-3601). `PutReleasePreparer(ctx, spec)` keeps
  one lease with `Role` `RolePreparer` on every target that offers release
  memory, at qits-system's fixed limit (6144m), outside the release memory.
  `PreparerOnTarget(name)` finds it by its target's name (`PreparerOn(targetID)`
  is deprecated). It sees every request's work directory at `/work/<work key>`
  (its volume held with `HoldWorkVolume`). `DeleteReleasePreparer` ends them
  all.

- **Every change of a lease, as it happens** (qits-5566). `FollowLeases(ctx,
  leases.FollowOptions{…})` reads qits-system's live stream until `ctx` ends and connects
  again by itself. `Lease` gets each live lease after a connect, then each one
  that changed; a lease that is over comes once more, `ENDED` with its exit code.
  An end that was missed is read with `GetLease`; name the leases you believe live
  in `Held`, so that this holds after your own restart too. The same state may
  come twice. Between `Lost` and `Ready` use what you used before (a ticker, the
  events); `Lost(ErrNotSupported)` is a qits-system without the stream.

  ```go
  go system.FollowLeases(ctx, leases.FollowOptions{
  	Lease: func(l leases.Lease) { views.put(l); wake() },
  	Held:  views.liveIDs,
  	Ready: func() { ticker.slow() },
  	Lost:  func(error) { ticker.fast() },
  })
  ```

  Its pact is a `leasepact.GetLease` row; the stream itself has none, since a pact
  cannot hold a stream that stays open.

- **No commands** (qits-5338). This library runs no command in a lease: the
  steps of a release run in the step daemon of its container, which talks to
  qits-release itself.

- **Release isolation** (qits-3510). `LeaseSpec.MountPolicy:
  leases.MountPolicyGitReadOnly` mounts a request's git store, `<work
  key>/git`, read-only at `/workspace/git` and `/work/<work key>/git`; only a
  RELEASE request's own lease takes it (400 `MOUNT_POLICY_NOT_ALLOWED` on a
  preparer or another slot type). Only a runner that reports
  `releaseIsolation` is sent it: a door that knows the target refuses with 409
  `RELEASE_ISOLATION_UNSUPPORTED`, and a lease not yet on a target waits
  QUEUED, with a detail, until its target's runner reports it. It is left out
  of the body when unset.

- **An image build on the node's shared builder** (qits-5338). A step of a
  RUNNING RELEASE lease that builds an image asks for its node's shared builder
  first: `BeginImageBuild(ctx, lease, buildID, image)` answers a
  `SharedImageBuild{Address, Detail}`. With no `Address`, build with the
  request's own builder; `Detail` says why. `buildID` is your own
  (`CheckImageBuildID`), and a begin repeated before the end answers the address
  again. When the step is over, whatever became of it, call `EndImageBuild(ctx,
  lease, buildID)` until it returns nil: it is idempotent and works after the
  lease ENDED. 409 `IMAGE_BUILD_REFUSED` says wait and ask again; 409
  `SHARED_BUILDER_UNSUPPORTED` says the target's runner does not report
  `sharedBuilder`. This is not an IMAGE_BUILD lease, whose spec is `ImageBuild`.

- **A project's own session files** (qits-4739). `LeaseSpec.Project` is the id
  of the project a WORKSPACE lease is for. The runner gives its
  container that project's session volume, so it does not see other projects'
  session files. Only a runner that reports `projectSessions` is sent it,
  because an older one ignores the field and shows the shared files: a door
  that knows the target refuses with 409 `PROJECT_SESSIONS_UNSUPPORTED`, and a
  lease not yet on a target waits QUEUED, with a detail. A new WORKSPACE
  spec without one, at a create or a new spec, is refused with 400
  `PROJECT_REQUIRED`, because its container would see every project's session
  files. A lease from before that rule is still refreshed and ended. A RELEASE
  or IMAGE_BUILD lease that names a project is refused with 400. It is left out
  of the body when unset.

- **A step's log, page by page** (qits-3408). `LeaseLogPage(ctx, id, after)`
  reads the lines after the RFC 3339 instant `after` ("" from the start), at
  most 1 MiB: `{LeaseID, Text, Truncated, Next}`. Each line starts with
  docker's timestamp; secrets are redacted. Pass `Next` as the next `after`,
  and no line comes twice. Only the lease's owner (or an operator) reads it.

  `FollowLog(ctx, id, after, w)` writes pages to `w` while `Truncated`, and
  returns the `after` of the next call. To follow a running step, poll it:

  ```go
  after := ""
  for {
  	after, err = system.FollowLog(ctx, id, after, os.Stdout) // keep after, also with an error
  	l, _, _ := system.GetLease(ctx, id)                         // or a TargetLeaseChanged
  	if l.State == leases.StateExited || l.State == leases.StateFailed {
  		after, err = system.FollowLog(ctx, id, after, os.Stdout) // the tail
  		break                                                     // then EndLease
  	}
  	… wait
  }
  ```

  - Always pass back what `FollowLog` returns, also with an error: it is the
    place after the last page written whole. A page `w` did not take is read
    again.
  - Read the tail before `EndLease`: ending the lease removes its container,
    and the page is then `ErrNoStepLog`.
  - The refusals match `errors.Is`: `ErrNoStepLog` (404: no such lease of
    yours, a lease on no target yet, or no container), `ErrNotAReleaseLease`
    (409), `ErrTargetUnavailable` (409, can clear), `ErrDockerRefused` (403, a
    runner older than qits-3372). 502 `DOCKER_FAILED` and 504
    `DOCKER_TIMEOUT` are plain refusals.

## targetevents

The types follow qits-system's records field for field. `EventID` and
`OccurredAt` come from the frame: the payload never holds them. A null or
absent text is `""`, a null number `nil`. `ProjectID` is the project's slug.

`TargetLeaseChanged` is sent for the outcome of a lease alone (`EXITED`, `FAILED`, `ENDED`; qits-5566).
To follow every state, use `leases.Client.FollowLeases`.

qits-eventstream-golib says a consumer decodes into its own structs. These
types are the exception the owner asked for in epic qits-3328: they live with
their publisher's client, and change with it.

## leasepact

A service's contracts test builds its pact with qits-system from rows: the
provider state, the call, and what makes it in the service. The kit makes the
call through `leases.Client` against a pact mock server, with the request
qits-system recorded, and binds only the fields the service reads
(`DefaultReads`, or `Row.Reads`).

```go
func systemPact(t *testing.T) contracts.ConsumerPact {
	return leasepact.Pact(t, os.DirFS("testdata/golden-masters/qits-system"),
		leasepact.Row{Trigger: contracts.OnOperation("ensureWorkspaceContainer"),
			State: leasepact.QueuedWorkspaceLease, Call: leasepact.CreateLease},
		leasepact.Row{Trigger: contracts.OnOperation("stopWorkspaceContainer"),
			State: leasepact.RunningWorkspaceLease, Call: leasepact.EndLease, Reason: "stop-container"},
		…)
}

func TestEveryCallHasAPact(t *testing.T) {
	contracts.Libraries = append(contracts.Libraries, leasepact.Library(leasepact.CreateLease, leasepact.EndLease))
	contracts.Guard(t, contracts.GuardOptions{Pacts: []contracts.ConsumerPact{systemPact(t), …}})
}
```

The pact file is `pacts/<consumer>_qits-system-golib_qits-system-service.json`;
declare `qits-system-service` under `contracts.pacts` in `.config/qits/release.yml`.

**The golden masters.** `Pact` takes them as an `fs.FS`: the Go module
`qits.<QITS_DOMAIN>/qits-system-golden-masters` (pass its `FS`), or a copy of
qits-system-service's `golden-masters/` (the parent directory of it).
`testdata/golden-masters/qits-system` here is a copy of qits-system-goservice's
`golden-masters/`, last taken for qits-4739, whose WORKSPACE requests name their
project, without the states of the retired DESK (qits-4856) and ad-hoc
(qits-5350) types and without the commands in a lease (qits-5338);
`testdata/pacts` in `leasepact` holds the pacts the kit makes for the tenants.

The RELEASE tenant's states: `TargetOfferingReleaseMemory`,
`HeldReleaseWorkVolume`, `QueuedReleaseLease`, `RunningReleaseLease`,
`ExitedReleaseLease` (an OOM-killed step, with its log page),
`StandingReleasePreparer` (the preparer calls) and
`RunningReleaseLeaseWithReadOnlyGitStore` (qits-3510: a create with
`mountPolicy`). The call
`LeaseLogPage` binds `leaseId`, `text`, `truncated` and `next`. A row that
reads the exit binds it by name: `Reads: []string{"id", "state", "exitCode",
"oomKilled"}`.

The calls `BeginLeaseImageBuild` (binds `address` and `detail`) and
`EndLeaseImageBuild` (binds the status) are qits-5338's, with the state params
`leaseId` and `buildId`. Golden masters from before it do not record them: a row
that names one fails there, and no other row does.

What is not there (qits-4385): `NoSuchLease` (`GetLease`, `EndLease`) and
`NoSuchWorkVolume` (`PurgeWorkVolume`). Without `Reads`, a row in a state whose
recorded answer is a refusal binds its `code` to the recorded value and its
`message` by type. A consumer gets no such row by itself: it adds one, and needs
the golden masters `v0.20261222.90719` or newer for it.

## protocol

What a Go target runner, and qits-system, import to speak the runner's
control socket (`wss://system.qits.<d>/system/targets/socket`):

```go
data, err := protocol.Encode(protocol.Estate{Leases: leases, HostCleanup: protocol.Ptr(protocol.HostCleanupOwn)})
frame, err := protocol.Decode(data)          // *protocol.DecodeError: MISSING_TYPE, UNKNOWN_TYPE or MALFORMED
switch f := frame.(type) {
case protocol.Docker:   // f.Op, f.GC for GC_IMAGES / GC_VOLUMES / GC_BUILD_CACHE
case protocol.Estate:   // f.Leases, f.Purges, f.HostCleanup
}
```

- **This package and its golden frames are the authority.** The wire was
  ported from the Java runner's codec (qits-runner-protocol's `RunnerCodec`,
  qits-system-runner-protocol's `SystemRunnerCodec` and its
  `SystemRunnerAck`/`SystemRunnerCapabilities`), which was archived on
  2026-12-23 (qits-4294); field names, key order, what is left out while null, enum
  spellings, number formats and what is refused still follow what it did, and
  the package doc says how.
- **Pull before drain** (qits-4786). A runner whose Hello says
  `pullsBeforeDrain` pulls its new image while it still serves, drains only
  after the pull succeeds and says so with `UpgradeReady` (`upgradeReady`,
  `version`); qits-system keeps such a runner serving until then.
- **Renewing a sign-in** (qits-4997). A runner whose Hello says
  `renewsSignIn` honours a `SignIn`'s `renew`: it signs in again although a
  login is present. Both keys are written only when true.
- **The shared builder** (qits-5338). A runner whose Hello says `sharedBuilder`
  (written only when true) answers `SharedImageBuild` (`image-build`:
  `requestId`, `op`, `leaseId`, `buildId`, `image`) with `ImageBuildResult`
  (`image-build-result`: `requestId`, `status`, `address`, `detail`). `BEGIN`
  asks for the node's shared builder for a build inside a RELEASE lease: `OK`
  with an `address`, `OK` with none and a `detail` (use the request's own
  builder), `REFUSED` (wait and ask again), `NOT_FOUND` or `FAILED`. `END`
  carries no image and is answered `OK` for an unknown build too. `ImageBuild`
  is something else: the spec of an IMAGE_BUILD lease.
- **The golden frames** in `protocol/goldenframes/frames/` are the source,
  edited by hand: qits-system-goservice and the Go runner
  (qits-system-runner-godaemon) both read them from here. To add or change a
  frame, edit its JSON and the codec in `protocol` together, then run golib's
  tests; every frame decodes here and re-encodes to the same bytes.
- **Maps are written with sorted keys** (a spec's env, an image build's args,
  the registry mirrors, a check's data). The Java codec kept arrival order, so
  the two agreed whenever the sender sorted them, as the golden frames do.
- **Unknown fields are ignored and not kept.** A Hello's or Ack's key this
  version does not know is dropped, as the runner and qits-system drop it.

- **The modes of a machine** (nodes-15). A runner whose Hello says `nodeModes` answers `TUNNEL_PAUSE` (with `minutes`, 1 to `MaxPauseMinutes`)
  and `USE_OFF`. One without it drops both unanswered, so do not ask it.

## Module path

`qits.<QITS_DOMAIN>/qits-system-golib` (owner ruling, epic qits-3101). The
domain is written in `go.mod` and in import paths only; `modulepath_test.go`
fails on any other place. To change the domain: `go mod edit -module` here,
rewrite the imports, and release.

## Release

`.config/qits/release.yml` names the packaged `go-library` recipe: `go vet`,
then `gotestsum` with JUnit to `.qits-reports/go-root.xml` and coverage to
`.qits-reports/go-cover.out`. A release publishes the module when it changed.
