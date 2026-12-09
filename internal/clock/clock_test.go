package clock

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInit(t *testing.T) {
	const at = "2026-06-17T14:30:00-07:00"
	want, _ := time.Parse(time.RFC3339, at)
	cases := []struct {
		name               string
		fake, testCLI, db  string
		fixed, warn, fails bool
	}{
		{name: "unset", testCLI: "1", db: "/tmp/x.db"},
		{name: "test run", fake: at, testCLI: "1", db: "/tmp/x.db", fixed: true},
		{name: "no NOTCH_TEST_CLI", fake: at, db: "/tmp/x.db", warn: true},
		{name: "no NOTCH_DB", fake: at, testCLI: "1", warn: true},
		{name: "not RFC 3339", fake: "2026-06-17 14:30", testCLI: "1", db: "/tmp/x.db", fails: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(Env, c.fake)
			t.Setenv("NOTCH_TEST_CLI", c.testCLI)
			t.Setenv("NOTCH_DB", c.db)
			defer func() { fixed = nil }()
			warning, err := Init()
			if (err != nil) != c.fails || (warning != "") != c.warn || Fixed() != c.fixed {
				t.Fatalf("Init() = %q, %v; fixed %v", warning, err, Fixed())
			}
			if c.fixed && (!Now().Equal(want) || Since(want) != 0) {
				t.Errorf("Now() = %v, want %v", Now(), want)
			}
			if !c.fixed && time.Since(Now()) > time.Minute {
				t.Errorf("Now() = %v, want the real time", Now())
			}
		})
	}
}

// TestOnlyClockReadsTheTime fails if code outside this package, other
// than tests, reads the real time directly: it has to go through
// clock.Now so ALIAS_FAKE_NOW reaches it.
func TestOnlyClockReadsTheTime(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	self, _ := filepath.Abs(".")
	banned := map[string]bool{"Now": true, "Since": true, "Until": true}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || path == self) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		timeName := ""
		for _, imp := range f.Imports {
			if imp.Path.Value == `"time"` {
				timeName = "time"
				if imp.Name != nil {
					timeName = imp.Name.Name
				}
			}
		}
		if timeName == "" {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == timeName && banned[sel.Sel.Name] {
				t.Errorf("%s: time.%s reads the real time; use clock.Now or clock.Since", rel, sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
