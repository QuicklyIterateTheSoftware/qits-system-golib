package leases

import (
	"fmt"
	"strings"
	"testing"
)

// A last report carries why and how the container ended.
func TestALastReportCarriesDetailAndExitCode(t *testing.T) {
	c, got := fake(t, 200, `{"id":"`+leaseID+`","state":"EXITED"}`)
	code := 0
	if _, err := c.ReportLease(t.Context(), leaseID, Report{Claimant: "c", State: StateExited, Detail: "the shell ended", ExitCode: &code}); err != nil {
		t.Fatal(err)
	}
	if want := `{"claimant":"c","state":"EXITED","detail":"the shell ended","exitCode":0}`; (*got)[0].body != want {
		t.Errorf("body = %s\nwant   %s", (*got)[0].body, want)
	}
}

// Each refusal qits-system records tells the CLI what to do by its code.
func TestAdhocRefusals(t *testing.T) {
	const caller = "adhoc-lease-of-the-caller"
	for file, want := range map[string]struct {
		status    int
		code      string
		permanent bool
	}{
		"an-unclaimed-" + caller + "/reportLease.json":         {409, CodeLeaseNotClaimed, false},
		"an-" + caller + "-claimed-elsewhere/claimLease.json":  {409, CodeLeaseClaimed, false},
		"an-" + caller + "-claimed-elsewhere/reportLease.json": {409, CodeLeaseClaimed, false},
		"an-ending-" + caller + "/claimLease.json":             {409, CodeLeaseEnding, false},
		"an-ended-" + caller + "/claimLease.json":              {410, CodeLeaseEnded, true},
		"an-ended-" + caller + "/reportLease.json":             {410, CodeLeaseEnded, true},
	} {
		c, _ := fake(t, want.status, recordedAnswer(t, file))
		var err error
		if strings.HasSuffix(file, "claimLease.json") {
			_, err = c.ClaimLease(t.Context(), leaseID, Claim{Claimant: "my-installation", Host: "laptop"})
		} else {
			_, err = c.ReportLease(t.Context(), leaseID, Report{Claimant: "my-installation", State: StateRunning})
		}
		r, ok := AsRefused(err)
		if !ok || r.Status != want.status || r.Code != want.code || r.Permanent() != want.permanent {
			t.Errorf("%s: err = %v", file, err)
		} else if strings.Contains(err.Error(), "my-installation") {
			t.Errorf("%s: the error names the claimant: %v", file, err)
		}
	}
}

func TestAClaimWithoutASpecOrALeaseIsNoClaim(t *testing.T) {
	for _, body := range []string{``, `{}`, `{"lease":{"id":"` + leaseID + `"}}`, `{"spec":{"image":"i"}}`} {
		c, _ := fake(t, 200, body)
		if got, err := c.ClaimLease(t.Context(), leaseID, Claim{Claimant: "c", Host: "h"}); err == nil || got.Lease.ID != "" {
			t.Errorf("%s: %+v, %v", body, got, err)
		}
	}
}

// A qits-system before qits-4754 answers no holder and no host.
func TestALeaseOfAnOlderServiceHasNoHolder(t *testing.T) {
	c, _ := fake(t, 200, recordedAnswer(t, "a-running-workspace-lease/getLease.json"))
	l, found, err := c.GetLease(t.Context(), leaseID)
	if err != nil || !found || l.Holder != "" || l.Host != "" || l.Spec == nil {
		t.Errorf("lease = %+v (%v)", l, err)
	}
}

func TestAClaimedLeasePrintsNoSecret(t *testing.T) {
	c := ClaimedLease{Spec: LeaseSpec{Image: "i", Env: map[string]string{"QITS_TOKEN": "secret"}}}
	if s := fmt.Sprintf("%v %+v", c, c); strings.Contains(s, "secret") || !strings.Contains(s, "QITS_TOKEN") {
		t.Errorf("printed %s", s)
	}
}
