package protocol_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"qits.wohlben.eu/qits-system-golib/protocol"
)

const r1 = "6f1e2d3c-4b5a-4968-8776-655443322110"

func decode(t *testing.T, text string) protocol.Frame {
	t.Helper()
	f, err := protocol.Decode([]byte(text))
	if err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return f
}

func reason(t *testing.T, text string) protocol.Reason {
	t.Helper()
	_, err := protocol.Decode([]byte(text))
	var d *protocol.DecodeError
	if !errors.As(err, &d) {
		t.Fatalf("decode %s: want a *DecodeError, got %v", text, err)
	}
	return d.Reason
}

func TestATypeNobodyKnowsIsUnknownAndAFrameWithoutOneIsMissingIt(t *testing.T) {
	if got := reason(t, `{"type":"prune","all":true}`); got != protocol.ReasonUnknownType {
		t.Errorf("unknown type: %s", got)
	}
	if !protocol.IsUnknownType(func() error { _, err := protocol.Decode([]byte(`{"type":"x"}`)); return err }()) {
		t.Error("IsUnknownType is false for an unknown type")
	}
	for _, text := range []string{`{}`, `{"type":null}`} {
		if got := reason(t, text); got != protocol.ReasonMissingType {
			t.Errorf("%s: %s", text, got)
		}
	}
	for _, text := range []string{`not json`, `[1]`, `{"type":"heartbeat"} {}`} {
		if got := reason(t, text); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", text, got)
		}
	}
}

func TestUnknownFieldsAreIgnoredAndEitherBoxForANumberIsFine(t *testing.T) {
	f := decode(t, `{"type":"docker","priority":7,"requestId":"`+r1+`","op":"LOGS","name":"c","tail":5000.0}`)
	d := f.(protocol.Docker)
	if d.Tail == nil || *d.Tail != 5000 {
		t.Errorf("tail %v", d.Tail)
	}
	r := decode(t, `{"type":"docker-result","requestId":"`+r1+`","status":"OK","exitCode":3}`).(protocol.DockerResult)
	if r.Body != "" || *r.ExitCode != 3 {
		t.Errorf("an absent body is empty: %+v", r)
	}
}

func TestARequestIdIsAUuidReadAsJavaReadsItAndWrittenCanonical(t *testing.T) {
	d := decode(t, `{"type":"docker","requestId":"6F1E2D3C-4B5A-4968-8776-655443322110","op":"DISK_USAGE"}`).(protocol.Docker)
	if d.RequestID != r1 {
		t.Errorf("requestId %s", d.RequestID)
	}
	d = decode(t, `{"type":"docker","requestId":"1-2-3-4-5","op":"DISK_USAGE"}`).(protocol.Docker)
	if d.RequestID != "00000001-0002-0003-0004-000000000005" {
		t.Errorf("requestId %s", d.RequestID)
	}
	for _, text := range []string{
		`{"type":"docker","op":"LIST_CONTAINERS"}`,
		`{"type":"docker","requestId":"req-1","op":"LIST_CONTAINERS"}`,
		`{"type":"docker","requestId":"` + r1 + `"}`,
		`{"type":"docker","requestId":"` + r1 + `","op":"PRUNE"}`,
		`{"type":"docker","requestId":"` + r1 + `","op":"LOGS","tail":"x"}`,
		`{"type":"docker-result","status":"OK","body":""}`,
		`{"type":"docker-result","requestId":"` + r1 + `"}`,
		`{"type":"docker-result","requestId":"` + r1 + `","status":"MAYBE"}`,
	} {
		if got := reason(t, text); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", text, got)
		}
	}
	if _, err := protocol.Encode(protocol.Docker{RequestID: "req-1", Op: protocol.DockerStop}); err == nil {
		t.Error("a docker frame without a uuid encodes")
	}
}

func TestAnEstateOrInventoryWithoutItsListIsMalformedNeverEmpty(t *testing.T) {
	for _, text := range []string{
		`{"type":"estate","purges":[]}`,
		`{"type":"inventory","volumes":[]}`,
		`{"type":"inventory","leases":[]}`,
		`{"type":"estate","leases":[null]}`,
	} {
		if got := reason(t, text); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", text, got)
		}
	}
	e := decode(t, `{"type":"estate","leases":[]}`).(protocol.Estate)
	if e.Purges == nil || len(e.Purges) != 0 || e.HostCleanup != nil {
		t.Errorf("absent purges are empty and hostCleanup nil: %+v", e)
	}
}

func TestLeasesOfTheRemovedSlotTypesAreDroppedFromTheEstate(t *testing.T) {
	e := decode(t, `{"type":"estate","leases":[`+
		`{"leaseId":"a","slotType":"CI","desired":"RUNNING"},`+
		`{"leaseId":"b","slotType":"AGENT","desired":"RUNNING"},`+
		`{"leaseId":"d","slotType":"DESK","desired":"RUNNING"},`+
		`{"leaseId":"c","slotType":"WORKSPACE","desired":"ENDED"}]}`).(protocol.Estate)
	if len(e.Leases) != 1 || e.Leases[0].LeaseID != "c" {
		t.Errorf("leases %+v", e.Leases)
	}
	if got := reason(t, `{"type":"estate","leases":[{"leaseId":"a","slotType":"BUILD","desired":"ENDED"}]}`); got != protocol.ReasonMalformed {
		t.Errorf("another unknown slot type: %s", got)
	}
}

func TestAMissingLeaseTypeDesiredSpecHashOrImageIsMalformed(t *testing.T) {
	spec := `"spec":{"image":"i","env":{},"user":null,"limits":{}}`
	for _, lease := range []string{
		`{"slotType":"WORKSPACE","desired":"ENDED"}`,
		`{"leaseId":" ","slotType":"WORKSPACE","desired":"ENDED"}`,
		`{"leaseId":"a","desired":"ENDED"}`,
		`{"leaseId":"a","slotType":"WORKSPACE"}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"PAUSED"}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h"}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING",` + spec + `}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":" "}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h",` + spec + `,"generation":-1}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","mountPolicy":"NONE"}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","project":""}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","project":" "}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","project":"../p"}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","project":"-p"}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","project":"p\n"}}`,
		`{"leaseId":"a","slotType":"WORKSPACE","desired":"RUNNING","specHash":"h","spec":{"image":"i","project":{"id":"p"}}}`,
		`{"leaseId":"a","slotType":"IMAGE_BUILD","desired":"ENDED","imageBuild":{"tags":["x"]}}`,
		`{"leaseId":"a","slotType":"IMAGE_BUILD","desired":"ENDED","imageBuild":{"worktree":"../x"}}`,
		`{"leaseId":"a","slotType":"IMAGE_BUILD","desired":"ENDED","imageBuild":{"push":true}}`,
	} {
		if got := reason(t, `{"type":"estate","leases":[`+lease+`]}`); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", lease, got)
		}
	}
	// An ended entry needs no spec, and its blank memory and role are none.
	e := decode(t, `{"type":"estate","leases":[{"leaseId":"a","slotType":"WORKSPACE","desired":"ENDED","memory":"","role":" "}]}`).(protocol.Estate)
	if e.Leases[0].Memory != nil || e.Leases[0].Role != nil {
		t.Errorf("blank memory or role kept: %+v", e.Leases[0])
	}
}

func TestARepositoryThisVersionCannotReadIsReadAsNoneAndTheEstateStands(t *testing.T) {
	for _, repo := range []string{`"x"`, `{"projectId":1,"name":"n"}`, `{"projectId":"p"}`, `{"projectId":"p","name":"n.git"}`, `{"projectId":"../p","name":"n"}`} {
		e := decode(t, `{"type":"estate","leases":[{"leaseId":"a","slotType":"RELEASE","desired":"ENDED","repository":`+repo+`}]}`).(protocol.Estate)
		if e.Leases[0].Repository != nil {
			t.Errorf("%s read as %+v", repo, e.Leases[0].Repository)
		}
	}
	if _, err := protocol.Encode(protocol.Estate{Leases: []protocol.LeaseEntry{{LeaseID: "a", SlotType: protocol.SlotRelease,
		Desired: protocol.DesiredEnded, Repository: &protocol.LeaseRepository{ProjectID: "p", Name: "n.git"}}}}); err == nil {
		t.Error("an unreadable repository encodes")
	}
}

func TestTheTolerantEnumsReadAnUnknownValueAsTheSafeOne(t *testing.T) {
	l := decode(t, `{"type":"loginState","claude":"present","kimi":"MAYBE"}`).(protocol.LoginState)
	if l.Claude != protocol.LoginUnknown || l.Kimi != protocol.LoginUnknown || l.Agy != protocol.LoginUnknown {
		t.Errorf("login presences %+v", l)
	}
	r := decode(t, `{"type":"retire","reason":"x","kind":"EXPLODED"}`).(protocol.Retire)
	if r.Kind != protocol.RetireSuperseded {
		t.Errorf("kind %s", r.Kind)
	}
}

func TestALoginStateWithoutAgyReadsItAsUnknown(t *testing.T) {
	l := decode(t, `{"type":"loginState","claude":"PRESENT","kimi":"ABSENT","checkedAt":null,"volume":null}`).(protocol.LoginState)
	if l.Claude != protocol.LoginPresent || l.Kimi != protocol.LoginAbsent || l.Agy != protocol.LoginUnknown {
		t.Errorf("login presences %+v", l)
	}
}

func TestASecretFilesThatIsNoBooleanIsMalformed(t *testing.T) {
	base := `{"type":"exec","requestId":"` + r1 + `","op":"START","leaseId":"l","execId":"e","argv":["x"]`
	for _, v := range []string{`"true"`, `1`, `"yes"`} {
		if got := reason(t, base+`,"secretFiles":`+v+`}`); got != protocol.ReasonMalformed {
			t.Errorf("secretFiles %s: %s", v, got)
		}
	}
	e := decode(t, base+`,"secretFiles":false,"secretEnv":"yes"}`).(protocol.Exec)
	if e.SecretFiles || e.SecretEnv != nil {
		t.Errorf("%+v", e)
	}
	for _, text := range []string{
		`{"type":"exec","requestId":"` + r1 + `","op":"START","leaseId":"l","execId":"e"}`,
		`{"type":"exec","requestId":"` + r1 + `","op":"LOG_PAGE","leaseId":"l"}`,
		`{"type":"exec","requestId":"` + r1 + `","op":"LOG_PAGE","leaseId":"l","execId":"e","offset":-1}`,
		`{"type":"exec","requestId":"` + r1 + `","op":"STATES"}`,
	} {
		if got := reason(t, text); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", text, got)
		}
	}
}

func TestTheAckExtensionsAreReadAsTheRunnerReadsThem(t *testing.T) {
	a := decode(t, `{"type":"ack","capabilityVersion":1,"slots":"x","slotImages":{"workspace":"w","desk":"d","ci":"c","agent":"a"},`+
		`"nodeMirror":{"git":false,"image":"ignored"},"nodeMirrorResets":{"git":2.0},"builderMemory":0}`).(protocol.Ack)
	if a.SlotImages != (protocol.SlotImages{Workspace: a.SlotImages.Workspace}) || a.SlotImages.Workspace == nil || *a.SlotImages.Workspace != "w" {
		t.Errorf("slot images %+v", a.SlotImages)
	}
	if a.Slots != 0 || a.AdoptedLeases != nil || a.RegistryMirrors != nil || a.BuilderMemory != nil {
		t.Errorf("%+v", a)
	}
	if !reflect.DeepEqual(*a.NodeMirror, protocol.NodeMirror{}) || a.NodeMirrorResets.Git != 2 {
		t.Errorf("mirror %+v resets %+v", a.NodeMirror, a.NodeMirrorResets)
	}
	for _, ext := range []string{
		`"builderMemory":1.5`, `"builderMemory":-1`, `"builderMemory":"8000"`,
		`"nodeMirror":{"git":"true"}`, `"nodeMirrorResets":{"git":1.5}`, `"nodeMirrorResets":{"images":-1}`,
		`"slotImages":"w"`, `"registryMirrors":[]`,
	} {
		if got := reason(t, `{"type":"ack","capabilityVersion":1,"slots":1,`+ext+`}`); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", ext, got)
		}
	}
	if s := (protocol.NodeMirror{Git: true, ClientSecret: protocol.Ptr("s3cr3t")}).String(); strings.Contains(s, "s3cr3t") {
		t.Errorf("a node mirror prints its secret: %s", s)
	}
}

func TestAnInventorysNodeThatIsNoObjectIsNoneAndItsDigestIsTrimmed(t *testing.T) {
	inv := decode(t, `{"type":"inventory","leases":[{"leaseId":"l","state":"EXITED","digest":"  sha256:ab \n"},`+
		`{"leaseId":"m","state":"EXITED","digest":"  "}],"volumes":[],"node":[1]}`).(protocol.Inventory)
	if inv.Node != nil || *inv.Leases[0].Digest != "sha256:ab" || inv.Leases[1].Digest != nil {
		t.Errorf("%+v", inv)
	}
	if got := reason(t, `{"type":"inventory","leases":[],"volumes":[],"node":{"cpuCount":"16"}}`); got != protocol.ReasonMalformed {
		t.Errorf("a node fact that is no number: %s", got)
	}
}

func TestStringsAreEscapedAsJacksonEscapesThem(t *testing.T) {
	got, err := protocol.Encode(protocol.SignIn{SignInID: "<&> é", Harness: "a\"b\\c\td\x01"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"signIn","signInId":"<&>` + " é" + `","harness":"a\"b\\c\td\u0001"}`
	if string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestASignInsRenewIsWrittenOnlyWhenTrue(t *testing.T) {
	const plain = `{"type":"signIn","signInId":"s","harness":"claude"}`
	const renew = `{"type":"signIn","signInId":"s","harness":"claude","renew":true}`
	for want, frame := range map[string]protocol.SignIn{
		plain: {SignInID: "s", Harness: "claude"},
		renew: {SignInID: "s", Harness: "claude", Renew: true},
	} {
		got, err := protocol.Encode(frame)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("got %s\nwant %s", got, want)
		}
	}
	if s := decode(t, renew).(protocol.SignIn); !s.Renew {
		t.Errorf("decoded: %+v", s)
	}
	for _, in := range []string{
		plain,
		`{"type":"signIn","signInId":"s","harness":"claude","renew":null}`,
		`{"type":"signIn","signInId":"s","harness":"claude","renew":"true"}`,
	} {
		if s := decode(t, in).(protocol.SignIn); s.Renew {
			t.Errorf("%s: %+v", in, s)
		}
	}
}

func TestRenewsSignInIsWrittenAfterPullsBeforeDrainOnlyWhenTrue(t *testing.T) {
	got, err := protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{RenewsSignIn: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"pullsBeforeDrain":false,"renewsSignIn":true}`) {
		t.Errorf("hello: %s", got)
	}
	if h := decode(t, string(got)).(protocol.Hello); !h.Capabilities.RenewsSignIn {
		t.Errorf("decoded: %+v", h.Capabilities)
	}
	got, err = protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "renewsSignIn") {
		t.Errorf("hello: %s", got)
	}
	if h := decode(t, string(got)).(protocol.Hello); h.Capabilities.RenewsSignIn {
		t.Errorf("decoded: %+v", h.Capabilities)
	}
}

func TestNumbersAreWrittenAsJavaWritesThem(t *testing.T) {
	for in, want := range map[float64]string{
		0: "0.0", 2: "2.0", 37.5: "37.5", 0.001: "0.001", 0.0001: "1.0E-4", 1e7: "1.0E7",
		9999999.5: "9999999.5", 12345678.9: "1.23456789E7", -3.25: "-3.25", 1e21: "1.0E21",
	} {
		got, err := protocol.Encode(protocol.Usage{CPUBusyPercent: protocol.Ptr(in)})
		if err != nil {
			t.Fatal(err)
		}
		if w := `{"type":"usage","cpuBusyPercent":` + want + `}`; string(got) != w {
			t.Errorf("%v: got %s want %s", in, got, w)
		}
	}
	// A whole number sent where an int is read is cut as Java's (int) cut it.
	u := decode(t, `{"type":"usage","cpuCount":16.9,"memoryTotalBytes":1e3}`).(protocol.Usage)
	if *u.CPUCount != 16 || *u.MemoryTotalBytes != 1000 {
		t.Errorf("%+v", u)
	}
	// A check's data keeps its numbers as Java reads and writes them.
	h := decode(t, `{"type":"healthChecked","ok":true,"checks":[{"name":"n","ok":true,"data":{"b":1e3,"a":[1,0.5]}}]}`)
	got, _ := protocol.Encode(h)
	if want := `{"type":"healthChecked","ok":true,"detail":null,"checks":[{"name":"n","ok":true,"detail":null,"data":{"a":[1,0.5],"b":1000.0}}]}`; string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestAHelloIsReadAsTheHostReadsIt(t *testing.T) {
	h := decode(t, `{"type":"hello","runnerVersion":"v","capabilityVersion":1,"slots":2,`+
		`"capabilities":{"docker":true,"arch":"amd64","os":"linux","labels":{"x":"y"},"slots":2,"future":1},"heldLeases":["a",null]}`).(protocol.Hello)
	if !reflect.DeepEqual(h.HeldLeases, []string{"a", ""}) || h.Capabilities.KVM || h.Capabilities.PullsBeforeDrain || h.Capabilities.EngineID != nil {
		t.Errorf("%+v %+v", h, h.Capabilities)
	}
	if got := reason(t, `{"type":"hello","capabilities":{"labels":[]}}`); got != protocol.ReasonMalformed {
		t.Errorf("labels that are no object: %s", got)
	}
	if got := reason(t, `{"type":"hello","capabilities":"x"}`); got != protocol.ReasonMalformed {
		t.Errorf("capabilities that are no object: %s", got)
	}
}

func TestPullsBeforeDrainIsWrittenAfterKvmAndUpgradeReadyAlwaysNamesItsVersion(t *testing.T) {
	got, err := protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{PullsBeforeDrain: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"kvm":false,"pullsBeforeDrain":true}`) {
		t.Errorf("hello: %s", got)
	}
	if h := decode(t, string(got)).(protocol.Hello); !h.Capabilities.PullsBeforeDrain {
		t.Errorf("decoded: %+v", h.Capabilities)
	}
	got, err = protocol.Encode(protocol.UpgradeReady{})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"upgradeReady","version":null}`; string(got) != want {
		t.Errorf("got %s want %s", got, want)
	}
	if u := decode(t, string(got)).(protocol.UpgradeReady); u.Version != nil {
		t.Errorf("decoded: %+v", u)
	}
}

func TestASignInFrameWithoutItsIdHarnessCodeOrAKnownStateIsMalformed(t *testing.T) {
	const s1 = "0b9c7a3e-5d1f-4e2a-9b8c-7d6e5f4a3b2c"
	for _, text := range []string{
		`{"type":"signIn","harness":"claude"}`,
		`{"type":"signIn","signInId":"` + s1 + `"}`,
		`{"type":"signInCode","signInId":"` + s1 + `"}`,
		`{"type":"signInCode","code":"abc"}`,
		`{"type":"signInCancel"}`,
		`{"type":"signInProgress","signInId":"` + s1 + `"}`,
		`{"type":"signInProgress","signInId":"` + s1 + `","state":"WAITING"}`,
		`{"type":"signInProgress","state":"STARTING"}`,
	} {
		if got := reason(t, text); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", text, got)
		}
	}
	if s := (protocol.SignInCode{SignInID: s1, Code: "secret-code"}).String(); strings.Contains(s, "secret-code") {
		t.Errorf("a sign-in code prints its code: %s", s)
	}
}

func TestTheNodesCpuAndIoPressureAreWrittenOnlyWhenSetAndReadWhenPresent(t *testing.T) {
	enc := func(n protocol.NodeMemory) string {
		b, err := protocol.Encode(protocol.Inventory{Leases: []protocol.LeaseReport{}, Volumes: []string{}, Node: &n})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cpu, io, load := 1.5, 37.0, 3.5
	without := enc(protocol.NodeMemory{CPULoad1: &load})
	if strings.Contains(without, "Pressure") || !strings.Contains(without, `"cpuLoad1":3.5}`) {
		t.Errorf("without the pressures: %s", without)
	}
	with := enc(protocol.NodeMemory{CPULoad1: &load, CPUPressureSomeAvg10: &cpu, IOPressureFullAvg60: &io})
	if !strings.Contains(with, `"cpuLoad1":3.5,"cpuPressureSomeAvg10":1.5,"ioPressureFullAvg60":37.0}`) {
		t.Errorf("with the pressures: %s", with)
	}
	n := decode(t, with).(protocol.Inventory).Node
	if n.CPUPressureSomeAvg10 == nil || *n.CPUPressureSomeAvg10 != 1.5 || n.IOPressureFullAvg60 == nil || *n.IOPressureFullAvg60 != 37 {
		t.Errorf("decoded: %+v", n)
	}
	old := decode(t, without).(protocol.Inventory).Node
	if old.CPUPressureSomeAvg10 != nil || old.IOPressureFullAvg60 != nil {
		t.Errorf("a node without them reads as nil: %+v", old)
	}
}

// qits-4739: a spec's project is written only when set, and a bad one is refused, never dropped.
func TestASpecsProjectIsWrittenOnlyWhenSetAndABadOneIsRefused(t *testing.T) {
	estate := func(project *string) protocol.Estate {
		return protocol.Estate{Leases: []protocol.LeaseEntry{{
			LeaseID: "a", SlotType: protocol.SlotWorkspace, Desired: protocol.DesiredRunning, SpecHash: protocol.Ptr("h"),
			Spec: &protocol.LeaseSpec{Image: "i", Project: project},
		}}}
	}
	for _, id := range []string{"p", "3f2a9c14-7d5e-4b86-9a01-c2d3e4f50617", "A_b-9", strings.Repeat("p", 64)} {
		got, err := protocol.Encode(estate(&id))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), `"oomScoreAdj":null},"project":"`+id+`"}`) {
			t.Errorf("%s: %s", id, got)
		}
		back := decode(t, string(got)).(protocol.Estate).Leases[0].Spec.Project
		if back == nil || *back != id {
			t.Errorf("%s decoded as %v", id, back)
		}
	}
	got, err := protocol.Encode(estate(nil))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "project") {
		t.Errorf("a spec without a project: %s", got)
	}
	if p := decode(t, string(got)).(protocol.Estate).Leases[0].Spec.Project; p != nil {
		t.Errorf("an absent project decoded as %q", *p)
	}
	for _, id := range []string{"", " ", "-p", "_p", "a/b", "a.b", "../p", "p\n", strings.Repeat("p", 65)} {
		if _, err := protocol.Encode(estate(&id)); err == nil {
			t.Errorf("project %q encodes", id)
		}
	}
}

// qits-4739: a runner that does not say projectSessions does not have it.
func TestAnAbsentProjectSessionsIsFalseAndItIsAlwaysWritten(t *testing.T) {
	if h := decode(t, `{"type":"hello","capabilities":{"releaseIsolation":true}}`).(protocol.Hello); h.Capabilities.ProjectSessions {
		t.Errorf("%+v", h.Capabilities)
	}
	for v, want := range map[bool]string{true: `"projectSessions":true`, false: `"projectSessions":false`} {
		got, err := protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{ProjectSessions: v}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), want) {
			t.Errorf("hello: %s", got)
		}
		if h := decode(t, string(got)).(protocol.Hello); h.Capabilities.ProjectSessions != v {
			t.Errorf("decoded: %+v", h.Capabilities)
		}
	}
}
