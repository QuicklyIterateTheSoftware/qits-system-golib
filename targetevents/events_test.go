package targetevents

import (
	"reflect"
	"strings"
	"testing"
	"time"

	eventstream "qits.wohlben.eu/qits-eventstream-golib"
)

var at = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func frame(name, payload string) eventstream.Frame {
	return eventstream.Frame{ID: "01a25071-0000-7000-8000-000000000001", Name: name, OccurredAt: at, Payload: payload}
}

// The payload keys, as qits-system's canonical JSON writes them: sorted,
// nulls left out, eventId and occurredAt in the frame.
func TestALeaseChangeDecodesFieldForField(t *testing.T) {
	full := `{"detail":"pulling","exitCode":137,"leaseId":"00000000-0000-4000-8000-000000000002","memoryLimitBytes":4194304000,"oomKilled":true,"oomKills":2,` +
		`"oomScope":"LEASE","ownerApp":"qits-release","ownerRef":"rr-1-build","projectId":"qits","slotType":"RELEASE",` +
		`"state":"EXITED","targetId":"00000000-0000-4000-8000-000000000001","targetName":"lab"}`
	code, kills, killed, limit := 137, int64(2), true, int64(4194304000)
	want := TargetLeaseChanged{
		EventID: "01a25071-0000-7000-8000-000000000001", LeaseID: "00000000-0000-4000-8000-000000000002",
		OwnerApp: "qits-release", OwnerRef: "rr-1-build", SlotType: "RELEASE", TargetID: "00000000-0000-4000-8000-000000000001",
		State: "EXITED", ExitCode: &code, Detail: "pulling", OOMKills: &kills, OOMScope: "LEASE", OccurredAt: at,
		ProjectID: "qits", TargetName: "lab", OOMKilled: &killed, MemoryLimitBytes: &limit,
	}
	got, err := LeaseChanged(frame(NameTargetLeaseChanged, full))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v (%v)\nwant %+v", got, err, want)
	}

	// A queued lease, or a publisher older than projectId and targetName: the
	// absent fields are empty, never a failure.
	older := `{"leaseId":"l","ownerApp":"qits-workspaces","ownerRef":"17","slotType":"WORKSPACE","state":"QUEUED","detail":"no target"}`
	got, err = LeaseChanged(frame(NameTargetLeaseChanged, older))
	if err != nil || got.TargetID != "" || got.ExitCode != nil || got.OOMKills != nil || got.ProjectID != "" || got.TargetName != "" ||
		got.OOMKilled != nil || got.MemoryLimitBytes != nil || got.State != "QUEUED" {
		t.Fatalf("got %+v (%v)", got, err)
	}

	// A step that failed by itself: oomKilled false, not absent.
	failed := `{"exitCode":1,"leaseId":"l","oomKilled":false,"ownerApp":"qits-release","ownerRef":"rr-1-build","slotType":"RELEASE","state":"EXITED"}`
	got, err = LeaseChanged(frame(NameTargetLeaseChanged, failed))
	if err != nil || got.OOMKilled == nil || *got.OOMKilled || got.ExitCode == nil || *got.ExitCode != 1 {
		t.Fatalf("got %+v (%v)", got, err)
	}
}

// The Go fields are qits-system's record components, in order, eventId and
// occurredAt included.
func TestTheFieldsAreQitsSystemsComponents(t *testing.T) {
	for typ, want := range map[reflect.Type]string{
		reflect.TypeOf(TargetLeaseChanged{}): "eventId leaseId ownerApp ownerRef slotType targetId state exitCode detail oomKills oomScope occurredAt projectId targetName oomKilled memoryLimitBytes",
	} {
		var names []string
		for i := range typ.NumField() {
			f := typ.Field(i)
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "-" {
				name = strings.ToLower(f.Name[:1]) + f.Name[1:]
				name = strings.Replace(name, "eventID", "eventId", 1)
			}
			names = append(names, name)
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s:\n got %s\nwant %s", typ.Name(), got, want)
		}
	}
}

func TestAnotherFrameOrABadPayloadIsRefused(t *testing.T) {
	if _, err := LeaseChanged(frame("OtherEvent", `{}`)); err == nil || !strings.Contains(err.Error(), "not a TargetLeaseChanged") {
		t.Errorf("err = %v", err)
	}
	if _, err := LeaseChanged(frame(NameTargetLeaseChanged, `{"exitCode":"x"}`)); err == nil {
		t.Error("a bad payload decoded")
	}
}
