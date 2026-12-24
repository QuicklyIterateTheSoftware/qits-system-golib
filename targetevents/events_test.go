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
		got.OOMKilled != nil || got.MemoryLimitBytes != nil || got.Holder != "" || got.Host != "" || got.State != "QUEUED" {
		t.Fatalf("got %+v (%v)", got, err)
	}

	// A step that failed by itself: oomKilled false, not absent.
	failed := `{"exitCode":1,"leaseId":"l","oomKilled":false,"ownerApp":"qits-release","ownerRef":"rr-1-build","slotType":"RELEASE","state":"EXITED"}`
	got, err = LeaseChanged(frame(NameTargetLeaseChanged, failed))
	if err != nil || got.OOMKilled == nil || *got.OOMKilled || got.ExitCode == nil || *got.ExitCode != 1 {
		t.Fatalf("got %+v (%v)", got, err)
	}
}

// An ADHOC lease (qits-4754) has a holder and a host, and never a target.
func TestAnAdhocLeaseChangeNamesItsHolderAndHost(t *testing.T) {
	got, err := LeaseChanged(frame(NameTargetLeaseChanged,
		`{"holder":"p-1","host":"laptop","leaseId":"l","ownerApp":"qits-workspaces","ownerRef":"17","slotType":"ADHOC","state":"GRANTED"}`))
	if err != nil || got.Holder != "p-1" || got.Host != "laptop" || got.TargetID != "" || got.SlotType != "ADHOC" {
		t.Fatalf("got %+v (%v)", got, err)
	}
}

func TestALoginChangeDecodesFieldForField(t *testing.T) {
	payload := `{"checkedAt":"2026-12-07T11:59:58Z","claude":"PRESENT","kimi":"UNKNOWN","agy":"ABSENT","targetId":"t-1","targetName":"lab"}`
	want := TargetLoginChanged{
		EventID: "01a25071-0000-7000-8000-000000000001", TargetID: "t-1", TargetName: "lab",
		Claude: "PRESENT", Kimi: "UNKNOWN", Agy: "ABSENT", CheckedAt: "2026-12-07T11:59:58Z", OccurredAt: at,
	}
	got, err := LoginChanged(frame(NameTargetLoginChanged, payload))
	if err != nil || got != want {
		t.Fatalf("got %+v (%v)\nwant %+v", got, err, want)
	}
	// An older qits-system omits agy; decoding leaves it "" (treated as UNKNOWN by readers).
	legacy := `{"checkedAt":"2026-12-07T11:59:58Z","claude":"PRESENT","kimi":"UNKNOWN","targetId":"t-1","targetName":"lab"}`
	wantLegacy := want
	wantLegacy.Agy = ""
	if gotLegacy, err := LoginChanged(frame(NameTargetLoginChanged, legacy)); err != nil || gotLegacy != wantLegacy {
		t.Fatalf("legacy got %+v (%v)\nwant %+v", gotLegacy, err, wantLegacy)
	}
}

// The Go fields are qits-system's record components, in order, eventId and
// occurredAt included.
func TestTheFieldsAreQitsSystemsComponents(t *testing.T) {
	for typ, want := range map[reflect.Type]string{
		reflect.TypeOf(TargetLeaseChanged{}): "eventId leaseId ownerApp ownerRef slotType targetId state exitCode detail oomKills oomScope occurredAt projectId targetName oomKilled memoryLimitBytes holder host",
		reflect.TypeOf(TargetLoginChanged{}): "eventId targetId targetName claude kimi agy checkedAt occurredAt",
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
	if _, err := LeaseChanged(frame(NameTargetLoginChanged, `{}`)); err == nil || !strings.Contains(err.Error(), "not a TargetLeaseChanged") {
		t.Errorf("err = %v", err)
	}
	if _, err := LoginChanged(frame(NameTargetLeaseChanged, `{}`)); err == nil {
		t.Error("a lease change decoded as a login change")
	}
	if _, err := LeaseChanged(frame(NameTargetLeaseChanged, `{"exitCode":"x"}`)); err == nil {
		t.Error("a bad payload decoded")
	}
	if _, err := LoginChanged(frame(NameTargetLoginChanged, `[`)); err == nil {
		t.Error("a bad payload decoded")
	}
	if got, err := LoginChanged(frame(NameTargetLoginChanged, ``)); err != nil || got.TargetID != "" {
		t.Errorf("an empty payload: %+v (%v)", got, err)
	}
}
