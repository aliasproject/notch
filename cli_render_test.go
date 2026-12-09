package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// notch render prints one frame from the database: the right size, the
// same frame for the same database and time, for every tab (ALI-2994).
func TestRender_PrintsAFrame(t *testing.T) {
	path := emptyDB(t)
	const at = "2026-06-17T14:30:00Z"
	notchAt(t, path, at, "seed", "--sample")
	wants := map[string][]string{
		"timers":  {"Pricing page layout", "1:23:46", "Logo explorations"},
		"clients": {"Harbor & Pine", "Fieldnote Studio"},
		"reports": {"BY DAY", "BY CLIENT AND PROJECT", "$1,057.50"},
	}
	for tab, want := range wants {
		out := notchAt(t, path, at, "render", "--tab", tab, "--width", "100", "--height", "30", "--plain")
		frame := strings.TrimSuffix(out, "\n")
		lines := strings.Split(frame, "\n")
		if len(lines) != 30 {
			t.Errorf("%s: %d lines, want 30", tab, len(lines))
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w != 100 {
				t.Errorf("%s: line %d is %d wide: %q", tab, i, w, l)
			}
		}
		if strings.Contains(frame, "\x1b[") {
			t.Errorf("%s: --plain left escape codes in", tab)
		}
		for _, s := range want {
			if !strings.Contains(frame, s) {
				t.Errorf("%s: missing %q:\n%s", tab, s, frame)
			}
		}
		if again := notchAt(t, path, at, "render", "--tab", tab, "--width", "100", "--height", "30", "--plain"); again != out {
			t.Errorf("%s: two renders at the same time differ", tab)
		}
	}
	failCLI(t, path, "want timers, clients or reports", "render", "--tab", "settings")
	failCLI(t, path, "--width must be", "render", "--width", "5")
	failCLI(t, path, "--width must be", "render", "--width", "40") // too small for the TUI, not just tiny
	failCLI(t, path, "--width must be", "render", "--height", "10")
}
