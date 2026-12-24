package leases

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const anExec = `{"id":"e1","leaseId":"l1","state":"RUNNING","argv":["mvn"],"envKeys":["A"],"createdAt":"2026-01-01T00:00:00Z"}`

// A start sends argv or script, the env, the workdir and the work key, and
// answers the command.
func TestStartExecSendsTheCommandAndAnswersIt(t *testing.T) {
	c, got := fake(t, 201, anExec)
	e, err := c.StartExec(t.Context(), "l1", StartExec{Script: "mvn verify", Env: map[string]string{"A": "b"}, Workdir: "/workspace", WorkKey: "rel-rr-1"})
	if err != nil || e.ID != "e1" || e.State != ExecRunning || e.LeaseID != "l1" {
		t.Fatalf("e = %+v, err = %v", e, err)
	}
	r := (*got)[0]
	if r.method != "POST" || r.path != "/system/api/leases/l1/execs" ||
		r.body != `{"script":"mvn verify","env":{"A":"b"},"workdir":"/workspace","workKey":"rel-rr-1"}` {
		t.Errorf("sent %+v", r)
	}
}

// A start with a key the lease holds answers that command with a 200, and a
// malformed key is refused before anything is sent.
func TestStartExecWithAKeyFindsTheFirstStart(t *testing.T) {
	c, got := fake(t, 200, `{"id":"e1","leaseId":"l1","key":"build.1","state":"EXITED","exitCode":0,"argv":["mvn"],"envKeys":[],"createdAt":"2026-01-01T00:00:00Z"}`)
	e, err := c.StartExec(t.Context(), "l1", StartExec{Argv: []string{"mvn"}, Key: "build.1"})
	if err != nil || e.ID != "e1" || e.Key != "build.1" || e.State != ExecExited {
		t.Fatalf("e = %+v, err = %v", e, err)
	}
	if r := (*got)[0]; r.body != `{"argv":["mvn"],"key":"build.1"}` {
		t.Errorf("sent %+v", r)
	}
	c, got = fake(t, 201, anExec)
	for _, key := range []string{"a b", "a/b", "ü", strings.Repeat("x", 129)} {
		if _, err := c.StartExec(t.Context(), "l1", StartExec{Argv: []string{"a"}, Key: key}); err == nil || !strings.Contains(err.Error(), "key") {
			t.Errorf("%q: err = %v", key, err)
		}
	}
	if len(*got) != 0 {
		t.Errorf("%d requests sent", len(*got))
	}
	if err := CheckExecKey(strings.Repeat("x", 128)); err != nil {
		t.Errorf("err = %v", err)
	}
}

// What the client refuses before it asks, and what it refuses after.
func TestStartExecRefusals(t *testing.T) {
	c, got := fake(t, 201, anExec)
	for _, req := range []StartExec{{}, {Argv: []string{"a"}, Script: "b"}} {
		if _, err := c.StartExec(t.Context(), "l1", req); err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Errorf("%+v: err = %v", req, err)
		}
	}
	if _, err := c.StartExec(t.Context(), "l1", StartExec{Argv: []string{"a"}, WorkKey: "ws-1"}); !errors.Is(err, ErrNotAReleaseWorkKey) {
		t.Errorf("err = %v", err)
	}
	if len(*got) != 0 {
		t.Errorf("%d requests sent", len(*got))
	}
	for code, want := range map[string]error{"EXEC_BUSY": ErrExecBusy, "EXEC_LIMIT": ErrExecLimit} {
		c, _ = fake(t, 409, `{"code":"`+code+`"}`)
		_, err := c.StartExec(t.Context(), "l1", StartExec{Argv: []string{"a"}})
		if !errors.Is(err, want) || errors.Is(err, ErrNoStepLog) {
			t.Errorf("%s: err = %v", code, err)
		}
	}
	c, _ = fake(t, 201, `{}`)
	if _, err := c.StartExec(t.Context(), "l1", StartExec{Argv: []string{"a"}}); err == nil || !strings.Contains(err.Error(), "names no command") {
		t.Errorf("err = %v", err)
	}
}

func TestListGetAndCancelExecs(t *testing.T) {
	c, got := fake(t, 200, `[`+anExec+`]`)
	list, err := c.ListExecs(t.Context(), "l1")
	if err != nil || len(list) != 1 || (*got)[0].path != "/system/api/leases/l1/execs" {
		t.Errorf("list = %+v, err = %v", list, err)
	}
	keyed := func(key string) string { return strings.Replace(anExec, `"id":"e1"`, `"id":"e1","key":"`+key+`"`, 1) }
	c, got = fake(t, 200, `[`+keyed("verify-1")+`]`)
	list, err = c.FindExecs(t.Context(), "l1", "verify-1")
	if err != nil || len(list) != 1 || (*got)[0].path != "/system/api/leases/l1/execs" || (*got)[0].query != "key=verify-1" {
		t.Errorf("find = %+v, err = %v, sent %+v", list, err, *got)
	}
	// a qits-system older than the key filter answers every command: only key's are kept
	c, _ = fake(t, 200, `[`+keyed("verify-0")+`,`+keyed("verify-1")+`]`)
	list, err = c.FindExecs(t.Context(), "l1", "verify-1")
	if err != nil || len(list) != 1 || list[0].Key != "verify-1" {
		t.Errorf("find on an older qits-system = %+v, err = %v", list, err)
	}
	c, _ = fake(t, 200, `[]`)
	if list, err = c.FindExecs(t.Context(), "l1", "verify-1"); err != nil || len(list) != 0 {
		t.Errorf("no command of that key = %+v, err = %v", list, err)
	}
	c, got = fake(t, 200, `[]`)
	if _, err = c.FindExecs(t.Context(), "l1", "a b"); err == nil || len(*got) != 0 {
		t.Errorf("a malformed key is refused before a request: err = %v, sent %d", err, len(*got))
	}
	c, got = fake(t, 200, anExec)
	e, found, err := c.GetExec(t.Context(), "l1", "e1")
	if err != nil || !found || e.ID != "e1" || (*got)[0].path != "/system/api/leases/l1/execs/e1" {
		t.Errorf("get = %+v %t %v", e, found, err)
	}
	c, _ = fake(t, 404, `{"code":"NO_SUCH_EXEC"}`)
	if _, found, err := c.GetExec(t.Context(), "l1", "e1"); found || err != nil {
		t.Errorf("a 404 is not found: %t %v", found, err)
	}
	c, _ = fake(t, 409, `{"code":"TARGET_UNAVAILABLE"}`)
	if _, _, err := c.GetExec(t.Context(), "l1", "e1"); !errors.Is(err, ErrTargetUnavailable) {
		t.Errorf("err = %v", err)
	}
	c, _ = fake(t, 200, `{}`)
	if _, _, err := c.GetExec(t.Context(), "l1", "e1"); err == nil {
		t.Error("an answer that names no command")
	}
	c, got = fake(t, 200, `{"id":"e1","leaseId":"l1","state":"CANCELLED","exitCode":143}`)
	e, err = c.CancelExec(t.Context(), "l1", "e1")
	if err != nil || e.State != ExecCancelled || *e.ExitCode != 143 || (*got)[0].method != "POST" || (*got)[0].path != "/system/api/leases/l1/execs/e1/cancel" {
		t.Errorf("cancel = %+v, err = %v", e, err)
	}
	c, _ = fake(t, 403, `{"code":"NOT_YOUR_LEASE"}`)
	if _, err := c.CancelExec(t.Context(), "l1", "e1"); !HasCode(err, CodeNotYourLease) {
		t.Errorf("err = %v", err)
	}
}

func TestExecLogPageAndFollow(t *testing.T) {
	c, got := fake(t, 200, `{"execId":"e1","text":"a\n","cursor":2,"truncated":false}`)
	p, err := c.ExecLogPage(t.Context(), "l1", "e1", 0)
	if err != nil || p.Text != "a\n" || p.Cursor != 2 || (*got)[0].path != "/system/api/leases/l1/execs/e1/log-page" || (*got)[0].query != "cursor=0" {
		t.Errorf("p = %+v, err = %v, sent %+v", p, err, (*got)[0])
	}
	c, _ = fake(t, 200, `{}`)
	if _, err := c.ExecLogPage(t.Context(), "l1", "e1", 0); err == nil {
		t.Error("a page that names no command")
	}
	c, _ = fake(t, 409, `{"code":"EXEC_LOG_WITHHELD"}`)
	if _, err := c.ExecLogPage(t.Context(), "l1", "e1", 0); !HasCode(err, CodeExecLogWithheld) {
		t.Errorf("err = %v", err)
	}

	// Two pages, then the end so far.
	pages := map[string]string{
		"cursor=0": `{"execId":"e1","text":"one\n","cursor":4,"truncated":true}`,
		"cursor=4": `{"execId":"e1","text":"two\n","cursor":8,"truncated":false}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, pages[r.URL.RawQuery])
	}))
	t.Cleanup(srv.Close)
	c, _ = New(Options{URL: srv.URL, Client: srv.Client()})
	var out strings.Builder
	next, err := c.FollowExecLog(t.Context(), "l1", "e1", 0, &out)
	if err != nil || next != 8 || out.String() != "one\ntwo\n" {
		t.Errorf("next = %d, err = %v, out = %q", next, err, out.String())
	}
	// A truncated page that does not move on.
	pages["cursor=8"] = `{"execId":"e1","text":"","cursor":8,"truncated":true}`
	if next, err := c.FollowExecLog(t.Context(), "l1", "e1", 8, io.Discard); err == nil || next != 8 {
		t.Errorf("next = %d, err = %v", next, err)
	}
	// A writer that fails keeps the cursor.
	if next, err := c.FollowExecLog(t.Context(), "l1", "e1", 0, failing{}); err == nil || next != 0 {
		t.Errorf("next = %d, err = %v", next, err)
	}
	// A refusal keeps the cursor.
	c, _ = fake(t, 409, `{"code":"LEASE_NOT_RUNNING"}`)
	if next, err := c.FollowExecLog(t.Context(), "l1", "e1", 3, io.Discard); err == nil || next != 3 {
		t.Errorf("next = %d, err = %v", next, err)
	}
	// A cancelled context stops between pages.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pages["cursor=0"] = `{"execId":"e1","text":"","cursor":4,"truncated":true}`
	c, _ = New(Options{URL: srv.URL, Client: srv.Client()})
	if _, err := c.FollowExecLog(ctx, "l1", "e1", 0, io.Discard); err == nil {
		t.Error("a cancelled context")
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestResizeLeaseMemory(t *testing.T) {
	c, got := fake(t, 200, `{"id":"l1","state":"RUNNING","releaseMemory":4000,"releaseMemoryRequested":9000,"memoryLimitBytes":4194304000}`)
	l, err := c.ResizeLeaseMemory(t.Context(), "l1", 9000)
	if err != nil || *l.ReleaseMemory != 4000 || *l.ReleaseMemoryRequested != 9000 || *l.MemoryLimitBytes != 4194304000 {
		t.Errorf("l = %+v, err = %v", l, err)
	}
	if r := (*got)[0]; r.method != "PUT" || r.path != "/system/api/leases/l1/memory" || r.body != `{"memoryMb":9000}` {
		t.Errorf("sent %+v", r)
	}
	if _, err := c.ResizeLeaseMemory(t.Context(), "l1", -1); err == nil || len(*got) != 1 {
		t.Errorf("a negative size: %v", err)
	}
	c, _ = fake(t, 409, `{"code":"LEASE_IS_PREPARER"}`)
	if _, err := c.ResizeLeaseMemory(t.Context(), "l1", 1); !HasCode(err, CodeLeaseIsPreparer) {
		t.Errorf("err = %v", err)
	}
	c, _ = fake(t, 200, `{}`)
	if _, err := c.ResizeLeaseMemory(t.Context(), "l1", 1); err == nil {
		t.Error("an answer that names no lease")
	}
}

func TestReleasePreparer(t *testing.T) {
	answer := `{"ownerApp":"qits-release","specHash":"h","leases":[{"id":"p1","targetId":"t1","targetName":"lab","pinTargetName":null,"role":"PREPARER","state":"RUNNING"},{"id":"p2","pinTargetId":"t2","pinTargetName":"den","targetName":null,"state":"QUEUED"},{"id":"p3","targetId":"t4","targetName":null,"state":"RUNNING"}]}`
	c, got := fake(t, 200, answer)
	p, err := c.PutReleasePreparer(t.Context(), LeaseSpec{Image: "maven:1"})
	if err != nil || p.OwnerApp != "qits-release" || len(p.Leases) != 3 || p.Leases[0].Role != RolePreparer {
		t.Errorf("p = %+v, err = %v", p, err)
	}
	if r := (*got)[0]; r.method != "PUT" || r.path != "/system/api/release-preparer" || !strings.HasPrefix(r.body, `{"spec":{"image":"maven:1"`) {
		t.Errorf("sent %+v", r)
	}
	if l, ok := p.PreparerOn("t1"); !ok || l.ID != "p1" {
		t.Errorf("on t1: %+v %t", l, ok)
	}
	if l, ok := p.PreparerOn("t2"); !ok || l.ID != "p2" {
		t.Errorf("on t2, queued: %+v %t", l, ok)
	}
	if _, ok := p.PreparerOn("t3"); ok {
		t.Error("none on t3")
	}
	for name, want := range map[string]string{"lab": "p1", "den": "p2", "t1": "", "": ""} {
		if l, ok := p.PreparerOnTarget(name); ok != (want != "") || l.ID != want {
			t.Errorf("on the target named %q: %+v %t", name, l, ok)
		}
	}
	if _, err := c.GetReleasePreparer(t.Context()); err != nil || (*got)[1].method != "GET" {
		t.Errorf("get: %v", err)
	}
	if _, err := c.DeleteReleasePreparer(t.Context()); err != nil || (*got)[2].method != "DELETE" {
		t.Errorf("delete: %v", err)
	}
}
