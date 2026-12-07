# qits-system-golib

The Go client for qits-system's lease APIs, so a Go service does not write
its own. It is the Go side of the four Java copies in qits-workspaces, qits-ci,
qits-agents and qits-projects (epic qits-3328).

| Package | What it is |
| --- | --- |
| `leases` | The client: create, list, read, end, refresh and roll a lease; hold and purge a work volume; list the targets and their capacity. |
| `targetevents` | The events `TargetLeaseChanged` and `TargetLoginChanged`, decoded from an eventstream `Frame`. |
| `leasepact` | For tests only: the consumer pact with qits-system, built from qits-system's golden masters, and the guard entry. |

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
  | 404 to `GetLease`, `EndLease`, `PurgeWorkVolume` | `found = false`, no error |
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
  v, created, err := system.HoldWorkVolume(ctx, "rr-1")   // 201 created, 200 already held
  build, err := system.CreateLease(ctx, leases.CreateLease{
  	SlotType: leases.SlotRelease, OwnerRef: "rr-1-build", WorkKey: "rr-1",
  	Spec: spec, ReleaseMemory: leases.ReleaseMB(4000),
  })
  _, found, err := system.PurgeWorkVolume(ctx, "rr-1")      // when the request ends
  ```

  `TargetCapacity(ctx, leases.SlotRelease)` answers MB, not leases.

## targetevents

The types follow qits-system's records field for field. `EventID` and
`OccurredAt` come from the frame: the payload never holds them. A null or
absent text is `""`, a null number `nil`. `ProjectID` is the project's slug.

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

**The golden masters.** qits-system publishes its golden masters for maven and
npm only, not as a Go module. So `Pact` takes them as an `fs.FS`: a copy of
qits-system-service's `golden-masters/` (the parent directory of it). When
qits-system adds `go` to its `golden-masters.packages`, require
`qits.<QITS_DOMAIN>/qits-system-golden-masters` and pass its `FS`, as for
qits-idp and qits-events. `testdata/golden-masters/qits-system` here is a copy
from qits-system-service at 0f36562 (2026-12-07, qits-3371); `testdata/pacts` in
`leasepact` holds the pacts the kit makes for the five tenants.

## Module path

`qits.<QITS_DOMAIN>/qits-system-golib` (owner ruling, epic qits-3101). The
domain is written in `go.mod` and in import paths only; `modulepath_test.go`
fails on any other place. To change the domain: `go mod edit -module` here,
rewrite the imports, and release.

## Release

`.config/qits/release.yml` names the packaged `go-library` recipe: `go vet`,
then `gotestsum` with JUnit to `.qits-reports/go-root.xml` and coverage to
`.qits-reports/go-cover.out`. A release publishes the module when it changed.
