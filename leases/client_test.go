package leases

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"qits.wohlben.eu/qits-integrations-golib/httpx"
)

// recordedAnswer is a file of qits-system's golden masters.
func recordedAnswer(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile("../testdata/golden-masters/qits-system/golden-masters/" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// seen is one request the fake qits-system received.
type seen struct {
	method, path, query, body string
	header                    http.Header
}

// fake is a qits-system that answers status and body to every request.
func fake(t *testing.T, status int, body string) (*Client, *[]seen) {
	t.Helper()
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, string(raw), r.Header.Clone()})
		if body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{URL: srv.URL, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

// unreachable is a client for a qits-system that does not answer.
func unreachable(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c, err := New(Options{URL: url, Client: &http.Client{Timeout: 2 * time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const leaseID = "00000000-0000-4000-8000-000000000002"

// apiCall is one client method with the request it must send and the
// success it expects.
type apiCall struct {
	name     string
	method   string
	path     string
	query    string
	body     string // the JSON the request carries; "" for none
	status   int    // qits-system's success status
	answer   string // qits-system's success answer
	optional bool   // a 404 is found = false, not a refusal
	missing  string // what qits-system's 404 says; "" is the lease's
	run      func(ctx context.Context, c *Client) (found bool, err error)
}

func calls(t *testing.T) []apiCall {
	pids := int64(4096)
	return []apiCall{
		{
			name: "CreateLease", method: "POST", path: "/system/api/leases", status: 201,
			body:   `{"slotType":"WORKSPACE","ownerRef":"18","workKey":"ws-18","priority":0,"spec":{"image":"registry/qits/workspace:1","env":{"QITS_TOKEN":"t"},"user":"1000","limits":{"memory":"8g","pidsLimit":4096}}}`,
			answer: recordedAnswer(t, "a-queued-workspace-lease/createLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.CreateLease(ctx, CreateLease{
					SlotType: SlotWorkspace, OwnerRef: "18", WorkKey: "ws-18",
					Spec: LeaseSpec{Image: "registry/qits/workspace:1", Env: map[string]string{"QITS_TOKEN": "t"}, User: "1000",
						Limits: &Limits{Memory: "8g", PidsLimit: &pids}},
				})
				return err == nil && l.ID != "", err
			},
		},
		{
			name: "ListLeases", method: "GET", path: "/system/api/leases", query: "slotType=WORKSPACE&state=RUNNING&targetId=t1", status: 200,
			answer: recordedAnswer(t, "a-running-workspace-lease/listLeases.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.ListLeases(ctx, ListFilter{State: StateRunning, SlotType: SlotWorkspace, TargetID: "t1"})
				return len(l) == 1, err
			},
		},
		{
			name: "GetLease", method: "GET", path: "/system/api/leases/" + leaseID, status: 200, optional: true,
			answer: recordedAnswer(t, "a-running-workspace-lease/getLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, found, err := c.GetLease(ctx, leaseID)
				return found && l.ID == leaseID, err
			},
		},
		{
			name: "EndLease", method: "DELETE", path: "/system/api/leases/" + leaseID, query: "reason=stop-container+by+alice", status: 200, optional: true,
			answer: recordedAnswer(t, "a-running-workspace-lease/endLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, found, err := c.EndLease(ctx, leaseID, "stop-container by alice")
				return found && l.ID == leaseID, err
			},
		},
		{
			name: "SetLeasePriority", method: "PUT", path: "/system/api/leases/" + leaseID + "/priority", status: 200, optional: true,
			body:   `{"priority":5}`,
			answer: recordedAnswer(t, "a-running-workspace-lease/getLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, found, err := c.SetLeasePriority(ctx, leaseID, 5)
				return found && l.ID == leaseID, err
			},
		},
		{
			name: "RefreshLease", method: "POST", path: "/system/api/leases/" + leaseID + "/refresh", status: 200,
			answer: recordedAnswer(t, "a-running-workspace-lease/refreshLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.RefreshLease(ctx, leaseID)
				return l.Generation == 1, err
			},
		},
		{
			name: "ReplaceLeaseSpec", method: "PUT", path: "/system/api/leases/" + leaseID + "/spec", status: 200,
			body:   `{"spec":{"image":"registry/qits/workspace:2"}}`,
			answer: recordedAnswer(t, "a-running-workspace-lease/replaceLeaseSpec.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.ReplaceLeaseSpec(ctx, leaseID, LeaseSpec{Image: "registry/qits/workspace:2"})
				return l.ID == leaseID, err
			},
		},
		{
			name: "CreateAdhocLease", method: "POST", path: "/system/api/leases", status: 201,
			body:   `{"slotType":"ADHOC","ownerRef":"18","workKey":"ws-18","priority":0,"spec":{"image":"registry/qits/workspace:1"},"holder":"contract-holder"}`,
			answer: recordedAnswer(t, "a-queued-adhoc-lease/createLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.CreateLease(ctx, CreateLease{
					SlotType: SlotAdhoc, OwnerRef: "18", WorkKey: "ws-18", Holder: "contract-holder",
					Spec: LeaseSpec{Image: "registry/qits/workspace:1"},
				})
				return l.SlotType == SlotAdhoc && l.State == StateQueued && l.Holder == "contract-holder" && l.Host == "" && l.Spec == nil, err
			},
		},
		{
			name: "ClaimLease", method: "POST", path: "/system/api/leases/" + leaseID + "/claim", status: 200,
			body:   `{"claimant":"contract-cli","host":"laptop"}`,
			answer: recordedAnswer(t, "an-unclaimed-adhoc-lease-of-the-caller/claimLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				got, err := c.ClaimLease(ctx, leaseID, Claim{Claimant: "contract-cli", Host: "laptop"})
				return got.Lease.State == StateGranted && got.Lease.Host == "laptop" && got.Lease.Spec == nil &&
					got.Spec.Env["QITS_TOKEN"] == "qits_tok_lease" && got.Spec.Limits.Memory == "4g", err
			},
		},
		{
			name: "ReportLease", method: "POST", path: "/system/api/leases/" + leaseID + "/report", status: 200,
			body:   `{"claimant":"contract-cli","state":"RUNNING"}`,
			answer: recordedAnswer(t, "a-claimed-adhoc-lease-of-the-caller/reportLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.ReportLease(ctx, leaseID, Report{Claimant: "contract-cli", State: StateRunning})
				return l.State == StateRunning && l.Host == "laptop", err
			},
		},
		{
			name: "PurgeWorkVolume", method: "DELETE", path: "/system/api/work-volumes/ws-17", status: 202, optional: true,
			missing: "No work volume ws-17",
			answer:  recordedAnswer(t, "an-unused-workspace-work-volume/purgeWorkVolume.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				v, found, err := c.PurgeWorkVolume(ctx, "ws-17")
				return found && v.VolumeName != "", err
			},
		},
		{
			name: "CreateReleaseLease", method: "POST", path: "/system/api/leases", status: 201,
			body:   `{"slotType":"RELEASE","ownerRef":"rr-1-build","workKey":"rel-rr-1","priority":0,"spec":{"image":"registry/qits/build-images/maven:1"},"releaseMemory":4000}`,
			answer: recordedAnswer(t, "a-running-release-lease/getLease.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.CreateLease(ctx, CreateLease{
					SlotType: SlotRelease, OwnerRef: "rr-1-build", WorkKey: "rel-rr-1",
					Spec: LeaseSpec{Image: "registry/qits/build-images/maven:1"}, ReleaseMemory: ReleaseMB(4000),
				})
				return err == nil && l.ReleaseMemory != nil && *l.ReleaseMemory == 4000, err
			},
		},
		{
			name: "HoldWorkVolume", method: "PUT", path: "/system/api/work-volumes/rel-rr-1", status: 201,
			answer: recordedAnswer(t, "a-target-offering-release-memory/holdWorkVolume.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				v, created, err := c.HoldWorkVolume(ctx, "rel-rr-1")
				return created && v.VolumeName != "" && v.PurgeRequestedAt == nil, err
			},
		},
		{
			name: "HoldWorkVolumeOn", method: "PUT", path: "/system/api/work-volumes/rel-rr-1", query: "targetId=t-1", status: 201,
			answer: recordedAnswer(t, "a-target-offering-release-memory/holdWorkVolume.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				v, created, err := c.HoldWorkVolumeOn(ctx, "rel-rr-1", "t-1")
				return created && v.VolumeName != "", err
			},
		},
		{
			name: "ForceWorkVolumeOn", method: "PUT", path: "/system/api/work-volumes/rel-rr-1", query: "force=true&targetId=t-1", status: 201,
			answer: recordedAnswer(t, "a-target-offering-release-memory/holdWorkVolume.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				v, created, err := c.ForceWorkVolumeOn(ctx, "rel-rr-1", "t-1")
				return created && v.VolumeName != "", err
			},
		},
		{
			name: "LeaseLogPage", method: "GET", path: "/system/api/leases/" + leaseID + "/log-page", query: "after=2026-01-01T00%3A00%3A00Z", status: 200,
			answer: recordedAnswer(t, "an-exited-release-lease/leaseLogPage.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				p, err := c.LeaseLogPage(ctx, leaseID, "2026-01-01T00:00:00Z")
				return p.LeaseID == leaseID && p.Text != "" && p.Next != "", err
			},
		},
		{
			name: "ListTargets", method: "GET", path: "/system/api/targets", status: 200,
			answer: recordedAnswer(t, "a-declared-target/listTargets.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				l, err := c.ListTargets(ctx)
				return len(l) == 1, err
			},
		},
		{
			name: "TargetCapacity", method: "GET", path: "/system/api/targets/capacity", query: "slotType=WORKSPACE", status: 200,
			answer: recordedAnswer(t, "a-connected-target-with-leases/getTargetCapacity.json"),
			run: func(ctx context.Context, c *Client) (bool, error) {
				capacity, err := c.TargetCapacity(ctx, SlotWorkspace)
				return capacity.Grantable == 4, err
			},
		},
	}
}

// Every call, in every answer class the Java owners tell apart: found,
// refused (with and without a code), not found, unreachable, and a success
// answer that cannot be read.
func TestEveryCallInEveryAnswerClass(t *testing.T) {
	for _, call := range calls(t) {
		t.Run(call.name, func(t *testing.T) {
			t.Run("found", func(t *testing.T) {
				c, got := fake(t, call.status, call.answer)
				found, err := call.run(t.Context(), c)
				if err != nil || !found {
					t.Fatalf("found = %v, err = %v", found, err)
				}
				if len(*got) != 1 {
					t.Fatalf("%d requests", len(*got))
				}
				r := (*got)[0]
				if r.method != call.method || r.path != call.path || r.query != call.query {
					t.Errorf("request = %s %s?%s, want %s %s?%s", r.method, r.path, r.query, call.method, call.path, call.query)
				}
				if r.header.Get("Accept") != "application/json" {
					t.Errorf("Accept = %q", r.header.Get("Accept"))
				}
				if call.body == "" {
					if r.body != "" || r.header.Get("Content-Type") != "" {
						t.Errorf("a request without a body sent %q (%s)", r.body, r.header.Get("Content-Type"))
					}
				} else {
					if r.body != call.body {
						t.Errorf("body = %s\nwant   %s", r.body, call.body)
					}
					if r.header.Get("Content-Type") != "application/json" {
						t.Errorf("Content-Type = %q", r.header.Get("Content-Type"))
					}
				}
			})
			t.Run("refused", func(t *testing.T) {
				for _, answer := range []struct {
					status    int
					body      string
					code, msg string
					permanent bool
				}{
					{409, `{"code":"LEASE_EXISTS","message":"held"}`, CodeLeaseExists, "held", false},
					{403, `{"code":"NOT_YOUR_LEASE","message":"another's"}`, CodeNotYourLease, "another's", true},
					{400, `{"code":null,"message":"A lease needs an ownerRef"}`, "", "A lease needs an ownerRef", true},
					{503, `upstream down`, "", "", false},
					{500, ``, "", "", false},
				} {
					c, _ := fake(t, answer.status, answer.body)
					found, err := call.run(t.Context(), c)
					r, ok := AsRefused(err)
					if found || !ok {
						t.Fatalf("%d: found = %v, err = %v", answer.status, found, err)
					}
					if r.Status != answer.status || r.Code != answer.code || r.Message != answer.msg || r.Permanent() != answer.permanent || r.Unreachable() {
						t.Errorf("%d: refusal = %+v, permanent %v", answer.status, r, r.Permanent())
					}
					if answer.code != "" && !HasCode(err, answer.code) {
						t.Errorf("%d: HasCode(%s) = false", answer.status, answer.code)
					}
				}
			})
			t.Run("not found", func(t *testing.T) {
				missing := call.missing
				if missing == "" {
					missing = "No lease " + leaseID
				}
				c, _ := fake(t, 404, `{"code":null,"message":"`+missing+`"}`)
				found, err := call.run(t.Context(), c)
				if found {
					t.Fatal("found")
				}
				if call.optional {
					if err != nil {
						t.Fatalf("a 404 is no lease, not a failure: %v", err)
					}
					return
				}
				if r, ok := AsRefused(err); !ok || r.Status != 404 || !r.Permanent() {
					t.Fatalf("err = %v", err)
				}
			})
			t.Run("unreachable", func(t *testing.T) {
				found, err := call.run(t.Context(), unreachable(t))
				r, ok := AsRefused(err)
				if found || !ok || !r.Unreachable() || r.Permanent() || r.Err == nil {
					t.Fatalf("found = %v, err = %#v", found, err)
				}
				if !strings.Contains(err.Error(), "could not be asked to") {
					t.Errorf("message = %s", err)
				}
			})
			t.Run("unreadable", func(t *testing.T) {
				c, _ := fake(t, call.status, `{"id": [`)
				found, err := call.run(t.Context(), c)
				r, ok := AsRefused(err)
				if found || !ok || r.Status != call.status || r.Err == nil || r.Unreachable() {
					t.Fatalf("found = %v, err = %v", found, err)
				}
			})
		})
	}
}

// A read, an end and a purge answer found = false only for a 404 that names the
// thing as missing: by its code, or, from a qits-system that sends none, by
// its exact sentence. A caller ends what it holds on that answer, so any other
// 404 (a wrong path's, a proxy's) is a refusal (qits-4385).
func TestOnlyA404ThatNamesTheThingIsNotFound(t *testing.T) {
	type get = func(context.Context, *Client) (bool, error)
	purge := get(func(ctx context.Context, c *Client) (bool, error) {
		_, found, err := c.PurgeWorkVolume(ctx, "ws-17")
		return found, err
	})
	for name, tc := range map[string]struct {
		run                    get
		code, sentence, others string
	}{
		"GetLease": {func(ctx context.Context, c *Client) (bool, error) {
			_, found, err := c.GetLease(ctx, leaseID)
			return found, err
		}, CodeNoSuchLease, "No lease " + leaseID, CodeNoSuchWorkVolume},
		"EndLease": {func(ctx context.Context, c *Client) (bool, error) {
			_, found, err := c.EndLease(ctx, leaseID, "done")
			return found, err
		}, CodeNoSuchLease, "No lease " + leaseID, CodeNoSuchWorkVolume},
		"PurgeWorkVolume": {purge, CodeNoSuchWorkVolume, "No work volume ws-17", CodeNoSuchLease},
	} {
		for _, body := range []string{
			`{"code":"` + tc.code + `","message":"` + tc.sentence + `"}`,
			`{"code":"` + tc.code + `","message":"reworded"}`,
			`{"code":"` + tc.code + `"}`,
			`{"code":null,"message":"` + tc.sentence + `"}`,
			`{"message":"` + tc.sentence + `"}`,
		} {
			c, _ := fake(t, 404, body)
			if found, err := tc.run(t.Context(), c); found || err != nil {
				t.Errorf("%s %s: found = %v, err = %v, want not found", name, body, found, err)
			}
		}
		for _, body := range []string{
			``,
			"404 page not found\n",
			`<html><body>` + tc.sentence + `</body></html>`,
			`{"message":"Not Found"}`,
			`{"message":"No lease"}`,
			`{"message":"` + tc.sentence + ` that waits or runs"}`,
			`{"message":"` + tc.sentence + `0"}`,
			`{"code":"` + tc.others + `","message":"` + tc.sentence + `"}`,
			`{"code":7,"message":"` + tc.sentence + `"}`,
		} {
			c, _ := fake(t, 404, body)
			found, err := tc.run(t.Context(), c)
			if r, ok := AsRefused(err); found || !ok || r.Status != 404 {
				t.Errorf("%s %q: found = %v, err = %v, want a refusal", name, body, found, err)
			}
		}
		c, _ := fake(t, 409, `{"code":"`+tc.code+`","message":"`+tc.sentence+`"}`)
		if _, err := tc.run(t.Context(), c); err == nil {
			t.Errorf("%s: a 409 is no missing thing", name)
		}
	}
}

// A success answer that names no lease, or holds no list, is a refusal: the
// owner cannot act on it.
func TestASuccessWithoutTheThingAskedForIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		run    func(context.Context, *Client) error
	}{
		"a create without an id": {201, `{"state":"QUEUED"}`, func(ctx context.Context, c *Client) error {
			_, err := c.CreateLease(ctx, CreateLease{SlotType: SlotWorkspace, OwnerRef: "r"})
			return err
		}},
		"a create without a body": {201, ``, func(ctx context.Context, c *Client) error {
			_, err := c.CreateLease(ctx, CreateLease{SlotType: SlotWorkspace, OwnerRef: "r"})
			return err
		}},
		"a read without an id": {200, `{}`, func(ctx context.Context, c *Client) error {
			_, _, err := c.GetLease(ctx, leaseID)
			return err
		}},
		"an end without an id": {200, `{}`, func(ctx context.Context, c *Client) error {
			_, _, err := c.EndLease(ctx, leaseID, "")
			return err
		}},
		"a refresh without an id": {200, `{}`, func(ctx context.Context, c *Client) error {
			_, err := c.RefreshLease(ctx, leaseID)
			return err
		}},
		"a roll without an id": {200, `{}`, func(ctx context.Context, c *Client) error {
			_, err := c.ReplaceLeaseSpec(ctx, leaseID, LeaseSpec{Image: "i"})
			return err
		}},
		"a lease list that is null": {200, `null`, func(ctx context.Context, c *Client) error {
			_, err := c.ListLeases(ctx, ListFilter{})
			return err
		}},
		"a target list without a body": {200, ``, func(ctx context.Context, c *Client) error {
			_, err := c.ListTargets(ctx)
			return err
		}},
		"a 204 nobody promised": {204, ``, func(ctx context.Context, c *Client) error {
			_, err := c.RefreshLease(ctx, leaseID)
			return err
		}},
	} {
		c, _ := fake(t, tc.status, tc.body)
		if r, ok := AsRefused(tc.run(t.Context(), c)); !ok || r.Status != tc.status {
			t.Errorf("%s: err = %v", name, r)
		}
	}
}

// A hold of a volume already held answers 200: not created, the same volume.
// An answer that names no volume is a refusal.
func TestAHoldOfAHeldVolumeIsNotCreated(t *testing.T) {
	c, _ := fake(t, 200, recordedAnswer(t, "a-held-release-work-volume/holdWorkVolume.json"))
	v, created, err := c.HoldWorkVolume(t.Context(), "rel-rr-1")
	if err != nil || created || v.WorkKey != "rel-rr-1" || v.TargetName == "" {
		t.Fatalf("v = %+v, created = %v, err = %v", v, created, err)
	}
	for _, body := range []string{``, `{}`} {
		c, _ := fake(t, 201, body)
		if r, ok := AsRefused(func() error { _, _, err := c.HoldWorkVolume(t.Context(), "rel-rr-1"); return err }()); !ok || r.Status != 201 {
			t.Errorf("%q: err = %v", body, r)
		}
	}
	c, _ = fake(t, 409, `{"code":"NO_RELEASE_TARGET","message":"none"}`)
	if _, _, err := c.HoldWorkVolume(t.Context(), "rel-rr-1"); !HasCode(err, CodeNoReleaseTarget) {
		t.Errorf("err = %v", err)
	}
}

// qits-4022: a named hold at the target's bound is refused; a forced one
// names its target, and asks nothing without one.
func TestANamedHoldAtItsBoundIsRefusedAndAForcedOneNamesItsTarget(t *testing.T) {
	c, got := fake(t, 409, `{"code":"RELEASE_TARGET_UNAVAILABLE","message":"holds as many release requests as it builds at once"}`)
	if _, _, err := c.HoldWorkVolumeOn(t.Context(), "rel-rr-1", "t-1"); !HasCode(err, CodeReleaseTargetUnavailable) {
		t.Errorf("err = %v", err)
	}
	if _, _, err := c.ForceWorkVolumeOn(t.Context(), "rel-rr-1", ""); err == nil {
		t.Error("a forced hold without a target was asked")
	}
	if _, _, err := c.ForceWorkVolumeOn(t.Context(), "ci-1", "t-1"); !errors.Is(err, ErrNotAReleaseWorkKey) {
		t.Errorf("err = %v", err)
	}
	if n := len(*got); n != 1 {
		t.Errorf("%d calls, want the one named hold", n)
	}
}

// A RELEASE lease and target decode their release memory in MB; other
// types leave it nil.
func TestReleaseMemoryDecodesAsRecorded(t *testing.T) {
	var l Lease
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-running-release-lease/getLease.json")), &l); err != nil {
		t.Fatal(err)
	}
	if l.SlotType != SlotRelease || l.ReleaseMemory == nil || *l.ReleaseMemory != 4000 || l.Spec.Limits.Memory != "4000m" {
		t.Fatalf("lease = %+v", l)
	}
	var checkout Lease
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-queued-release-lease/createLease.json")), &checkout); err != nil {
		t.Fatal(err)
	}
	if checkout.ReleaseMemory == nil || *checkout.ReleaseMemory != 0 || checkout.Spec.Limits.Memory != "128m" {
		t.Fatalf("checkout = %+v", checkout)
	}
	var capacity Capacity
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-running-release-lease/getTargetCapacity.json")), &capacity); err != nil {
		t.Fatal(err)
	}
	if capacity.SlotType != SlotRelease || capacity.Held != 4000 || capacity.Grantable != 4000 {
		t.Fatalf("capacity = %+v", capacity)
	}
	var targets []Target
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-declared-target/listTargets.json")), &targets); err != nil {
		t.Fatal(err)
	}
	if targets[0].ReleaseMemory != nil {
		t.Fatalf("a target that offers none: %+v", targets[0].ReleaseMemory)
	}
	var offered Target
	if err := json.Unmarshal([]byte(`{"id":"t","releaseMemory":{"total":8000,"used":4000,"free":4000}}`), &offered); err != nil {
		t.Fatal(err)
	}
	if offered.ReleaseMemory == nil || *offered.ReleaseMemory != (ReleaseMemory{Total: 8000, Used: 4000, Free: 4000}) {
		t.Fatalf("target = %+v", offered)
	}
	// qits-4019: the requests it is given, as qits-system's target view writes them.
	if err := json.Unmarshal([]byte(`{"id":"t","releaseMemory":{"total":12000,"used":0,"free":12000,"requestsAtOnce":3,"provisioned":2,"requestsFree":1}}`), &offered); err != nil {
		t.Fatal(err)
	}
	if *offered.ReleaseMemory != (ReleaseMemory{Total: 12000, Free: 12000, RequestsAtOnce: 3, Provisioned: 2, RequestsFree: 1}) {
		t.Fatalf("target = %+v", offered.ReleaseMemory)
	}
	if ReleaseMB(4000) == ReleaseMB(4000) || *ReleaseMB(0) != 0 || 8000*MB != 8000<<20 {
		t.Fatal("ReleaseMB")
	}
}

// A checkout sends releaseMemory 0; any other type leaves it out.
func TestAReleaseLeaseAlwaysSendsItsMemory(t *testing.T) {
	raw, _ := json.Marshal(CreateLease{SlotType: SlotRelease, OwnerRef: "rr-1-checkout", WorkKey: "rel-rr-1", Spec: LeaseSpec{Image: "i"}, ReleaseMemory: ReleaseMB(0)})
	if want := `{"slotType":"RELEASE","ownerRef":"rr-1-checkout","workKey":"rel-rr-1","priority":0,"spec":{"image":"i"},"releaseMemory":0}`; string(raw) != want {
		t.Errorf("got %s\nwant %s", raw, want)
	}
}

// A purge answered without a body is still a purge: the Java owners read none of it.
func TestAPurgeWithoutABodyIsFound(t *testing.T) {
	c, _ := fake(t, 202, "")
	v, found, err := c.PurgeWorkVolume(t.Context(), "ws-17")
	if err != nil || !found || v != (WorkVolume{}) {
		t.Fatalf("v = %+v, found = %v, err = %v", v, found, err)
	}
}

// The lease answer decodes field for field, as qits-system recorded it. The
// recording still holds the removed "builds" member (qits-4010): an older
// qits-system answer decodes all the same.
func TestALeaseDecodesAsRecorded(t *testing.T) {
	var l Lease
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-running-workspace-lease/getLease.json")), &l); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if l.ID != leaseID || l.SlotType != SlotWorkspace || l.OwnerApp != "qits-workspaces-goservice" || l.OwnerRef != "17" ||
		l.WorkKey != "ws-17" || l.TargetID != "00000000-0000-4000-8000-000000000001" || l.State != StateRunning ||
		l.SpecHash != "spec-hash-1" || !l.RequestedAt.Equal(at) || l.GrantedAt == nil || !l.StartedAt.Equal(at) ||
		l.EndedAt != nil || l.ExitCode != nil || l.OOMKills != nil || l.Generation != 0 || l.ResolversStale ||
		l.Resolvers == nil || l.ProjectID != "" || l.Repository != "" {
		t.Fatalf("lease = %+v", l)
	}
	if l.Spec == nil || l.Spec.Image == "" || l.Spec.Env["QITS_TOKEN"] != "<redacted>" || l.Spec.Limits.Memory != "4g" {
		t.Fatalf("spec = %+v", l.Spec)
	}
	var targets []Target
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-declared-target/listTargets.json")), &targets); err != nil {
		t.Fatal(err)
	}
	tg := targets[0]
	if tg.Name != "lab" || tg.Hostname != "lab-host" || tg.EngineID != "ENGINE-LAB" || tg.SlotsTotal != 6 ||
		tg.Reservations.Workspace != 2 || tg.Maximums.Workspace != nil || tg.Login == nil || tg.Login.Claude != "PRESENT" ||
		tg.Login.Kimi != "ABSENT" || tg.Login.Agy != "UNKNOWN" || tg.Login.CheckedAt == nil || !tg.Registered || tg.Connected {
		t.Fatalf("target = %+v", tg)
	}
}

// What a create writes: empty fields left out, priority always sent.
func TestACreateLeavesOutWhatIsNotSet(t *testing.T) {
	adj := 600
	full := CreateLease{
		SlotType: SlotWorkspace, OwnerRef: "run-1", ProjectID: "p", WorkKey: "w", Priority: 3,
		Spec:        LeaseSpec{Image: "i", Env: map[string]string{"A": "1"}, User: "1001", Limits: &Limits{Memory: "4g", MemorySwap: "8g", CPUs: "2", OOMScoreAdj: &adj}},
		PinTargetID: "pin", Adopt: &Adopt{Container: "c", Volume: "v"}, AvoidTargetID: "avoid",
		Repository: &LeaseRepository{ProjectID: "p", Name: "r"},
	}
	for name, tc := range map[string]struct {
		req  CreateLease
		want string
	}{
		"bare": {CreateLease{SlotType: SlotWorkspace, OwnerRef: "run-1", Spec: LeaseSpec{Image: "i"}},
			`{"slotType":"WORKSPACE","ownerRef":"run-1","priority":0,"spec":{"image":"i"}}`},
		"full": {full,
			`{"slotType":"WORKSPACE","ownerRef":"run-1","projectId":"p","workKey":"w","priority":3,"spec":{"image":"i","env":{"A":"1"},"user":"1001","limits":{"memory":"4g","memorySwap":"8g","cpus":"2","oomScoreAdj":600}},"pinTargetId":"pin","adopt":{"container":"c","volume":"v"},"avoidTargetId":"avoid","repository":{"projectId":"p","name":"r"}}`},
	} {
		raw, err := json.Marshal(tc.req)
		if err != nil || string(raw) != tc.want {
			t.Errorf("%s:\n got %s\nwant %s (%v)", name, raw, tc.want, err)
		}
	}
}

// A path segment is escaped, and an empty filter sends no query.
func TestPathsAndQueries(t *testing.T) {
	c, got := fake(t, 202, "")
	if _, _, err := c.PurgeWorkVolume(t.Context(), "ws/17 x"); err != nil {
		t.Fatal(err)
	}
	c2, got2 := fake(t, 200, "[]")
	if l, err := c2.ListLeases(t.Context(), ListFilter{}); err != nil || l == nil {
		t.Fatalf("l = %v, err = %v", l, err)
	}
	c3, got3 := fake(t, 200, recordedAnswer(t, "a-running-workspace-lease/endLease.json"))
	if _, _, err := c3.EndLease(t.Context(), leaseID, ""); err != nil {
		t.Fatal(err)
	}
	if p := (*got)[0].path; p != "/system/api/work-volumes/ws%2F17%20x" {
		t.Errorf("path = %q", p)
	}
	if q := (*got2)[0].query; q != "" {
		t.Errorf("an empty filter sent %q", q)
	}
	if q := (*got3)[0].query; q != "" {
		t.Errorf("an end without a reason sent %q", q)
	}
}

// The reason is cut to what qits-system takes, counted as it counts.
func TestCutReason(t *testing.T) {
	long := strings.Repeat("a", 600)
	if got := CutReason(long); len(got) != ReasonMax {
		t.Errorf("len = %d", len(got))
	}
	// 499 units, then a character of two units: it does not fit.
	edge := strings.Repeat("a", 499) + "😀" + "b"
	if got := CutReason(edge); got != strings.Repeat("a", 499) {
		t.Errorf("cut = %q…", got[490:])
	}
	if got := CutReason("ä short one"); got != "ä short one" {
		t.Errorf("cut = %q", got)
	}
	c, gotReq := fake(t, 200, recordedAnswer(t, "a-running-workspace-lease/endLease.json"))
	if _, _, err := c.EndLease(t.Context(), leaseID, long); err != nil {
		t.Fatal(err)
	}
	if q := (*gotReq)[0].query; q != "reason="+strings.Repeat("a", ReasonMax) {
		t.Errorf("query = %s", q)
	}
}

// The address: Options.URL, else QITS_SYSTEM_URL, else system.qits.$QITS_DOMAIN.
func TestNewTakesAnOrigin(t *testing.T) {
	for _, tc := range []struct {
		url, env, domain, want string
	}{
		{"https://system.example:8443/", "", "", "https://system.example:8443/system/api"},
		{"http://dev-qits-system:8080", "", "", "http://dev-qits-system:8080/system/api"},
		{"", "http://from-env:1", "", "http://from-env:1/system/api"},
		{"", "", "example.test", "https://system.qits.example.test/system/api"},
	} {
		t.Setenv("QITS_SYSTEM_URL", tc.env)
		t.Setenv("QITS_DOMAIN", tc.domain)
		c, err := New(Options{URL: tc.url})
		if err != nil || c.base != tc.want {
			t.Errorf("%+v: base = %v, err = %v", tc, c, err)
		}
	}
	for _, bad := range []string{"https://h/system", "https://h?x=1", "https://u:p@h", "ftp://h", "https://", "::"} {
		if _, err := New(Options{URL: bad}); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	t.Setenv("QITS_SYSTEM_URL", "")
	t.Setenv("QITS_DOMAIN", "")
	if _, err := New(Options{}); err == nil {
		t.Error("no address was taken")
	}
}

type tokens struct{ n int }

func (s *tokens) Token(context.Context) (string, error) { s.n++; return "service-token", nil }

// The bearer and the platform headers are qits-integrations-golib's: the
// client adds none of its own.
func TestTheBearerIsTheIntegrationsTransports(t *testing.T) {
	var auth, env string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, env = r.Header.Get("Authorization"), r.Header.Get(httpx.HeaderEnvironment)
		_, _ = io.WriteString(w, "[]")
	}))
	defer srv.Close()

	src := &tokens{}
	c, err := New(Options{URL: srv.URL, Client: &http.Client{Transport: &httpx.Transport{Tokens: src, AllowedHosts: []string{srv.URL}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer service-token" || env == "" || src.n != 1 {
		t.Fatalf("Authorization = %q, environment = %q, tokens = %d", auth, env, src.n)
	}

	// Without a client of its own, New takes httpx.NewClient(Tokens), which
	// keeps the bearer off a host outside the platform.
	src = &tokens{}
	c, err = New(Options{URL: srv.URL, Tokens: src})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if auth != "" || env == "" || src.n != 0 {
		t.Fatalf("Authorization = %q, environment = %q, tokens = %d", auth, env, src.n)
	}
}

// A cancelled context is an unanswered call, and says why.
func TestACancelledCallIsUnanswered(t *testing.T) {
	c, _ := fake(t, 200, "[]")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := c.ListTargets(ctx)
	r, ok := AsRefused(err)
	if !ok || !r.Unreachable() || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

// A spec prints without its env values: they hold tokens.
func TestASpecNeverPrintsItsEnv(t *testing.T) {
	s := LeaseSpec{Image: "i", Env: map[string]string{"QITS_TOKEN": "secret", "A": "x"}, User: "1000", Limits: &Limits{Memory: "4g"}}
	for _, printed := range []string{s.String(), (&CreateLease{Spec: s}).Spec.String()} {
		if strings.Contains(printed, "secret") || !strings.Contains(printed, "QITS_TOKEN") || !strings.Contains(printed, "4g") {
			t.Errorf("printed %s", printed)
		}
	}
	if printed := (LeaseSpec{Image: "i"}).String(); !strings.Contains(printed, "limits=none") {
		t.Errorf("printed %s", printed)
	}
}

func TestLiveStates(t *testing.T) {
	for _, s := range []LeaseState{StateQueued, StateGranted, StateRunning, StateExited, StateFailed, StateEnding} {
		if !s.Live() {
			t.Errorf("%s is not live", s)
		}
	}
	if StateEnded.Live() {
		t.Error("ENDED is live")
	}
}

func TestRefusedSaysWhatWasAsked(t *testing.T) {
	for _, tc := range []struct {
		r    Refused
		want string
	}{
		{Refused{Op: "create a lease", Status: 409, Code: "LEASE_EXISTS", Message: "held"}, "leases: qits-system answered 409 LEASE_EXISTS when asked to create a lease: held"},
		{Refused{Op: "list the targets", Status: 500}, "leases: qits-system answered 500 when asked to list the targets"},
		{Refused{Op: "list the targets", Status: 200, Err: errors.New("bad")}, "leases: qits-system answered 200 when asked to list the targets: bad"},
		{Refused{Op: "list the targets", Err: errors.New("dial")}, "leases: qits-system could not be asked to list the targets: dial"},
	} {
		if got := tc.r.Error(); got != tc.want {
			t.Errorf("got  %s\nwant %s", got, tc.want)
		}
	}
	if HasCode(errors.New("plain"), CodeLeaseExists) {
		t.Error("a plain error has a code")
	}
}

// An answer larger than the most a call reads is named as such, not as JSON
// cut off mid-way (qits-3545).
func TestAnOversizedAnswerSaysSo(t *testing.T) {
	c, _ := fake(t, 200, `[`+strings.Repeat(" ", maxAnswer)+`]`)
	_, err := c.ListExecs(t.Context(), "l1")
	if err == nil || !strings.Contains(err.Error(), "larger than 32 MiB") {
		t.Errorf("err = %v", err)
	}
}

func TestCreateImageBuildLeaseValidatesWorkKeyAndReadsDigest(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	c, got := fake(t, 201, `{"id":"l-img","slotType":"IMAGE_BUILD","state":"QUEUED","workKey":"rel-qrels-rr-1","digest":"`+digest+`","imageBuild":{"worktree":"worktrees/fold","context":".","dockerfileDir":"docker"}}`)
	if _, err := c.CreateLease(t.Context(), CreateLease{
		SlotType: SlotImageBuild, OwnerRef: "img-1", WorkKey: "ws-1",
		Spec: LeaseSpec{Image: "img", User: "build"}, ReleaseMemory: ReleaseMB(4000),
	}); !errors.Is(err, ErrNotAReleaseWorkKey) {
		t.Fatalf("bad work key err = %v, want ErrNotAReleaseWorkKey", err)
	}
	l, err := c.CreateLease(t.Context(), CreateLease{
		SlotType: SlotImageBuild, OwnerRef: "img-1", WorkKey: "rel-qrels-rr-1",
		Spec:          LeaseSpec{Image: "img", User: "build"},
		ReleaseMemory: ReleaseMB(4000),
		ImageBuild:    &ImageBuild{Worktree: "worktrees/fold", Context: ".", DockerfileDir: "docker", BuildArgs: map[string]string{"QITS_DOMAIN": "example.eu"}},
	})
	if err != nil {
		t.Fatalf("CreateLease: %v", err)
	}
	if l.SlotType != SlotImageBuild || l.Digest != digest || l.ImageBuild == nil || l.ImageBuild.Worktree != "worktrees/fold" {
		t.Fatalf("unexpected lease: %+v", l)
	}
	if len(*got) != 1 || !strings.Contains((*got)[0].body, `"slotType":"IMAGE_BUILD"`) || !strings.Contains((*got)[0].body, `"imageBuild":{`) {
		t.Fatalf("request body missing IMAGE_BUILD fields: %+v", *got)
	}
}
