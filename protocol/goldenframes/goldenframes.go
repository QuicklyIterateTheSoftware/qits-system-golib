// Package goldenframes holds the target runner's golden wire frames: one JSON
// text frame per frame variant, in both directions. They are what the protocol
// package's tests decode and re-encode byte for byte, and what each Go side of
// the wire (qits-system-goservice and the Go runner, qits-system-runner-godaemon)
// tests its own encoding against.
//
// The files are the source, edited by hand together with the protocol codec;
// they were first written by the Java runner's codec, which this package was
// ported from, which was archived on 2026-12-23 (qits-4294). See README.md.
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
