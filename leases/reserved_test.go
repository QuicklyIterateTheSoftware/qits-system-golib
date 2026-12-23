package leases

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOnlyAReservedLeaseSaysSo(t *testing.T) {
	body, err := json.Marshal(CreateLease{SlotType: SlotWorkspace, OwnerRef: "18", Reserved: true})
	if err != nil || !strings.Contains(string(body), `"reserved":true`) {
		t.Fatalf("%s %v", body, err)
	}
	// Left out when false: a qits-system that does not know it yet is sent nothing new.
	body, err = json.Marshal(CreateLease{SlotType: SlotWorkspace, OwnerRef: "18"})
	if err != nil || strings.Contains(string(body), "reserved") {
		t.Fatalf("%s %v", body, err)
	}
	var l Lease
	if err := json.Unmarshal([]byte(`{"slotType":"WORKSPACE","reserved":true}`), &l); err != nil || !l.Reserved {
		t.Fatalf("%+v %v", l, err)
	}
}
