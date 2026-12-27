package protocol_test

import (
	"strings"
	"testing"

	"qits.wohlben.eu/qits-system-golib/protocol"
)

func TestSharedBuilderIsWrittenLastOnlyWhenTrue(t *testing.T) {
	got, err := protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{SharedBuilder: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"pullsBeforeDrain":false,"sharedBuilder":true}`) {
		t.Errorf("hello: %s", got)
	}
	if h := decode(t, string(got)).(protocol.Hello); !h.Capabilities.SharedBuilder {
		t.Errorf("decoded: %+v", h.Capabilities)
	}
	got, err = protocol.Encode(protocol.Hello{Capabilities: &protocol.Capabilities{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "sharedBuilder") {
		t.Errorf("hello: %s", got)
	}
	if h := decode(t, string(got)).(protocol.Hello); h.Capabilities.SharedBuilder {
		t.Errorf("decoded: %+v", h.Capabilities)
	}
}

func TestAnImageBuildWithoutItsIdsOpOrImageIsRefused(t *testing.T) {
	const id = `"requestId":"` + r1 + `"`
	for _, text := range []string{
		`{"type":"image-build","op":"END","leaseId":"l","buildId":"b"}`,
		`{"type":"image-build",` + id + `,"leaseId":"l","buildId":"b","image":"i"}`,
		`{"type":"image-build",` + id + `,"op":"STOP","leaseId":"l","buildId":"b","image":"i"}`,
		`{"type":"image-build",` + id + `,"op":"END","buildId":"b"}`,
		`{"type":"image-build",` + id + `,"op":"END","leaseId":"l","buildId":" "}`,
		`{"type":"image-build",` + id + `,"op":"BEGIN","leaseId":"l","buildId":"b","image":null}`,
		`{"type":"image-build",` + id + `,"op":"BEGIN","leaseId":"l","buildId":"b","image":" "}`,
		`{"type":"image-build-result","status":"OK"}`,
		`{"type":"image-build-result",` + id + `}`,
		`{"type":"image-build-result",` + id + `,"status":"MAYBE"}`,
	} {
		if got := reason(t, text); got != protocol.ReasonMalformed {
			t.Errorf("%s: %s", text, got)
		}
	}
	image := protocol.Ptr("i")
	for name, f := range map[string]protocol.Frame{
		"no request id":     protocol.SharedImageBuild{Op: protocol.ImageBuildEnd, LeaseID: "l", BuildID: "b"},
		"no op":             protocol.SharedImageBuild{RequestID: r1, LeaseID: "l", BuildID: "b", Image: image},
		"no lease":          protocol.SharedImageBuild{RequestID: r1, Op: protocol.ImageBuildBegin, BuildID: "b", Image: image},
		"no build":          protocol.SharedImageBuild{RequestID: r1, Op: protocol.ImageBuildBegin, LeaseID: "l", Image: image},
		"no image":          protocol.SharedImageBuild{RequestID: r1, Op: protocol.ImageBuildBegin, LeaseID: "l", BuildID: "b"},
		"no result request": protocol.ImageBuildResult{Status: protocol.StatusOK},
		"no status":         protocol.ImageBuildResult{RequestID: r1},
	} {
		if got, err := protocol.Encode(f); err == nil {
			t.Errorf("%s encodes: %s", name, got)
		}
	}
}

func TestAnEndCarriesNoImageAndABlankAddressIsNone(t *testing.T) {
	got, err := protocol.Encode(protocol.SharedImageBuild{RequestID: r1, Op: protocol.ImageBuildEnd, LeaseID: "l", BuildID: "b", Image: protocol.Ptr("i")})
	if err != nil || !strings.HasSuffix(string(got), `"buildId":"b","image":null}`) {
		t.Errorf("end: %s, %v", got, err)
	}
	if b := decode(t, `{"type":"image-build","requestId":"`+r1+`","op":"END","leaseId":"l","buildId":"b","image":"i"}`).(protocol.SharedImageBuild); b.Image != nil {
		t.Errorf("end: %+v", b)
	}
	if r := decode(t, `{"type":"image-build-result","requestId":"`+r1+`","status":"OK","address":" "}`).(protocol.ImageBuildResult); r.Address != nil || r.Detail != nil {
		t.Errorf("result: %+v", r)
	}
	got, err = protocol.Encode(protocol.ImageBuildResult{RequestID: r1, Status: protocol.StatusOK, Address: protocol.Ptr("")})
	if err != nil || !strings.HasSuffix(string(got), `"status":"OK","address":null,"detail":null}`) {
		t.Errorf("result: %s, %v", got, err)
	}
}
