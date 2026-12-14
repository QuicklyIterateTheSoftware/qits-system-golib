package leases

import (
	"encoding/json"
	"strings"
	"testing"
)

// qits-3883: tags and the layer cache travel on the lease, and are left out when unset.
func TestImageBuildCarriesTagsAndCache(t *testing.T) {
	b, err := json.Marshal(ImageBuild{Image: "r/x:1", Push: true, Tags: []string{"r/x:latest"}, CacheFrom: "r/x:latest", CacheInline: true})
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{`"tags":["r/x:latest"]`, `"cacheFrom":"r/x:latest"`, `"cacheInline":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %s", got, want)
		}
	}
	b, _ = json.Marshal(ImageBuild{Image: "r/x:1"})
	for _, absent := range []string{"tags", "cacheFrom", "cacheInline"} {
		if strings.Contains(string(b), absent) {
			t.Errorf("%s carries %s unset", b, absent)
		}
	}
}
