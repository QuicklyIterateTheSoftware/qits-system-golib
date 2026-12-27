package leases

import (
	"errors"
	"strings"
	"testing"
)

// A begin sends the image and answers the shared builder's address, or why
// there is none.
func TestBeginImageBuild(t *testing.T) {
	c, got := fake(t, 200, `{"address":"tcp://buildkit:1234","detail":null}`)
	b, err := c.BeginImageBuild(t.Context(), "l1", "image.1", "qits/x")
	if err != nil || b != (SharedImageBuild{Address: "tcp://buildkit:1234"}) {
		t.Errorf("b = %+v, err = %v", b, err)
	}
	if r := (*got)[0]; r.method != "PUT" || r.path != "/system/api/leases/l1/image-builds/image.1" || r.body != `{"image":"qits/x"}` {
		t.Errorf("sent %+v", r)
	}
	c, _ = fake(t, 200, `{"address":null,"detail":"it did not start"}`)
	if b, err = c.BeginImageBuild(t.Context(), "l1", "b1", "i"); err != nil || b != (SharedImageBuild{Detail: "it did not start"}) {
		t.Errorf("b = %+v, err = %v", b, err)
	}
	c, _ = fake(t, 200, `nonsense`)
	if _, err = c.BeginImageBuild(t.Context(), "l1", "b1", "i"); err == nil {
		t.Error("an unreadable answer")
	}
}

func TestEndImageBuild(t *testing.T) {
	c, got := fake(t, 204, "")
	if err := c.EndImageBuild(t.Context(), "l1", "b1"); err != nil {
		t.Errorf("err = %v", err)
	}
	if r := (*got)[0]; r.method != "DELETE" || r.path != "/system/api/leases/l1/image-builds/b1" || r.body != "" {
		t.Errorf("sent %+v", r)
	}
	c, _ = fake(t, 404, `{"code":"NO_SUCH_LEASE"}`)
	if err := c.EndImageBuild(t.Context(), "l1", "b1"); !HasCode(err, CodeNoSuchLease) {
		t.Errorf("err = %v", err)
	}
	if err := unreachable(t).EndImageBuild(t.Context(), "l1", "b1"); err == nil {
		t.Error("no answer is no end")
	}
}

func TestImageBuildRefusals(t *testing.T) {
	for _, code := range []string{CodeImageBuildRefused, CodeSharedBuilderUnsupported} {
		c, _ := fake(t, 409, `{"code":"`+code+`","message":"why"}`)
		_, err := c.BeginImageBuild(t.Context(), "l1", "b1", "i")
		if r, ok := AsRefused(err); !ok || r.Code != code || r.Message != "why" || r.Permanent() {
			t.Errorf("begin %s: err = %v", code, err)
		}
		if err := c.EndImageBuild(t.Context(), "l1", "b1"); !HasCode(err, code) {
			t.Errorf("end %s: err = %v", code, err)
		}
	}
	c, _ := fake(t, 409, `{"code":"TARGET_UNAVAILABLE"}`)
	if _, err := c.BeginImageBuild(t.Context(), "l1", "b1", "i"); !errors.Is(err, ErrTargetUnavailable) {
		t.Errorf("err = %v", err)
	}
}

// A malformed id or a blank image is refused before anything is sent.
func TestImageBuildIdsAreCheckedBeforeTheCall(t *testing.T) {
	c, got := fake(t, 200, `{"address":"tcp://b:1"}`)
	refuses := func(leaseID, buildID, image string) {
		t.Helper()
		if _, err := c.BeginImageBuild(t.Context(), leaseID, buildID, image); err == nil {
			t.Errorf("begin(%q, %q, %q) is not refused", leaseID, buildID, image)
		}
	}
	for _, id := range []string{"", ".", "..", "a b", "a/b", "ü", strings.Repeat("x", 129)} {
		refuses("l1", id, "i")
		if err := c.EndImageBuild(t.Context(), "l1", id); err == nil {
			t.Errorf("end %q is not refused", id)
		}
	}
	refuses(" ", "b1", "i")
	refuses("l1", "b1", " ")
	if err := c.EndImageBuild(t.Context(), "", "b1"); err == nil {
		t.Error("an end without a lease is not refused")
	}
	if len(*got) != 0 {
		t.Errorf("%d requests sent", len(*got))
	}
	if err := CheckImageBuildID(strings.Repeat("x", 128)); err != nil {
		t.Errorf("err = %v", err)
	}
}
