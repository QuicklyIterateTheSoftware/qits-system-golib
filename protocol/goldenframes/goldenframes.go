// Package goldenframes holds the target runner's golden wire frames: one JSON
// text frame per frame variant, in both directions. They are what the protocol
// package's tests decode and re-encode byte for byte, and what the other Go
// sides of the wire (qits-system-goservice, qits-system-runner-godaemon) can
// test their own encoding against.
//
// This copy is the one the Go sides read. The Java runner
// (qits-system-runner-daemon) is being archived (qits-4294) and its copy is no
// longer kept in step; a frame added since, such as sign-in-progress-expired
// (qits-4817), exists only here. See README.md.
package goldenframes

import (
	"embed"
	"io/fs"
	"path"
	"strings"
)

// FS holds the frames as frames/<name>.json, each compact JSON and a newline.
//
//go:embed frames/*.json
var FS embed.FS

// Names is every golden frame's name (its file name without .json), sorted.
func Names() []string {
	entries, err := fs.ReadDir(FS, "frames")
	if err != nil {
		panic(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	return names
}

// Frame is the golden frame name's bytes, its trailing newline included.
func Frame(name string) ([]byte, error) {
	return FS.ReadFile(path.Join("frames", name+".json"))
}
