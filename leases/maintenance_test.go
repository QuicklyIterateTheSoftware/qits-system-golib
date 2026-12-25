package leases

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// A target says what holds it and until when, as qits-system's recorded
// answers write it (qits-5207).
func TestATargetsMaintenance(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	held := TargetMaintenance{Active: true, Kind: "AD_HOC", Reason: "kernel upgrade", StartedAt: &at, StartedBy: "an-operator", Leases: "END"}
	ending := held
	ending.Until = &at
	open := held
	open.Leases = "DRAIN"
	for path, want := range map[string]TargetMaintenance{
		"a-target-asked-for-by-its-name/setTargetMaintenance.json": ending,
		"a-target-in-maintenance/getTarget.json":                   open, // until a person ends it
		"a-target-with-a-slots-setting/patchTarget.json":           {},
	} {
		var got Target
		if err := json.Unmarshal([]byte(recordedAnswer(t, path)), &got); err != nil {
			t.Fatal(err)
		}
		if got.Maintenance == nil || !reflect.DeepEqual(*got.Maintenance, want) {
			t.Errorf("%s: %+v", path, got.Maintenance)
		}
	}
	var none Target
	if err := json.Unmarshal([]byte(`{"id":"t"}`), &none); err != nil || none.Maintenance != nil {
		t.Errorf("a view without it: %+v %v", none.Maintenance, err)
	}
}
