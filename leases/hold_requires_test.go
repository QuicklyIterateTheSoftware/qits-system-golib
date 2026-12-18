package leases

import (
	"net/url"
	"testing"
)

const heldVolume = `{"workKey":"rel-rr-1","volumeName":"v","targetId":"t-1"}`

func TestAHoldRequiringSendsRequiresAsAQuery(t *testing.T) {
	c, got := fake(t, 201, heldVolume)
	if _, created, err := c.HoldWorkVolumeRequiring(t.Context(), "rel-rr-1", []string{"kvm"}); err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if _, _, err := c.ForceWorkVolumeOnRequiring(t.Context(), "rel-rr-1", "t-1", []string{"kvm"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.HoldWorkVolumeOnRequiring(t.Context(), "rel-rr-1", "t-1", []string{"kvm"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"requires=kvm", "force=true&requires=kvm&targetId=t-1", "requires=kvm&targetId=t-1"}
	for i, w := range want {
		g := (*got)[i]
		q, _ := url.ParseQuery(g.query)
		if g.method != "PUT" || g.path != "/system/api/work-volumes/rel-rr-1" || g.query != w || g.body != "" || len(q["requires"]) != 1 {
			t.Errorf("call %d = %+v, want query %q and no body", i, g, w)
		}
	}
}

func TestAHoldWithoutRequiresSendsWhatItAlwaysDid(t *testing.T) {
	c, got := fake(t, 201, heldVolume)
	if _, _, err := c.HoldWorkVolume(t.Context(), "rel-rr-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.HoldWorkVolumeRequiring(t.Context(), "rel-rr-1", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.HoldWorkVolumeOn(t.Context(), "rel-rr-1", "t-1"); err != nil {
		t.Fatal(err)
	}
	for i, w := range []string{"", "", "targetId=t-1"} {
		if g := (*got)[i]; g.query != w || g.body != "" {
			t.Errorf("call %d = %+v, want query %q", i, g, w)
		}
	}
}

func TestACapabilityRefusalHasItsCode(t *testing.T) {
	c, _ := fake(t, 409, `{"code":"CAPABILITY_UNSUPPORTED","message":"target t-1 reports kvm as not true"}`)
	_, _, err := c.HoldWorkVolumeOnRequiring(t.Context(), "rel-rr-1", "t-1", []string{"kvm"})
	if !HasCode(err, CodeCapabilityUnsupported) {
		t.Fatalf("err = %v", err)
	}
	if r, ok := AsRefused(err); !ok || r.Status != 409 || r.Message == "" {
		t.Errorf("refused = %+v", r)
	}
	c, _ = fake(t, 409, `{"code":"RELEASE_TARGETS_BUSY","message":"Waits for a target with kvm (connected: a=no)"}`)
	if _, _, err := c.HoldWorkVolumeRequiring(t.Context(), "rel-rr-1", []string{"kvm"}); !HasCode(err, CodeReleaseTargetsBusy) {
		t.Errorf("err = %v", err)
	}
	c, _ = fake(t, 400, `{"code":"UNKNOWN_CAPABILITY","message":"gpu"}`)
	if _, _, err := c.HoldWorkVolumeRequiring(t.Context(), "rel-rr-1", []string{"kvm"}); !HasCode(err, CodeUnknownCapability) {
		t.Errorf("err = %v", err)
	}
}

func TestAHoldRefusesAnUnknownCapabilityBeforeTheCall(t *testing.T) {
	c, got := fake(t, 201, heldVolume)
	if _, _, err := c.HoldWorkVolumeRequiring(t.Context(), "rel-rr-1", []string{"gpu"}); err == nil {
		t.Error("an unknown capability was asked")
	}
	if len(*got) != 0 {
		t.Errorf("%d calls, want none", len(*got))
	}
}
