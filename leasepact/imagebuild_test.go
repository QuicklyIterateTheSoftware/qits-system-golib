package leasepact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"qits.wohlben.eu/qits-integrations-golib/contracts"
)

// imageBuildMasters are golden masters as qits-system will record the two
// image build calls (qits-5338); the copy in testdata does not hold them yet.
func imageBuildMasters() fstest.MapFS {
	const index = `{"formatVersion":1,"provider":"qits-system","publishesRecorded":true,"states":[
	 {"name":"a build","slug":"a-build","params":{"leaseId":"00000000-0000-4000-8000-000000000002","buildId":"image-1","authorization":"Bearer t"},"dependsOn":[],"operations":[
	  {"operationId":"beginLeaseImageBuild","method":"PUT","path":"/system/api/leases/{leaseId}/image-builds/{buildId}","body":{"image":"qits/x"},"status":200,"file":"a-build/begin.json"},
	  {"operationId":"endLeaseImageBuild","method":"DELETE","path":"/system/api/leases/{leaseId}/image-builds/{buildId}","status":204}]},
	 {"name":"a refused build","slug":"a-refused-build","params":{"leaseId":"00000000-0000-4000-8000-000000000002","buildId":"image-1","authorization":"Bearer t"},"dependsOn":[],"operations":[
	  {"operationId":"beginLeaseImageBuild","method":"PUT","path":"/system/api/leases/{leaseId}/image-builds/{buildId}","body":{"image":"qits/x"},"status":409,"file":"a-refused-build/begin.json"}]}]}`
	return fstest.MapFS{
		"golden-masters/index.json":                 {Data: []byte(index)},
		"golden-masters/a-build/begin.json":         {Data: []byte(`{"address":"tcp://buildkit:1234","detail":null}`)},
		"golden-masters/a-refused-build/begin.json": {Data: []byte(`{"code":"IMAGE_BUILD_REFUSED","message":"the disk is short"}`)},
	}
}

// The two calls run against the pact mock server and land in the pact.
func TestTheImageBuildCallsWriteTheirPact(t *testing.T) {
	root := consumerRepo(t, "qits-release-service")
	t.Setenv(contracts.UpdateEnv, "true")
	step := contracts.OnSchedule("ReleaseSteps.run")
	p := Pact(t, imageBuildMasters(),
		Row{Trigger: step, State: "a build", Call: BeginLeaseImageBuild},
		Row{Trigger: step, State: "a build", Call: EndLeaseImageBuild},
		Row{Trigger: step, State: "a refused build", Call: BeginLeaseImageBuild, Variant: "refused"},
	)
	p.Run(t)
	if t.Failed() {
		return
	}
	raw, err := os.ReadFile(filepath.Join(root, contracts.PactsDir, p.File()))
	if err != nil {
		t.Fatal(err)
	}
	var pact struct {
		Interactions []struct {
			Request  struct{ Method string }
			Response struct {
				Status int
				Body   struct{ Content map[string]any }
			}
		}
	}
	if err := json.Unmarshal(raw, &pact); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, i := range pact.Interactions {
		seen[i.Request.Method]++
		if i.Response.Status == 200 && i.Response.Body.Content["address"] != "tcp://buildkit:1234" {
			t.Errorf("begin answers %v", i.Response.Body.Content)
		}
		if i.Response.Status == 409 && i.Response.Body.Content["code"] != "IMAGE_BUILD_REFUSED" {
			t.Errorf("a refused begin answers %v", i.Response.Body.Content)
		}
	}
	if !reflect.DeepEqual(seen, map[string]int{"PUT": 2, "DELETE": 1}) {
		t.Errorf("interactions: %v", seen)
	}
}

// Golden masters without the calls fail only a pact that names them.
func TestOnlyAConsumerOfTheImageBuildCallsNeedsThemRecorded(t *testing.T) {
	_, g := masters(t)
	if _, err := goldenRows(g, []Row{{Trigger: start, State: RunningReleaseLease, Call: ResizeLeaseMemory}}); err != nil {
		t.Errorf("a row of another call: %v", err)
	}
	_, err := goldenRows(g, []Row{{Trigger: start, State: DeclaredTarget, Call: BeginLeaseImageBuild}})
	if err == nil || !strings.Contains(err.Error(), "records the state without the operation") {
		t.Errorf("err = %v", err)
	}
}
