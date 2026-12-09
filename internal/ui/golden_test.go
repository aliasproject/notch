package ui

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// update rewrites the golden frames: go test ./internal/ui -update.
var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current frames")

// checkGolden compares a frame's plain text with testdata/<name>.golden
// (ALI-2994), or rewrites the file with -update. A changed frame fails
// with the first lines that differ, so a layout change shows in CI.
func checkGolden(t *testing.T, name, frame string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	got := plainText(frame) + "\n"
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/ui -update to write it)", err)
	}
	if got == string(want) {
		return
	}
	g, w := strings.Split(got, "\n"), strings.Split(string(want), "\n")
	var diff []string
	for i := 0; i < max(len(g), len(w)) && len(diff) < 12; i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			diff = append(diff, "line "+itoa(i+1)+":\n  want "+quoteLine(wl)+"\n  got  "+quoteLine(gl))
		}
	}
	t.Errorf("%s differs from %s (if the change is intended, rewrite it with -update):\n%s", name, path, strings.Join(diff, "\n"))
}

func quoteLine(s string) string { return "|" + s + "|" }

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}
