package leasepact

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qits.wohlben.eu/qits-integrations-golib/contracts"
)

// masters is qits-system's golden masters, as copied into testdata.
func masters(t *testing.T) (string, *contracts.GoldenMasters) {
	t.Helper()
	dir, err := filepath.Abs("../testdata/golden-masters/qits-system")
	if err != nil {
		t.Fatal(err)
	}
	return dir, contracts.MustReadGoldenMasters(t, os.DirFS(dir), Provider)
}

// consumerRepo makes a consumer's repository in a temporary directory and
// moves into it: a go.mod that requires this library, a release.yml that
// declares the pact with qits-system, and a main.go that uses leases.New.
func consumerRepo(t *testing.T, name string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		".git/HEAD":                "ref: refs/heads/main\n",
		"go.mod":                   "module example.com/" + name + "\n\ngo 1.27.0\n\nrequire example.com/" + Module + " v0.20261207.120000\n",
		".config/qits/release.yml": "archetype: go-service\ncontracts:\n  pacts:\n    " + Provider + ": { packages: [maven] }\n",
		"main.go":                  "package main\n\nimport \"example.com/" + Module + "/leases\"\n\nfunc main() { _, _ = leases.New(leases.Options{}) }\n",
	}
	for path, content := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	return root
}

var (
	start     = contracts.OnOperation("ensureWorkspaceContainer")
	stop      = contracts.OnOperation("stopWorkspaceContainer")
	remove    = contracts.OnOperation("deleteWorkspaceContainer")
	reconcile = contracts.OnSchedule("TargetLeaseEvents.reconcile")
	sweep     = contracts.OnSchedule("StaleResolverSweep.sweep")
	logins    = contracts.OnSchedule("TargetLoginEvents.reconcile")
	create    = contracts.OnOperation("createWorkspace")
	adhoc     = contracts.OnOperation("runAdhocAgent")
)

// The three tenants' pacts: every call of the leases client, in the states
// qits-system records for each, made through the real client against a pact
// mock server. The pacts the kit writes are committed in testdata/pacts;
// QITS_GOLDEN_UPDATE=true rewrites them.
func TestTheTenantsPacts(t *testing.T) {
	tenants := []struct {
		consumer string
		rows     []Row
	}{
		{"qits-workspaces-goservice", []Row{
			{Trigger: start, State: QueuedWorkspaceLease, Call: CreateLease},
			{Trigger: start, State: QueuedWorkspaceLease, Call: GetLease},
			{Trigger: start, State: DeclaredTarget, Call: ListTargets, Reads: []string{"$[*].id", "$[*].name", "$[*].hostname", "$[*].engineId"}},
			{Trigger: reconcile, State: QueuedWorkspaceLease, Call: ListLeases},
			{Trigger: reconcile, State: RunningWorkspaceLease, Call: GetLease},
			{Trigger: reconcile, State: RunningWorkspaceLease, Call: ListLeases},
			{Trigger: stop, State: QueuedWorkspaceLease, Call: EndLease, Reason: "stop-container by alice"},
			{Trigger: stop, State: RunningWorkspaceLease, Call: EndLease, Reason: "stop-container by alice"},
			{Trigger: sweep, State: RunningWorkspaceLease, Call: ListLeases},
			{Trigger: sweep, State: RunningWorkspaceLease, Call: RefreshLease},
			{Trigger: remove, State: UnusedWorkspaceWorkVolume, Call: PurgeWorkVolume},
			{Trigger: logins, State: DeclaredTarget, Call: ListTargets},
			{Trigger: create, State: ConnectedTargetWithLeases, Call: TargetCapacity},
			// qits-4385: a lease and a work volume that are not there, known by their codes.
			{Trigger: reconcile, State: NoSuchLease, Call: GetLease},
			{Trigger: stop, State: NoSuchLease, Call: EndLease, Reason: "stop-container by alice"},
			{Trigger: remove, State: NoSuchWorkVolume, Call: PurgeWorkVolume},
			// qits-4754: a workspace on its person's own machine.
			{Trigger: start, State: QueuedAdhocLease, Call: CreateLease, Variant: "adhoc"},
			{Trigger: reconcile, State: RunningAdhocLease, Call: GetLease, Variant: "adhoc", Reads: []string{"id", "state", "holder", "host"}},
			{Trigger: stop, State: QueuedAdhocLease, Call: EndLease, Variant: "unclaimed"},
			{Trigger: stop, State: RunningAdhocLease, Call: EndLease, Variant: "claimed"},
		}},
		// qits-4754: the holder's CLI.
		{"qits-platform-access-monorepo", []Row{
			{Trigger: adhoc, State: UnclaimedAdhocLeaseOfTheCaller, Call: ClaimLease},
			{Trigger: adhoc, State: ClaimedAdhocLeaseOfTheCaller, Call: ClaimLease, Variant: "again"},
			{Trigger: adhoc, State: AdhocLeaseOfTheCallerClaimedElsewhere, Call: ClaimLease, Variant: "elsewhere"},
			{Trigger: adhoc, State: EndedAdhocLeaseOfTheCaller, Call: ClaimLease, Variant: "ended"},
			{Trigger: adhoc, State: ClaimedAdhocLeaseOfTheCaller, Call: ReportLease},
			{Trigger: adhoc, State: UnclaimedAdhocLeaseOfTheCaller, Call: ReportLease, Variant: "unclaimed"},
			{Trigger: adhoc, State: EndingAdhocLeaseOfTheCaller, Call: ReportLease, Variant: "ending"},
			{Trigger: adhoc, State: EndedAdhocLeaseOfTheCaller, Call: ReportLease, Variant: "ended"},
		}},
		{"qits-projects-goservice", []Row{
			{Trigger: contracts.OnOperation("startDesk"), State: "a queued desk lease", Call: CreateLease},
			{Trigger: contracts.OnOperation("startDesk"), State: "a queued desk lease", Call: GetLease},
			{Trigger: contracts.OnSchedule("TargetLeaseEvents.reconcile"), State: "a running desk lease", Call: ListLeases},
			{Trigger: contracts.OnOperation("rollDesk"), State: "a queued desk lease", Call: ReplaceLeaseSpec},
			{Trigger: contracts.OnOperation("stopDesk"), State: "a running desk lease", Call: EndLease},
			{Trigger: contracts.OnOperation("deleteDesk"), State: "an unused desk work volume", Call: PurgeWorkVolume},
		}},
		// qits-3371: a release request holds its volume, leases MB for a build and none for a checkout.
		{"qits-release-service", []Row{
			{Trigger: contracts.OnEvent("ReleaseRequestOpened"), State: TargetOfferingReleaseMemory, Call: HoldWorkVolume},
			{Trigger: contracts.OnEvent("ReleaseRequestOpened"), State: HeldReleaseWorkVolume, Call: HoldWorkVolume},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: QueuedReleaseLease, Call: CreateLease},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLease, Call: GetLease},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLease, Call: EndLease},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLease, Call: TargetCapacity},
			{Trigger: contracts.OnEvent("ReleaseRequestEnded"), State: HeldReleaseWorkVolume, Call: PurgeWorkVolume},
			// qits-3408: the step's log page by page, and an exited step the OOM killer stopped.
			{Trigger: contracts.OnSchedule("ReleaseSteps.followLog"), State: ExitedReleaseLease, Call: LeaseLogPage},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: ExitedReleaseLease, Call: GetLease,
				Reads: []string{"id", "state", "exitCode", "oomKilled"}},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: ExitedReleaseLease, Call: EndLease,
				Reads: []string{"id", "state", "exitCode", "oomKilled"}},
			// qits-3601: a request's steps as commands in one container, its memory resized in place,
			// and the standing preparer every request's preparation runs in.
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLease, Call: StartLeaseExec},
			// the same start again, with its key: the command it made, 200
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: ReleaseLeaseRunningACommand, Call: StartLeaseExec},
			// qits-3545: a command is looked up by its key, never by listing the lease's every command
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: ReleaseLeaseRunningACommandAfterAnEndedOne, Call: ListLeaseExecs},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: ReleaseLeaseRunningACommand, Call: GetLeaseExec},
			{Trigger: contracts.OnEvent("ReleaseRequestEnded"), State: ReleaseLeaseRunningACommand, Call: CancelLeaseExec},
			{Trigger: contracts.OnSchedule("ReleaseSteps.followLog"), State: ReleaseLeaseRunningACommand, Call: LeaseExecLogPage},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLease, Call: ResizeLeaseMemory, Variant: "shrink"},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: ReleaseLeaseRunningACommand, Call: ResizeLeaseMemory, Variant: "grow"},
			{Trigger: contracts.OnSchedule("ReleasePreparer.keep"), State: StandingReleasePreparer, Call: PutReleasePreparer},
			{Trigger: contracts.OnSchedule("ReleasePreparer.keep"), State: StandingReleasePreparer, Call: GetReleasePreparer},
			{Trigger: contracts.OnOperation("stopReleasePreparer"), State: StandingReleasePreparer, Call: DeleteReleasePreparer},
			// qits-3510: a request's own lease mounts its git store read-only, and its
			// commands take their secrets as files.
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLeaseWithReadOnlyGitStore, Call: CreateLease},
			{Trigger: contracts.OnSchedule("ReleaseSteps.run"), State: RunningReleaseLeaseWithReadOnlyGitStore, Call: StartLeaseExec},
		}},
	}
	dir, _ := masters(t)
	expected, err := filepath.Abs("testdata/pacts")
	if err != nil {
		t.Fatal(err)
	}
	update := contracts.Updating()
	for _, tenant := range tenants {
		t.Run(tenant.consumer, func(t *testing.T) {
			root := consumerRepo(t, tenant.consumer)
			p := Pact(t, os.DirFS(dir), tenant.rows...)
			if p.Consumer != tenant.consumer || p.Provider != Provider || p.Via == nil ||
				p.Via.Repository != Module || p.Via.Version != "v0.20261207.120000" {
				t.Fatalf("pact = %+v, via %+v", p, p.Via)
			}
			committed := filepath.Join(expected, p.File())
			if !update {
				raw, err := os.ReadFile(committed)
				if err != nil {
					t.Fatalf("%s is not committed: run with %s=true and review it", committed, contracts.UpdateEnv)
				}
				writeFile(t, filepath.Join(root, contracts.PactsDir, p.File()), raw)
			}
			p.Run(t)
			if t.Failed() {
				return
			}
			if update {
				raw, err := os.ReadFile(filepath.Join(root, contracts.PactsDir, p.File()))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, committed, raw)
			}

			calls := map[Call]bool{}
			for _, r := range tenant.rows {
				calls[r.Call] = true
			}
			var named []Call
			for c := range calls {
				named = append(named, c)
			}
			saved := contracts.Libraries
			t.Cleanup(func() { contracts.Libraries = saved })
			contracts.Libraries = append(append([]contracts.Library(nil), saved...), Library(named...))
			contracts.Guard(t, contracts.GuardOptions{Pacts: []contracts.ConsumerPact{p}})
		})
	}
}

func writeFile(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The workspaces pact binds what the owner reads, and sends the recorded
// request through the client's own types.
func TestTheWorkspacesPactSendsTheRecordedRequest(t *testing.T) {
	raw, err := os.ReadFile("testdata/pacts/qits-workspaces-goservice_qits-system-golib_qits-system-service.json")
	if err != nil {
		t.Fatal(err)
	}
	var pact struct {
		Interactions []struct {
			Description string `json:"description"`
			Request     struct {
				Method  string              `json:"method"`
				Path    any                 `json:"path"`
				Query   map[string][]string `json:"query"`
				Headers map[string]any      `json:"headers"`
				Body    struct {
					Content map[string]any `json:"content"`
				} `json:"body"`
			} `json:"request"`
		} `json:"interactions"`
	}
	if err := json.Unmarshal(raw, &pact); err != nil {
		t.Fatal(err)
	}
	if len(pact.Interactions) != 20 {
		t.Fatalf("%d interactions", len(pact.Interactions))
	}
	for _, i := range pact.Interactions {
		switch i.Description {
		case "ensureWorkspaceContainer: createLease":
			b := i.Request.Body.Content
			if i.Request.Method != "POST" || b["slotType"] != "WORKSPACE" || b["workKey"] != "ws-18" || b["spec"] == nil {
				t.Errorf("create = %+v", i.Request)
			}
			if _, ok := i.Request.Headers["Authorization"]; !ok {
				t.Error("the create sends no bearer")
			}
		case "stopWorkspaceContainer: endLease":
			if q := i.Request.Query["reason"]; len(q) != 1 || q[0] != "stop-container by alice" {
				t.Errorf("end query = %v", i.Request.Query)
			}
		case "TargetLoginEvents.reconcile: listTargets":
			if _, ok := i.Request.Headers["Authorization"]; ok {
				t.Error("qits-system recorded no bearer for the target list, and the pact sends one")
			}
		}
	}
}

// A row that cannot be built says why.
func TestARowThatCannotBeBuiltSaysWhy(t *testing.T) {
	_, g := masters(t)
	for name, tc := range map[string]struct {
		rows []Row
		want string
	}{
		"no rows":           {nil, "needs rows"},
		"no such call":      {[]Row{{Trigger: start, State: QueuedWorkspaceLease, Call: "leaseLogs"}}, "no call of the leases client"},
		"no trigger":        {[]Row{{State: QueuedWorkspaceLease, Call: GetLease}}, "has no trigger"},
		"a state not there": {[]Row{{Trigger: start, State: "no such state", Call: GetLease}}, "needs provider state 'no such state'"},
		"a call not there":  {[]Row{{Trigger: start, State: DeclaredTarget, Call: GetLease}}, "records the state without the operation"},
		"a reason on a get": {[]Row{{Trigger: start, State: QueuedWorkspaceLease, Call: GetLease, Reason: "x"}}, "only endLease does"},
	} {
		if _, err := goldenRows(g, tc.rows); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	rows, err := goldenRows(g, []Row{
		{Trigger: start, State: DeclaredTarget, Call: ListTargets},
		{Trigger: stop, State: QueuedWorkspaceLease, Call: EndLease, Reason: strings.Repeat("r", 600), Reads: []string{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].RequestHeaders != nil || len(rows[0].Consumes) != len(DefaultReads(ListTargets)) {
		t.Errorf("targets row = %+v", rows[0])
	}
	if rows[1].RequestHeaders["Authorization"] != "{authorization}" || len(rows[1].Query["reason"]) != 500 || len(rows[1].Consumes) != 0 {
		t.Errorf("end row = %+v", rows[1])
	}
}

// A refusal's code is bound to the recorded value: the client acts on it.
func TestARefusalIsBoundByItsCode(t *testing.T) {
	_, g := masters(t)
	rows, err := goldenRows(g, []Row{
		{Trigger: start, State: NoSuchLease, Call: GetLease},
		{Trigger: stop, State: NoSuchLease, Call: EndLease, Reason: "stop-container by alice"},
		{Trigger: remove, State: NoSuchWorkVolume, Call: PurgeWorkVolume},
		{Trigger: remove, State: NoSuchWorkVolume, Call: PurgeWorkVolume, Reads: []string{}},
		{Trigger: start, State: QueuedWorkspaceLease, Call: GetLease},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range rows[:3] {
		if strings.Join(row.Consumes, " ") != "code message" || strings.Join(row.Exact, " ") != "code" {
			t.Errorf("refusal %d binds %v, exactly %v", i, row.Consumes, row.Exact)
		}
	}
	if len(rows[3].Consumes) != 0 || rows[3].Exact != nil || rows[4].Exact != nil {
		t.Errorf("a status alone binds %v, exactly %v; a success exactly %v", rows[3].Consumes, rows[3].Exact, rows[4].Exact)
	}
}

func TestDefaultReads(t *testing.T) {
	for _, c := range []Call{CreateLease, GetLease, EndLease, RefreshLease, ReplaceLeaseSpec} {
		if r := DefaultReads(c); len(r) == 0 || r[0] != "id" {
			t.Errorf("%s reads %v", c, r)
		}
	}
	if r := DefaultReads(ListLeases); r[0] != "$[*].id" {
		t.Errorf("list reads %v", r)
	}
	if r := DefaultReads(PurgeWorkVolume); r == nil || len(r) != 0 {
		t.Errorf("purge reads %v", r)
	}
	if r := DefaultReads(LeaseLogPage); strings.Join(r, " ") != "leaseId text truncated next" {
		t.Errorf("log page reads %v", r)
	}
}

func TestLibrary(t *testing.T) {
	l := Library(CreateLease, EndLease)
	if l.Name != "leases.New" || l.Import != "qits-system-golib/leases" || l.Provider != Provider ||
		strings.Join(l.Operations, ",") != "createLease,endLease" || l.Exempt != "" {
		t.Fatalf("library = %+v", l)
	}
}

// The probe holds the client's outcome to the recorded status.
func TestTheProbeHoldsTheOutcomeToTheRecordedStatus(t *testing.T) {
	lease := `{"id":"00000000-0000-4000-8000-000000000002","state":"RUNNING"}`
	other := `{"id":"00000000-0000-4000-8000-00000000000f","state":"RUNNING"}`
	params := map[string]string{"leaseId": "00000000-0000-4000-8000-000000000002", "workKey": "ws-17", "authorization": "Bearer t"}
	for name, tc := range map[string]struct {
		call     Call
		recorded int
		status   int
		body     string
		ok       bool
	}{
		"a read found":                   {GetLease, 200, 200, lease, true},
		"a read of another lease":        {GetLease, 200, 200, other, false},
		"a recorded 404, not found":      {GetLease, 404, 404, `{"code":"NO_SUCH_LEASE"}`, true},
		"a recorded 404, not named":      {GetLease, 404, 404, ``, false},
		"a recorded 404, found":          {GetLease, 404, 200, lease, false},
		"a recorded 404, refused":        {EndLease, 404, 500, ``, false},
		"a purge not found where found":  {PurgeWorkVolume, 202, 404, ``, false},
		"a recorded 409, refused":        {RefreshLease, 409, 409, `{"code":"LEASE_NOT_RUNNING"}`, true},
		"a recorded 409, another status": {RefreshLease, 409, 400, ``, false},
		"a recorded 409, passed":         {RefreshLease, 409, 200, lease, false},
		"a recorded 404 of a refresh":    {RefreshLease, 404, 404, ``, true},
		"a success refused":              {ListTargets, 200, 503, ``, false},
		"a success":                      {ListTargets, 200, 200, `[]`, true},
		"a capacity":                     {TargetCapacity, 200, 200, `{"grantable":1}`, true},
		"a log page":                     {LeaseLogPage, 200, 200, `{"leaseId":"00000000-0000-4000-8000-000000000002","text":""}`, true},
		"a log page of another lease":    {LeaseLogPage, 200, 200, `{"leaseId":"00000000-0000-4000-8000-00000000000f","text":""}`, false},
		"a recorded 409 of a log page":   {LeaseLogPage, 409, 409, `{"code":"NOT_A_RELEASE_LEASE"}`, true},
		"a recorded 404 of a log page":   {LeaseLogPage, 404, 404, ``, true},
		"a log page refused":             {LeaseLogPage, 200, 404, ``, false},
	} {
		var auth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth = r.Header.Get("Authorization")
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		op := contracts.Operation{State: "s", Params: params, OperationID: string(tc.call), Status: tc.recorded, Query: map[string][]string{}}
		err := caller(Row{Call: tc.call})(context.Background(), srv.URL, op)
		srv.Close()
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
		}
		if auth != "Bearer t" {
			t.Errorf("%s: Authorization = %q", name, auth)
		}
	}
	bad := contracts.Operation{State: "s", Params: params, Status: 201, Body: json.RawMessage(`[1]`)}
	if err := caller(Row{Call: CreateLease})(context.Background(), "http://127.0.0.1:1", bad); err == nil || !strings.Contains(err.Error(), "no CreateLease") {
		t.Errorf("a bad recorded create: %v", err)
	}
	bad.Status = 200
	if err := caller(Row{Call: ReplaceLeaseSpec})(context.Background(), "http://127.0.0.1:1", bad); err == nil || !strings.Contains(err.Error(), "no LeaseSpec") {
		t.Errorf("a bad recorded spec: %v", err)
	}
	for call, want := range map[Call]string{ClaimLease: "no Claim", ReportLease: "no Report"} {
		if err := caller(Row{Call: call})(context.Background(), "http://127.0.0.1:1", bad); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a bad recorded %s: %v", call, err)
		}
	}
	if err := caller(Row{Call: "leaseLogs"})(context.Background(), "http://127.0.0.1:1", bad); err == nil {
		t.Error("an unknown call passed")
	}
	if err := caller(Row{Call: GetLease})(context.Background(), "not a url", bad); err == nil {
		t.Error("a bad mock address passed")
	}
}

// A row that sends its own reason does not hold qits-system to the recorded
// detail: qits-system answers the sent reason there.
func TestARowWithAReasonDoesNotBindTheDetail(t *testing.T) {
	_, g := masters(t)
	rows, err := goldenRows(g, []Row{
		{Trigger: stop, State: RunningWorkspaceLease, Call: EndLease, Reason: "stop-container by alice"},
		{Trigger: stop, State: RunningWorkspaceLease, Call: EndLease},
	})
	if err != nil {
		t.Fatal(err)
	}
	has := func(list []string, v string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}
	if has(rows[0].Consumes, "detail") {
		t.Errorf("the row with a reason binds detail: %v", rows[0].Consumes)
	}
	if !has(rows[0].Consumes, "state") || !has(rows[1].Consumes, "detail") {
		t.Errorf("reads: with a reason %v, without %v", rows[0].Consumes, rows[1].Consumes)
	}
}
