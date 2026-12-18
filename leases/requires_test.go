package leases

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRequiresIsOmittedWhenEmpty(t *testing.T) {
	b, _ := json.Marshal(CreateLease{SlotType: SlotRelease, OwnerRef: "o"})
	if strings.Contains(string(b), "requires") {
		t.Errorf("body = %s", b)
	}
	b, _ = json.Marshal(CreateLease{SlotType: SlotRelease, OwnerRef: "o", Requires: []string{"kvm"}})
	if !strings.Contains(string(b), `"requires":["kvm"]`) {
		t.Errorf("body = %s", b)
	}
}

func TestTargetCapabilitiesShape(t *testing.T) {
	b, _ := json.Marshal(Target{})
	if strings.Contains(string(b), "capabilities") {
		t.Errorf("target = %s", b)
	}
	var tg Target
	if err := json.Unmarshal([]byte(`{"capabilities":{"kvm":true,"releaseIsolation":false}}`), &tg); err != nil {
		t.Fatal(err)
	}
	if tg.Capabilities["kvm"] != true || tg.Capabilities["releaseIsolation"] != false {
		t.Errorf("capabilities = %v", tg.Capabilities)
	}
}

func TestValidateRequires(t *testing.T) {
	for _, ok := range [][]string{nil, {}, {"kvm"}} {
		if err := ValidateRequires(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	err := ValidateRequires([]string{"gpu"})
	if err == nil || !strings.Contains(err.Error(), `"gpu"`) || !strings.Contains(err.Error(), "kvm") {
		t.Errorf("unknown: %v", err)
	}
	err = ValidateRequires([]string{"kvm", "kvm"})
	if err == nil || !strings.Contains(err.Error(), `"kvm"`) {
		t.Errorf("duplicate: %v", err)
	}
}
