package systemgolib

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestTheDomainIsWrittenOnlyInGoModAndImports holds the owner ruling of epic
// qits-3101: the module path is qits.<QITS_DOMAIN>/<repository>, and the
// domain is written nowhere else but in import paths, which must name the
// platform's modules. A domain change then rewrites go.mod and the imports
// (see README.md, "Module path"). testdata holds qits-system's own recordings
// and is not checked.
func TestTheDomainIsWrittenOnlyInGoModAndImports(t *testing.T) {
	raw, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module qits\.([a-z0-9.-]+)/qits-system-golib$`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("go.mod's module line is not qits.<domain>/qits-system-golib")
	}
	domain := string(m[1])

	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == ".qits-reports" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if path == "go.mod" || path == "go.sum" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(content)
		if strings.HasSuffix(path, ".go") {
			text = withoutImports(t, path, content)
		}
		if strings.Contains(text, domain) {
			t.Errorf("%s writes the domain %q outside an import; derive it from QITS_DOMAIN instead", path, domain)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// withoutImports is a Go file with its import paths blanked.
func withoutImports(t *testing.T, path string, src []byte) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := append([]byte(nil), src...)
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if !strings.HasPrefix(p, "qits.") {
			continue
		}
		start, end := fset.Position(imp.Path.Pos()).Offset, fset.Position(imp.Path.End()).Offset
		for i := start; i < end; i++ {
			out[i] = ' '
		}
	}
	return string(out)
}
