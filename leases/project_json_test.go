package leases

import (
	"encoding/json"
	"strings"
	"testing"
)

// qits-4739: a spec's project travels and comes back, and an unset one leaves
// the body as it was before.
func TestLeaseSpecCarriesItsProject(t *testing.T) {
	b, err := json.Marshal(LeaseSpec{Image: "i", Project: "p-1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"image":"i","project":"p-1"}` {
		t.Errorf("spec = %s", b)
	}
	var back LeaseSpec
	if err := json.Unmarshal(b, &back); err != nil || back.Project != "p-1" {
		t.Errorf("back = %+v, %v", back, err)
	}
	b, _ = json.Marshal(LeaseSpec{Image: "i", User: "1000"})
	if string(b) != `{"image":"i","user":"1000"}` {
		t.Errorf("a spec without a project = %s", b)
	}
	if s := (LeaseSpec{Image: "i", Project: "p-1"}).String(); !strings.Contains(s, "project=p-1") {
		t.Errorf("String = %s", s)
	}
}

// qits-4739: the refusal reads as its code, and clears when the runner updates.
func TestProjectSessionsRefusal(t *testing.T) {
	var err error = &Refused{Op: "create a lease", Status: 409, Code: CodeProjectSessionsUnsupported}
	if !HasCode(err, "PROJECT_SESSIONS_UNSUPPORTED") {
		t.Errorf("%v", err)
	}
	if r, _ := AsRefused(err); r.Permanent() {
		t.Error("a 409 PROJECT_SESSIONS_UNSUPPORTED reads permanent")
	}
}

// qits-4739: a spec without its project is refused for good: the owner must name it.
func TestProjectRequiredRefusal(t *testing.T) {
	var err error = &Refused{Op: "create a lease", Status: 400, Code: CodeProjectRequired}
	if !HasCode(err, "PROJECT_REQUIRED") {
		t.Errorf("%v", err)
	}
	if r, _ := AsRefused(err); !r.Permanent() {
		t.Error("a 400 PROJECT_REQUIRED reads as one that can clear")
	}
}
