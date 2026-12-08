package ui

// The Clients tab against the design canvas's "Redesign · TUI · Clients"
// board (ALI-2617): where its columns and pane sit at 140 columns, and the
// list alone, with → opening the pane, at 90.

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// col is the cell column where needle starts on line, or -1. The sample's
// text is all one cell wide per rune.
func col(line, needle string) int {
	i := strings.Index(line, needle)
	if i < 0 {
		return -1
	}
	return len([]rune(line[:i]))
}

// end is the column after needle's last cell, or -1.
func end(line, needle string) int {
	if c := col(line, needle); c >= 0 {
		return c + len([]rune(needle))
	}
	return -1
}

// moneyEndsAt reports whether the cells from to to hold an amount ("$…")
// right-aligned to end at to. It checks the column, not the amount: the
// sample's "this month" figures change with the date the test runs.
func moneyEndsAt(line string, from, to int) bool {
	r := []rune(line)
	if to > len(r) || r[to-1] == ' ' || (to < len(r) && r[to] != ' ') {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(string(r[from:to])), "$")
}

// lineWith is the first line holding needle.
func lineWith(t *testing.T, lines []string, needle string) string {
	t.Helper()
	for _, l := range lines {
		if strings.Contains(l, needle) {
			return l
		}
	}
	t.Fatalf("no line holds %q:\n%s", needle, strings.Join(lines, "\n"))
	return ""
}

func TestClientsLayout_140(t *testing.T) {
	m := sampleClients(t, 140, 40)
	lines := strings.Split(plainText(m.View()), "\n")

	title := lines[3]
	if !strings.HasPrefix(title, "  Clients  3 clients · this month ") || col(title, "╭─ Fieldnote Studio · projects ─") != 72 || end(title, "╮") != 138 {
		t.Errorf("title row: want the title at 2 and the pane from 72 to 137:\n%q", title)
	}
	head := lines[5]
	for _, c := range []struct {
		name     string
		at       int
		startCol bool
	}{
		{"CLIENT", 5, true}, {"RATE", 34, false}, {"HOURS", 45, false}, {"EARNED", 57, false}, {"UNBILLED", 68, false},
		{"PROJECT", 75, true},
	} {
		got := end(head, c.name)
		if c.startCol {
			got = col(head, c.name)
		}
		if got != c.at {
			t.Errorf("%s at %d, want %d (the board's column):\n%q", c.name, got, c.at, head)
		}
	}
	// The pane's HOURS and EARNED come after the list's.
	paneHead := string([]rune(head)[72:])
	if e := end(paneHead, "HOURS"); e+72 != 122 {
		t.Errorf("pane HOURS ends at %d, want 122:\n%q", e+72, head)
	}
	if e := end(paneHead, "EARNED"); e+72 != 135 {
		t.Errorf("pane EARNED ends at %d, want 135:\n%q", e+72, head)
	}
	if r := []rune(head); r[72] != '│' || r[137] != '│' {
		t.Errorf("pane sides at 72 and 137:\n%q", head)
	}

	row := lineWith(t, lines, "▌  Fieldnote Studio")
	if col(row, "▌") != 2 || col(row, "Fieldnote Studio") != 5 || end(row, "$95/h") != 34 || !moneyEndsAt(row, 45, 57) {
		t.Errorf("selected client row off the board's columns:\n%q", row)
	}
	if l := lineWith(t, lines, "1 project "); col(l, "1 project") != 5 {
		t.Errorf("project count at %d, want 5:\n%q", col(l, "1 project"), l)
	}
	if l := lineWith(t, lines, "Internal"); end(l, "—") != 34 {
		t.Errorf("a client with no rate shows — for it:\n%q", l)
	}
	for _, c := range []struct {
		needle string
		at     int
	}{{"+ Add project  a", 75}, {"Hourly rate    $95.00", 75}, {"Since ", 75}, {"All time       2:30:00 · $237.50", 75}, {"Unbilled       $142.50 · 1 entry", 75}} {
		if l := lineWith(t, lines, c.needle); col(l, c.needle) != c.at {
			t.Errorf("%q at %d, want %d:\n%q", c.needle, col(l, c.needle), c.at, l)
		}
	}
	if l := lineWith(t, lines, "Brand refresh"); col(l, "Brand refresh") != 75 || !moneyEndsAt(l, 122, 135) {
		t.Errorf("project row off the board's columns:\n%q", l)
	}
	keys := lines[len(lines)-1]
	for _, k := range []string{"n  new client", "a  add project", "e  edit", "→  projects", "d  delete", "? all keys"} {
		if !strings.Contains(keys, k) {
			t.Errorf("hotkey line is missing %q: %q", k, keys)
		}
	}
}

// At 90 columns the list takes the width; → opens the pane in its place,
// with its own cursor, and ← goes back.
func TestClientsLayout_90(t *testing.T) {
	m := sampleClients(t, 90, 32)
	lines := strings.Split(plainText(m.View()), "\n")
	if strings.Contains(strings.Join(lines, "\n"), "· projects") {
		t.Errorf("no pane beside the list at 90 columns:\n%s", strings.Join(lines, "\n"))
	}
	head := lineWith(t, lines, "CLIENT")
	if col(head, "CLIENT") != 5 || end(head, "UNBILLED") != 88 {
		t.Errorf("the list should span the width:\n%q", head)
	}

	m = m.press(tea.KeyMsg{Type: tea.KeyRight})
	lines = strings.Split(plainText(m.View()), "\n")
	top := lines[3]
	if col(top, "╭─ Fieldnote Studio · projects ─") != 2 || end(top, "╮") != 88 {
		t.Errorf("→ should open the pane across the width:\n%q", top)
	}
	if l := lineWith(t, lines, "▌ Brand refresh"); col(l, "▌") != 3 {
		t.Errorf("the pane's cursor sits in its gutter:\n%q", l)
	}
	for _, k := range []string{"n  new client", "a  add project", "e  edit", "d  delete", "←  clients"} {
		if !strings.Contains(lines[len(lines)-1], k) {
			t.Errorf("the pane's keys at 90 columns should offer %q: %q", k, lines[len(lines)-1])
		}
	}
	for i, l := range strings.Split(m.View(), "\n") {
		if w := len([]rune(plainText(l))); w != 90 {
			t.Errorf("line %d is %d wide", i, w)
		}
	}

	m = m.press(tea.KeyMsg{Type: tea.KeyLeft})
	if strings.Contains(plainText(m.View()), "· projects") {
		t.Error("← should go back to the list")
	}
}

// The project form opened from Clients makes the app busy: q types, and
// only ctrl+c quits.
func TestClients_QTypesInTheProjectForm(t *testing.T) {
	m := sampleClients(t, 140, 40).press(runeKey('a'))
	if !m.activeViewBusy() {
		t.Fatal("a should open New project and make the tab busy")
	}
	u, cmd := m.Update(runeKey('q'))
	m = u.(AppModel)
	if cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Fatal("q quit from the project form")
		}
	}
	if !strings.Contains(plainText(m.View()), "▌ q") {
		t.Errorf("q should type into Name:\n%s", plainText(m.View()))
	}
	if m.press(runeKey('3')).activeTab != TabClients {
		t.Error("3 should type in the form, not switch tabs")
	}
}

// An entry written elsewhere updates the Clients tab's totals while it's
// showing.
func TestClients_ReloadsOnDatabaseChange(t *testing.T) {
	m := sampleClients(t, 140, 40)
	m.dbWatch = nil // its wait would block the walk below
	_, cmd := m.Update(dbWatchMsg{})
	if cmd == nil {
		t.Fatal("want reload commands")
	}
	found := false
	var walk func(tea.Msg)
	walk = func(msg tea.Msg) {
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					walk(c())
				}
			}
			return
		}
		found = found || fmt.Sprintf("%T", msg) == "views.clientsDataMsg"
	}
	walk(tea.BatchMsg{cmd})
	if !found {
		t.Error("a database change on the Clients tab should reload it")
	}
}

// The project form's field errors are counted in the status line, as the
// client form's are.
func TestClients_ProjectFormErrorsCountInTheBottomBar(t *testing.T) {
	m := sampleClients(t, 140, 40).press(runeKey('a'), tea.KeyMsg{Type: tea.KeyEnter})
	if bar := plainText(m.renderBottomBar()); !strings.Contains(bar, "✕ 1 field needs fixing") {
		t.Errorf("want the Name error counted: %q", bar)
	}
}
