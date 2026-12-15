package leases

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// qits-3510: a spec's mountPolicy travels and comes back, and an unset one
// leaves the body as it was before.
func TestLeaseSpecCarriesItsMountPolicy(t *testing.T) {
	b, err := json.Marshal(LeaseSpec{Image: "i", MountPolicy: MountPolicyGitReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"image":"i","mountPolicy":"GIT_READ_ONLY"}` {
		t.Errorf("spec = %s", b)
	}
	var back LeaseSpec
	if err := json.Unmarshal(b, &back); err != nil || back.MountPolicy != MountPolicyGitReadOnly {
		t.Errorf("back = %+v, %v", back, err)
	}
	b, _ = json.Marshal(LeaseSpec{Image: "i", User: "1000"})
	if string(b) != `{"image":"i","user":"1000"}` {
		t.Errorf("a spec without a policy = %s", b)
	}
	if s := (LeaseSpec{Image: "i", MountPolicy: MountPolicyGitReadOnly}).String(); !strings.Contains(s, "mountPolicy=GIT_READ_ONLY") {
		t.Errorf("String = %s", s)
	}
	if s := (LeaseSpec{Image: "i"}).String(); s != "LeaseSpec{image=i env=[] user= limits=none}" {
		t.Errorf("String without a policy = %s", s)
	}
}

// qits-3510: secretFiles is sent when true, and a start without it is the
// body it always was.
func TestStartExecCarriesSecretFiles(t *testing.T) {
	b, err := json.Marshal(StartExec{Script: "make", SecretFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"script":"make","secretFiles":true}` {
		t.Errorf("start = %s", b)
	}
	var back StartExec
	if err := json.Unmarshal(b, &back); err != nil || !back.SecretFiles {
		t.Errorf("back = %+v, %v", back, err)
	}
	b, _ = json.Marshal(StartExec{Script: "make", Key: "k"})
	if string(b) != `{"script":"make","key":"k"}` {
		t.Errorf("a start without secret files = %s", b)
	}
}

// qits-3510: the two refusals read as their codes.
func TestReleaseIsolationRefusals(t *testing.T) {
	var err error = &Refused{Op: "create a lease", Status: 409, Code: CodeReleaseIsolationUnsupported}
	if !HasCode(err, "RELEASE_ISOLATION_UNSUPPORTED") {
		t.Errorf("%v", err)
	}
	if r, _ := AsRefused(err); r.Permanent() {
		t.Error("a 409 RELEASE_ISOLATION_UNSUPPORTED clears when the runner updates, and reads permanent")
	}
	err = &Refused{Op: "create a lease", Status: 400, Code: CodeMountPolicyNotAllowed}
	if !HasCode(err, "MOUNT_POLICY_NOT_ALLOWED") {
		t.Errorf("%v", err)
	}
	if r, _ := AsRefused(errors.Join(err)); !r.Permanent() {
		t.Error("a 400 MOUNT_POLICY_NOT_ALLOWED does not read permanent")
	}
}
