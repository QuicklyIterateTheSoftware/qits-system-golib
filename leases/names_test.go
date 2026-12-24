package leases

import (
	"encoding/json"
	"testing"
)

// The names qits-system answers beside the ids (qits-4939); null, and a qits-system without them, are "".
func TestTheNamesBesideTheIDs(t *testing.T) {
	names := func(l Lease) [3]string { return [3]string{l.ProjectSlug, l.PinTargetName, l.TargetName} }
	for body, want := range map[string][3]string{
		`{"projectSlug":"qits","pinTargetName":"den","targetName":"lab"}`:                            {"qits", "den", "lab"},
		`{"projectId":"p","projectSlug":null,"pinTargetName":null,"targetId":"t","targetName":null}`: {},
		`{"projectId":"p","targetId":"t"}`:                                                           {},
	} {
		var l Lease
		if err := json.Unmarshal([]byte(body), &l); err != nil || names(l) != want {
			t.Errorf("%s: %v %v", body, names(l), err)
		}
	}
	var v WorkVolume
	if err := json.Unmarshal([]byte(`{"targetId":"t","targetName":"lab"}`), &v); err != nil || v.TargetName != "lab" {
		t.Errorf("%+v %v", v, err)
	}
}
