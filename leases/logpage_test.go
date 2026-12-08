package leases

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The exited, OOM-killed step as qits-system records it: exit code 137,
// oomKilled true, in the read and in the end.
func TestAnOOMKilledStepDecodesAsRecorded(t *testing.T) {
	for _, file := range []string{"an-exited-release-lease/getLease.json", "an-exited-release-lease/endLease.json"} {
		var l Lease
		if err := json.Unmarshal([]byte(recordedAnswer(t, file)), &l); err != nil {
			t.Fatal(err)
		}
		if l.ExitCode == nil || *l.ExitCode != 137 || l.OOMKilled == nil || !*l.OOMKilled || l.WorkKey != "rel-rr-1" {
			t.Errorf("%s: lease = %+v", file, l)
		}
	}
	var running Lease
	if err := json.Unmarshal([]byte(recordedAnswer(t, "a-running-release-lease/getLease.json")), &running); err != nil {
		t.Fatal(err)
	}
	if running.OOMKilled != nil || running.ExitCode != nil {
		t.Errorf("a running step: %+v", running)
	}
}

// A RELEASE work key is rel-<request>. The client refuses another before it
// asks, and maps qits-system's own refusal to the same error.
func TestAReleaseWorkKeyStartsWithRel(t *testing.T) {
	for _, key := range []string{"", "rr-9", "rel-", "release-rr-9", "REL-rr-9"} {
		c, got := fake(t, 201, `{}`)
		_, err := c.CreateLease(t.Context(), CreateLease{SlotType: SlotRelease, OwnerRef: "rr-9-build", WorkKey: key, ReleaseMemory: ReleaseMB(0)})
		var wk *WorkKeyError
		if !errors.Is(err, ErrNotAReleaseWorkKey) || !errors.As(err, &wk) || wk.WorkKey != key {
			t.Errorf("create %q: err = %v", key, err)
		}
		if _, ok := AsRefused(err); ok {
			t.Errorf("create %q: a refusal of the client is no answer of qits-system", key)
		}
		_, _, err = c.HoldWorkVolume(t.Context(), key)
		if !errors.Is(err, ErrNotAReleaseWorkKey) || !strings.Contains(err.Error(), "rel-<request>") {
			t.Errorf("hold %q: err = %v", key, err)
		}
		if len(*got) != 0 {
			t.Errorf("%q: %d requests sent", key, len(*got))
		}
	}
	if err := CheckReleaseWorkKey("rel-qits-ci-rr-1"); err != nil {
		t.Errorf("rel-qits-ci-rr-1: %v", err)
	}
	if (&WorkKeyError{}).Is(ErrNotAReleaseLease) {
		t.Error("a work key error is another error")
	}

	// Another slot type's work key is not checked.
	c, got := fake(t, 201, recordedAnswer(t, "a-queued-workspace-lease/createLease.json"))
	if _, err := c.CreateLease(t.Context(), CreateLease{SlotType: SlotWorkspace, OwnerRef: "18", WorkKey: "ws-18"}); err != nil || len(*got) != 1 {
		t.Errorf("a workspace lease: err = %v, %d requests", err, len(*got))
	}

	// qits-system's own refusal, for a key the client lets through.
	c, _ = fake(t, 400, `{"code":"NOT_A_RELEASE_WORK_KEY","message":"A release work key is rel-<request>"}`)
	_, _, err := c.HoldWorkVolume(t.Context(), "rel-x")
	if r, ok := AsRefused(err); !ok || !errors.Is(err, ErrNotAReleaseWorkKey) || !r.Permanent() {
		t.Errorf("err = %v", err)
	}
}

// The log page's refusals are typed; each matches its error and no other.
func TestTheLogPageRefusalsAreTyped(t *testing.T) {
	all := []error{ErrNoStepLog, ErrNotAReleaseLease, ErrTargetUnavailable, ErrDockerRefused, ErrNotAReleaseWorkKey}
	for _, tc := range []struct {
		status    int
		body      string
		want      error
		permanent bool
	}{
		{404, `{"code":null,"message":"No lease x"}`, ErrNoStepLog, true},
		{404, ``, ErrNoStepLog, true},
		{409, `{"code":"NOT_A_RELEASE_LEASE","message":"Lease x is WORKSPACE"}`, ErrNotAReleaseLease, false},
		{409, `{"code":"TARGET_UNAVAILABLE","message":"target lab is not connected"}`, ErrTargetUnavailable, false},
		{403, `{"code":"DOCKER_REFUSED","message":"unknown docker op LOG_PAGE"}`, ErrDockerRefused, true},
		{400, `{"code":null,"message":"after is an RFC 3339 instant, not x"}`, nil, true},
		{502, `{"code":"DOCKER_FAILED","message":"no"}`, nil, false},
		{504, `{"code":"DOCKER_TIMEOUT","message":"no"}`, nil, false},
	} {
		c, _ := fake(t, tc.status, tc.body)
		_, err := c.LeaseLogPage(t.Context(), leaseID, "")
		r, ok := AsRefused(err)
		if !ok || r.Status != tc.status || r.Permanent() != tc.permanent {
			t.Errorf("%d %s: err = %v", tc.status, tc.body, err)
			continue
		}
		for _, e := range all {
			if errors.Is(err, e) != (e == tc.want) {
				t.Errorf("%d %s: errors.Is(%v) = %v", tc.status, tc.body, e, !(e == tc.want))
			}
		}
	}
	// A 404 of another API is no missing step log.
	c, _ := fake(t, 404, ``)
	if _, err := c.RefreshLease(t.Context(), leaseID); err == nil || errors.Is(err, ErrNoStepLog) {
		t.Errorf("a refresh's 404: %v", err)
	}
	// A page that names no lease is refused, typed as the log page's.
	c, _ = fake(t, 200, `{"text":"","truncated":false}`)
	if _, err := c.LeaseLogPage(t.Context(), leaseID, ""); err == nil || !strings.Contains(err.Error(), "names no lease") {
		t.Errorf("a page without a lease: %v", err)
	}
	// The first page sends no after.
	c, got := fake(t, 200, `{"leaseId":"`+leaseID+`","text":"","truncated":false,"next":null}`)
	p, err := c.LeaseLogPage(t.Context(), leaseID, "")
	if err != nil || p.Next != "" || (*got)[0].query != "" {
		t.Errorf("page = %+v, err = %v, query %q", p, err, (*got)[0].query)
	}
}

// logFake is a qits-system whose step log is the lines given, each
// "<instant> <text>", paged at most perPage lines, as LeaseLogPageController
// pages it. It counts the pages it served.
type logFake struct {
	lines   []string
	perPage int
	fail    map[string]int // after → status to answer
	pages   int
}

func (f *logFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	after := r.URL.Query().Get("after")
	if status, ok := f.fail[after]; ok {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"code":"TARGET_UNAVAILABLE","message":"not connected"}`)
		return
	}
	f.pages++
	start := 0
	for start < len(f.lines) && after != "" && strings.SplitN(f.lines[start], " ", 2)[0] <= after {
		start++
	}
	end := min(start+f.perPage, len(f.lines))
	text := ""
	for _, l := range f.lines[start:end] {
		text += l + "\n"
	}
	next := any(nil)
	if end > start {
		next = strings.SplitN(f.lines[end-1], " ", 2)[0]
	} else if after != "" {
		next = after
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"leaseId": leaseID, "text": text, "truncated": end < len(f.lines), "next": next})
}

func logClient(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Options{URL: srv.URL, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A follower reads every page while qits-system says more is there, and
// stops at the end so far; the next call reads only what came since.
func TestFollowLogReadsEveryLineOnce(t *testing.T) {
	f := &logFake{perPage: 2, lines: []string{
		"2026-12-07T10:00:01Z cloning", "2026-12-07T10:00:02Z fetching", "2026-12-07T10:00:03Z building",
	}}
	c := logClient(t, f)
	var out strings.Builder
	after, err := c.FollowLog(t.Context(), leaseID, "", &out)
	if err != nil || after != "2026-12-07T10:00:03Z" || f.pages != 2 {
		t.Fatalf("after = %q, err = %v, %d pages", after, err, f.pages)
	}
	// The step writes more; the next poll reads only that.
	f.lines = append(f.lines, "2026-12-07T10:00:04Z done")
	after, err = c.FollowLog(t.Context(), leaseID, after, &out)
	if err != nil || after != "2026-12-07T10:00:04Z" {
		t.Fatalf("after = %q, err = %v", after, err)
	}
	// Nothing new: the position holds.
	after, err = c.FollowLog(t.Context(), leaseID, after, &out)
	if err != nil || after != "2026-12-07T10:00:04Z" {
		t.Fatalf("after = %q, err = %v", after, err)
	}
	want := "2026-12-07T10:00:01Z cloning\n2026-12-07T10:00:02Z fetching\n2026-12-07T10:00:03Z building\n2026-12-07T10:00:04Z done\n"
	if out.String() != want {
		t.Errorf("log = %q", out.String())
	}

	// An empty log from the start: no position yet.
	after, err = c.FollowLog(t.Context(), leaseID, "", io.Discard)
	if err != nil || after == "" {
		t.Errorf("after = %q, err = %v", after, err)
	}
	empty := logClient(t, &logFake{perPage: 2})
	if after, err := empty.FollowLog(t.Context(), leaseID, "", io.Discard); err != nil || after != "" {
		t.Errorf("an empty log: after = %q, err = %v", after, err)
	}
}

// A refusal part way keeps the position after the last page written whole.
func TestFollowLogKeepsItsPlaceOnARefusal(t *testing.T) {
	f := &logFake{perPage: 1, fail: map[string]int{"2026-12-07T10:00:02Z": 409}, lines: []string{
		"2026-12-07T10:00:01Z a", "2026-12-07T10:00:02Z b", "2026-12-07T10:00:03Z c",
	}}
	c := logClient(t, f)
	var out strings.Builder
	after, err := c.FollowLog(t.Context(), leaseID, "", &out)
	if !errors.Is(err, ErrTargetUnavailable) || after != "2026-12-07T10:00:02Z" {
		t.Fatalf("after = %q, err = %v", after, err)
	}
	delete(f.fail, "2026-12-07T10:00:02Z")
	if after, err = c.FollowLog(t.Context(), leaseID, after, &out); err != nil || after != "2026-12-07T10:00:03Z" {
		t.Fatalf("after = %q, err = %v", after, err)
	}
	if out.String() != "2026-12-07T10:00:01Z a\n2026-12-07T10:00:02Z b\n2026-12-07T10:00:03Z c\n" {
		t.Errorf("log = %q", out.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// A page the writer does not take is read again: the position stays.
func TestFollowLogReadsAPageTheWriterRefusedAgain(t *testing.T) {
	c := logClient(t, &logFake{perPage: 5, lines: []string{"2026-12-07T10:00:01Z a"}})
	after, err := c.FollowLog(t.Context(), leaseID, "2026-12-07T10:00:00Z", failingWriter{})
	if err == nil || !strings.Contains(err.Error(), "disk full") || after != "2026-12-07T10:00:00Z" {
		t.Fatalf("after = %q, err = %v", after, err)
	}
}

// A truncated page that does not move on would loop for ever: refused.
func TestFollowLogRefusesAPageThatDoesNotMoveOn(t *testing.T) {
	stuck := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"leaseId":"`+leaseID+`","text":"","truncated":true,"next":"`+r.URL.Query().Get("after")+`"}`)
	})
	c := logClient(t, stuck)
	after, err := c.FollowLog(t.Context(), leaseID, "2026-12-07T10:00:00Z", io.Discard)
	r, ok := AsRefused(err)
	if !ok || r.Status != 200 || !strings.Contains(err.Error(), "does not move on") || after != "2026-12-07T10:00:00Z" {
		t.Fatalf("after = %q, err = %v", after, err)
	}
	if after, err := c.FollowLog(t.Context(), leaseID, "", io.Discard); err == nil || after != "" {
		t.Fatalf("from the start: after = %q, err = %v", after, err)
	}
}

// A cancelled follower stops between pages and keeps its place.
func TestFollowLogStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := &logFake{perPage: 1, lines: []string{"2026-12-07T10:00:01Z a", "2026-12-07T10:00:02Z b"}}
	var out strings.Builder
	w := writerFunc(func(p []byte) (int, error) { cancel(); return out.Write(p) })
	after, err := logClient(t, f).FollowLog(ctx, leaseID, "", w)
	if !errors.Is(err, context.Canceled) || after != "2026-12-07T10:00:01Z" || out.String() != "2026-12-07T10:00:01Z a\n" {
		t.Fatalf("after = %q, err = %v, log %q", after, err, out.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
