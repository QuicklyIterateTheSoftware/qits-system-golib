// Package leasepact is the pact kit for the leases client: a service that
// calls qits-system through leases builds its consumer pact here, from
// qits-system's golden masters, in its contracts test.
//
// Each Row names a provider state qits-system recorded and the API called in
// it. The kit makes the real call through leases.Client against a pact mock
// server, with the recorded request (path, query, body, bearer), and binds
// only the answer fields the service reads.
//
// For tests only: it links pact-go (CGO) through qits-integrations-golib's
// contracts package. Never import it from code a binary links.
package leasepact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"qits.wohlben.eu/qits-integrations-golib/contracts"
	"qits.wohlben.eu/qits-system-golib/leases"
)

// Provider is qits-system as a pact names it.
const Provider = "qits-system-service"

// Module is this library's repository, as the pact's qits-via names it.
const Module = "qits-system-golib"

// Call is a qits-system API the leases client calls, by its operationId.
type Call string

// The calls, one per leases.Client method.
const (
	CreateLease      Call = "createLease"
	ListLeases       Call = "listLeases"
	GetLease         Call = "getLease"
	EndLease         Call = "endLease"
	RefreshLease     Call = "refreshLease"
	ReplaceLeaseSpec Call = "replaceLeaseSpec"
	PurgeWorkVolume  Call = "purgeWorkVolume"
	HoldWorkVolume   Call = "holdWorkVolume"
	ListTargets      Call = "listTargets"
	TargetCapacity   Call = "getTargetCapacity"
	LeaseLogPage     Call = "leaseLogPage"

	// qits-4754: the holder's CLI claims an ADHOC lease and reports on it.
	ClaimLease  Call = "claimLease"
	ReportLease Call = "reportLease"

	// qits-3601: commands in a RELEASE lease, its memory in place, and the
	// standing release preparer.
	StartLeaseExec        Call = "startLeaseExec"
	ListLeaseExecs        Call = "listLeaseExecs"
	GetLeaseExec          Call = "getLeaseExec"
	CancelLeaseExec       Call = "cancelLeaseExec"
	LeaseExecLogPage      Call = "leaseExecLogPage"
	ResizeLeaseMemory     Call = "resizeLeaseMemory"
	PutReleasePreparer    Call = "putReleasePreparer"
	GetReleasePreparer    Call = "getReleasePreparer"
	DeleteReleasePreparer Call = "deleteReleasePreparer"
)

// The provider states qits-system records for the WORKSPACE tenant, and the
// target states every tenant reads. The other tenants' states are named the
// same way: "a running release lease".
const (
	QueuedWorkspaceLease      = "a queued workspace lease"
	RunningWorkspaceLease     = "a running workspace lease"
	UnusedWorkspaceWorkVolume = "an unused workspace work volume"
	DeclaredTarget            = "a declared target"
	ConnectedTargetWithLeases = "a connected target with leases"

	// What is not there, named by a code (qits-4385): GetLease and EndLease
	// answer 404 NO_SUCH_LEASE, PurgeWorkVolume 404 NO_SUCH_WORK_VOLUME.
	// Golden masters before v0.20261222.90719 do not hold these states.
	NoSuchLease      = "no such lease"
	NoSuchWorkVolume = "no such work volume"

	// The RELEASE tenant's states (qits-3371).
	QueuedReleaseLease          = "a queued release lease"
	RunningReleaseLease         = "a running release lease"
	TargetOfferingReleaseMemory = "a target offering release memory"
	HeldReleaseWorkVolume       = "a held release work volume"
	// An exited step the OOM killer stopped: exit code 137, oomKilled true,
	// and its step log (qits-3408).
	ExitedReleaseLease = "an exited release lease"
	// RunningReleaseLease running one command, mvn -B verify, started with
	// the key verify-1 (qits-3601): the runner reports it RUNNING, cancels
	// it and pages its log, and a start with that key answers it (200).
	// Param execId.
	ReleaseLeaseRunningACommand = "a release lease running a command"
	// ReleaseLeaseRunningACommand after an earlier command, started with
	// the key verify-0 and EXITED (qits-3545): a listing by the key
	// verify-1 answers the running command alone. Param execId.
	ReleaseLeaseRunningACommandAfterAnEndedOne = "a release lease running a command after an ended one"
	// qits-release's standing release preparer RUNNING on target lab
	// (qits-3601). Param leaseId is the preparer's lease.
	StandingReleasePreparer = "a standing release preparer"
	// RunningReleaseLease's request isolated (qits-3510): its createLease
	// sends spec.mountPolicy GIT_READ_ONLY, and its startLeaseExec sends
	// secretFiles. The target's runner reports releaseIsolation.
	RunningReleaseLeaseWithReadOnlyGitStore = "a running release lease with a read-only git store"

	// ADHOC leases (qits-4754) as their owner app, a WORKSPACE tenant, sees them.
	QueuedAdhocLease  = "a queued adhoc lease"
	RunningAdhocLease = "a running adhoc lease"
	// ADHOC leases as their holder's CLI sees them: the caller is the holder.
	// ClaimedAdhocLeaseOfTheCaller is GRANTED to the recorded claimant. The last three
	// record the refusals LEASE_CLAIMED, LEASE_ENDING (of a claim; a report
	// answers the ENDING lease) and LEASE_ENDED.
	UnclaimedAdhocLeaseOfTheCaller        = "an unclaimed adhoc lease of the caller"
	ClaimedAdhocLeaseOfTheCaller          = "a claimed adhoc lease of the caller"
	AdhocLeaseOfTheCallerClaimedElsewhere = "an adhoc lease of the caller claimed elsewhere"
	EndingAdhocLeaseOfTheCaller           = "an ending adhoc lease of the caller"
	EndedAdhocLeaseOfTheCaller            = "an ended adhoc lease of the caller"
)

// Row is one call the service makes through leases.Client.
type Row struct {
	// Trigger is what makes the call in the service: an operation, a
	// schedule, an event.
	Trigger contracts.Trigger
	// State is the qits-system provider state the call is made in.
	State string
	Call  Call
	// Variant tells two rows of one trigger and call apart.
	Variant string
	// Reason is the ?reason= an EndLease sends. "" sends the recorded one, if any.
	Reason string
	// Reads are the answer's body paths the service reads ("id",
	// "login.claude"; a list's elements "$[*].id"). nil takes DefaultReads, or,
	// where qits-system recorded a refusal (4xx, 5xx), its code and message;
	// an empty list binds the status only. A refusal's code is bound to the
	// recorded value, since the client acts on it; all else by its type.
	Reads []string
}

// DefaultReads are the answer paths a row binds when it names none: what the
// Java lease owners read.
func DefaultReads(c Call) []string {
	lease := []string{"id", "ownerRef", "state", "targetId", "exitCode", "detail", "requestedAt",
		"oomKills", "oomScope", "resolversStale", "generation"}
	switch c {
	case CreateLease, GetLease, EndLease, RefreshLease, ReplaceLeaseSpec:
		return lease
	case ListLeases:
		return each(lease)
	case ListTargets:
		return each([]string{"id", "name", "hostname", "engineId", "login.claude", "login.kimi", "login.agy", "login.checkedAt"})
	case TargetCapacity:
		return []string{"slotType", "held", "queued", "grantable",
			"targets[].name", "targets[].held", "targets[].grantable", "targets[].detail"}
	case ClaimLease:
		return []string{"lease.id", "lease.ownerRef", "lease.state", "spec.image", "spec.env", "spec.user", "spec.limits.memory"}
	case ReportLease:
		return []string{"id", "state"}
	case HoldWorkVolume:
		return []string{"workKey", "targetName", "volumeName"}
	case LeaseLogPage:
		return []string{"leaseId", "text", "truncated", "next"}
	case StartLeaseExec, GetLeaseExec, CancelLeaseExec:
		return execReads
	case ListLeaseExecs:
		return each(execReads)
	case LeaseExecLogPage:
		return []string{"execId", "text", "cursor", "truncated"}
	case ResizeLeaseMemory:
		return []string{"id", "state", "releaseMemory", "releaseMemoryRequested"}
	case PutReleasePreparer, GetReleasePreparer:
		return []string{"ownerApp", "specHash", "leases[].id", "leases[].targetId", "leases[].state", "leases[].role"}
	case DeleteReleasePreparer:
		return []string{"leases[].id", "leases[].state"}
	}
	return []string{}
}

var execReads = []string{"id", "leaseId", "state", "exitCode", "oomKilled", "detail"}

func each(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = "$[*]." + p
	}
	return out
}

// Pact is the service's consumer pact with qits-system: rows, built from
// qits-system's golden masters (masters holds golden-masters/index.json and
// the files it names; os.DirFS of a copy works, as does a golden-masters
// module's FS). Run it with ConsumerPact.Run, and pass it to contracts.Guard.
// The consumer is the repository the test runs in; the pact's qits-via is
// the version of this library its go.mod requires.
func Pact(t *testing.T, masters fs.FS, rows ...Row) contracts.ConsumerPact {
	t.Helper()
	g := contracts.MustReadGoldenMasters(t, masters, Provider)
	golden, err := goldenRows(g, rows)
	if err != nil {
		t.Fatal(err)
	}
	d, err := contracts.ReadDeclaration(contracts.RepositoryRoot("."))
	if err != nil {
		t.Fatal(err)
	}
	return g.Pact(t, d.Repository, contracts.ViaModule(t, Module), golden...)
}

// Library is the guard entry for the leases client, for contracts.Guard:
// append it to contracts.Libraries in the contracts test, naming the calls
// the service makes. Guard then fails when the code uses leases.New and no
// pact holds one of them.
func Library(calls ...Call) contracts.Library {
	ops := make([]string, len(calls))
	for i, c := range calls {
		ops[i] = string(c)
	}
	return contracts.Library{
		Name: "leases.New", Import: Module + "/leases", Idents: []string{"New"},
		Provider: Provider, Operations: ops,
	}
}

func goldenRows(g *contracts.GoldenMasters, rows []Row) ([]contracts.GoldenRow, error) {
	if len(rows) == 0 {
		return nil, errors.New("leasepact: a pact needs rows")
	}
	out := make([]contracts.GoldenRow, 0, len(rows))
	for _, r := range rows {
		if !known[r.Call] {
			return nil, fmt.Errorf("leasepact: %q is no call of the leases client", r.Call)
		}
		if r.Trigger.Kind == "" {
			return nil, fmt.Errorf("leasepact: the %s row in '%s' has no trigger", r.Call, r.State)
		}
		op, err := g.Operation(r.State, string(r.Call))
		if err != nil {
			return nil, err
		}
		if r.Reason != "" && r.Call != EndLease {
			return nil, fmt.Errorf("leasepact: the %s row in '%s' sends a reason; only %s does", r.Call, r.State, EndLease)
		}
		reads, refusal := r.Reads, op.Status >= http.StatusBadRequest
		switch {
		case reads == nil && refusal:
			reads = []string{"code", "message"}
		case reads == nil:
			reads = DefaultReads(r.Call)
			if r.Reason != "" {
				// qits-system answers the sent reason as the lease's detail, so
				// the recorded detail does not hold for this row.
				reads = without(reads, "detail")
			}
		}
		row := contracts.GoldenRow{
			Trigger: r.Trigger, State: r.State, OperationID: string(r.Call), Variant: r.Variant,
			Consumes: reads,
			Call:     caller(r),
		}
		if refusal && slices.Contains(reads, "code") {
			row.Exact = []string{"code"}
		}
		if _, ok := op.Params["authorization"]; ok {
			row.RequestHeaders = map[string]string{"Authorization": "{authorization}"}
		}
		if r.Reason != "" {
			row.Query = map[string]string{"reason": leases.CutReason(r.Reason)}
		}
		out = append(out, row)
	}
	return out, nil
}

// caller makes r's call through leases.Client and checks it against the
// recorded status: a success where qits-system answers one, found = false on
// a recorded 404 of a read, an end or a purge, a refusal otherwise.
func caller(r Row) func(ctx context.Context, base string, op contracts.Operation) error {
	return func(ctx context.Context, base string, op contracts.Operation) error {
		c, err := leases.New(leases.Options{URL: base, Client: &http.Client{Transport: bearer(op.Params["authorization"])}})
		if err != nil {
			return err
		}
		found, id, err := call(ctx, c, r, op)
		switch {
		case op.Status == http.StatusNotFound && optional(r.Call):
			if err != nil {
				return err
			}
			if found {
				return fmt.Errorf("leasepact: %s found something, and qits-system answers 404 in '%s'", r.Call, op.State)
			}
			return nil
		case op.Status >= 300:
			refused, ok := leases.AsRefused(err)
			if !ok || refused.Status != op.Status {
				return fmt.Errorf("leasepact: %s answered %v, and qits-system answers %d in '%s'", r.Call, err, op.Status, op.State)
			}
			return nil
		case err != nil:
			return err
		case !found:
			return fmt.Errorf("leasepact: %s found nothing, and qits-system answers %d in '%s'", r.Call, op.Status, op.State)
		}
		if want, ok := op.Params["leaseId"]; ok && id != "" && id != want && r.Call != CreateLease {
			return fmt.Errorf("leasepact: %s answered lease %s, not %s", r.Call, id, want)
		}
		return nil
	}
}

var known = map[Call]bool{
	CreateLease: true, ListLeases: true, GetLease: true, EndLease: true, RefreshLease: true,
	ReplaceLeaseSpec: true, PurgeWorkVolume: true, HoldWorkVolume: true, ListTargets: true, TargetCapacity: true,
	LeaseLogPage: true, StartLeaseExec: true, ListLeaseExecs: true, GetLeaseExec: true, CancelLeaseExec: true,
	LeaseExecLogPage: true, ResizeLeaseMemory: true, PutReleasePreparer: true, GetReleasePreparer: true,
	DeleteReleasePreparer: true, ClaimLease: true, ReportLease: true,
}

func optional(c Call) bool {
	return c == GetLease || c == EndLease || c == PurgeWorkVolume || c == GetLeaseExec
}

// call makes the call with the recording's inputs. It returns whether the
// answer held what was asked for, and the lease id it named.
func call(ctx context.Context, c *leases.Client, r Row, op contracts.Operation) (bool, string, error) {
	leaseID := op.Params["leaseId"]
	switch r.Call {
	case CreateLease:
		var req leases.CreateLease
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded create in '%s' is no CreateLease: %w", op.State, err)
		}
		l, err := c.CreateLease(ctx, req)
		return err == nil, l.ID, err
	case ListLeases:
		f := leases.ListFilter{
			State:    leases.LeaseState(first(op, "state")),
			SlotType: leases.SlotType(first(op, "slotType")),
			TargetID: first(op, "targetId"),
		}
		_, err := c.ListLeases(ctx, f)
		return err == nil, "", err
	case GetLease:
		l, found, err := c.GetLease(ctx, leaseID)
		return found, l.ID, err
	case EndLease:
		reason := r.Reason
		if reason == "" {
			reason = first(op, "reason")
		}
		l, found, err := c.EndLease(ctx, leaseID, reason)
		return found, l.ID, err
	case RefreshLease:
		l, err := c.RefreshLease(ctx, leaseID)
		return err == nil, l.ID, err
	case ReplaceLeaseSpec:
		var req struct {
			Spec leases.LeaseSpec `json:"spec"`
		}
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded spec in '%s' is no LeaseSpec: %w", op.State, err)
		}
		l, err := c.ReplaceLeaseSpec(ctx, leaseID, req.Spec)
		return err == nil, l.ID, err
	case ClaimLease:
		var req leases.Claim
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded claim in '%s' is no Claim: %w", op.State, err)
		}
		got, err := c.ClaimLease(ctx, leaseID, req)
		return err == nil, got.Lease.ID, err
	case ReportLease:
		var req leases.Report
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded report in '%s' is no Report: %w", op.State, err)
		}
		l, err := c.ReportLease(ctx, leaseID, req)
		return err == nil, l.ID, err
	case PurgeWorkVolume:
		_, found, err := c.PurgeWorkVolume(ctx, op.Params["workKey"])
		return found, "", err
	case HoldWorkVolume:
		v, created, err := c.HoldWorkVolume(ctx, op.Params["workKey"])
		if err == nil && created != (op.Status == http.StatusCreated) {
			return false, "", fmt.Errorf("leasepact: %s says created = %t, and qits-system answers %d in '%s'", r.Call, created, op.Status, op.State)
		}
		return err == nil && v.WorkKey != "", "", err
	case ListTargets:
		_, err := c.ListTargets(ctx)
		return err == nil, "", err
	case TargetCapacity:
		_, err := c.TargetCapacity(ctx, leases.SlotType(first(op, "slotType")))
		return err == nil, "", err
	case LeaseLogPage:
		p, err := c.LeaseLogPage(ctx, leaseID, first(op, "after"))
		return err == nil, p.LeaseID, err
	case StartLeaseExec:
		var req leases.StartExec
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded start in '%s' is no StartExec: %w", op.State, err)
		}
		e, err := c.StartExec(ctx, leaseID, req)
		return err == nil, e.LeaseID, err
	case ListLeaseExecs:
		// A recorded ?key= is a lookup by key (qits-3545); without one, the whole list.
		if key := first(op, "key"); key != "" {
			_, err := c.FindExecs(ctx, leaseID, key)
			return err == nil, "", err
		}
		_, err := c.ListExecs(ctx, leaseID)
		return err == nil, "", err
	case GetLeaseExec:
		e, found, err := c.GetExec(ctx, leaseID, op.Params["execId"])
		return found, e.LeaseID, err
	case CancelLeaseExec:
		e, err := c.CancelExec(ctx, leaseID, op.Params["execId"])
		return err == nil, e.LeaseID, err
	case LeaseExecLogPage:
		cursor, err := strconv.ParseInt(firstOr(op, "cursor", "0"), 10, 64)
		if err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded cursor in '%s' is no number: %w", op.State, err)
		}
		p, err := c.ExecLogPage(ctx, leaseID, op.Params["execId"], cursor)
		return err == nil && p.ExecID != "", "", err
	case ResizeLeaseMemory:
		var req struct {
			MemoryMB int `json:"memoryMb"`
		}
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded resize in '%s' names no memoryMb: %w", op.State, err)
		}
		l, err := c.ResizeLeaseMemory(ctx, leaseID, req.MemoryMB)
		return err == nil, l.ID, err
	case PutReleasePreparer:
		var req struct {
			Spec leases.LeaseSpec `json:"spec"`
		}
		if err := json.Unmarshal(op.Body, &req); err != nil {
			return false, "", fmt.Errorf("leasepact: the recorded preparer in '%s' is no LeaseSpec: %w", op.State, err)
		}
		_, err := c.PutReleasePreparer(ctx, req.Spec)
		return err == nil, "", err
	case GetReleasePreparer:
		_, err := c.GetReleasePreparer(ctx)
		return err == nil, "", err
	case DeleteReleasePreparer:
		_, err := c.DeleteReleasePreparer(ctx)
		return err == nil, "", err
	}
	return false, "", fmt.Errorf("leasepact: no call %q", r.Call)
}

// first is the recorded query value of name, its {param} the state's example.
func first(op contracts.Operation, name string) string {
	if v := op.Query[name]; len(v) > 0 {
		return op.Example(v[0])
	}
	return ""
}

// firstOr is first, or def when the recording has no such query value.
func firstOr(op contracts.Operation, name, def string) string {
	if v := first(op, name); v != "" {
		return v
	}
	return def
}

// bearer sends the recorded authorization as it is. The mock server is no
// platform host, so the httpx client would send no bearer there.
type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if b != "" {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", string(b))
	}
	return http.DefaultTransport.RoundTrip(r)
}

// without is list with every v left out.
func without(list []string, v string) []string {
	out := make([]string, 0, len(list))
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}
