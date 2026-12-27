package leases

import (
	"strings"
	"testing"
)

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
