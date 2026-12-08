package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func plainText(s string) string { return ansiRE.ReplaceAllString(s, "") }

// seedSample fills d with the design board's sample week: a running timer
// on Harbor & Pine, two more entries today, and earlier ones this week. Days
// before today are placed at fixed clock times; today's finished entries sit
// just before the running timer.
func seedSample(t *testing.T, d *db.DB, now time.Time) {
	t.Helper()
	client := func(name string, rate float64) int64 {
		c, err := d.CreateClient(name, rate)
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	project := func(clientID int64, name string) int64 {
		p, err := d.CreateProject(clientID, name)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	harbor, field, internal := client("Harbor & Pine", 120), client("Fieldnote Studio", 95), client("Internal", 0)
	web, booking := project(harbor, "Website rebuild"), project(harbor, "Booking app")
	brand, notch := project(field, "Brand refresh"), project(internal, "notch")

	add := func(pid int64, task, notes string, start time.Time, d2 time.Duration, invoiced, paid bool) {
		end := start.Add(d2)
		e, err := d.AddEntry(pid, task, notes, start, &end)
		if err != nil {
			t.Fatal(err)
		}
		if invoiced || paid {
			e.Invoiced, e.Paid = invoiced, paid
			if err := d.UpdateEntry(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	day := func(back int, h, m int) time.Time {
		y, mo, dd := now.AddDate(0, 0, -back).Date()
		return time.Date(y, mo, dd, h, m, 0, 0, time.Local)
	}
	running := now.Add(-(1*time.Hour + 23*time.Minute + 46*time.Second))
	add(web, "Homepage hero and nav", "", running.Add(-4*time.Hour), 105*time.Minute, false, false)
	add(brand, "Logo explorations", "Three directions, one to keep.", running.Add(-2*time.Hour), 90*time.Minute, false, false)
	add(booking, "Calendar sync bug", "", day(1, 13, 0), 200*time.Minute, true, false)
	add(web, "Homepage hero and nav", "", day(1, 9, 0), 105*time.Minute, true, false)
	add(notch, "Bar widget panel", "", day(3, 10, 0), 130*time.Minute, false, false)
	add(brand, "Moodboard review call", "", day(4, 15, 0), time.Hour, true, true)
	if _, err := d.AddEntry(web, "Pricing page layout", "", running, nil); err != nil {
		t.Fatal(err)
	}
}

// sampleNow is the sample's fixed clock: a Wednesday afternoon mid-month,
// so every sample entry falls in this month whatever the date the tests
// run (ALI-2721). Today's and yesterday's entries are in this week; the
// ones three and four days back (Sunday and Saturday) are in last week.
var sampleNow = time.Date(2026, time.June, 17, 14, 30, 0, 0, time.Local)

// sampleApp is the app at w×h on the sample data, Timers tab, All range,
// with the cursor on "Logo explorations", seeded and drawn at sampleNow.
func sampleApp(t *testing.T, w, h int) AppModel {
	t.Helper()
	d := newTestDB(t)
	seedSample(t, d, sampleNow)
	m, err := NewAt(d, func() time.Time { return sampleNow })
	if err != nil {
		t.Fatal(err)
	}
	step := func(msg tea.Msg) {
		u, _ := m.Update(msg)
		m = u.(AppModel)
	}
	step(tea.WindowSizeMsg{Width: w, Height: h})
	step(m.timers.Init()())
	step(runeKey('a'))
	step(runeKey('j'))
	step(runeKey('j'))
	return m
}

// TestRenderSample checks the Timers screen fills the terminal exactly at
// the board's two sizes, and writes plain-text renders to
// $NOTCH_RENDER_DIR, when set, for comparing with the design boards.
func TestRenderSample(t *testing.T) {
	for _, size := range [][2]int{{140, 40}, {90, 32}} {
		w, h := size[0], size[1]
		m := sampleApp(t, w, h)
		out := m.View()
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%d×%d: %d lines, want %d", w, h, len(lines), h)
		}
		for i, l := range lines {
			if lw := lipgloss.Width(l); lw != w {
				t.Errorf("%d×%d: line %d is %d wide: %q", w, h, i, lw, plainText(l))
			}
		}
		if dir := os.Getenv("NOTCH_RENDER_DIR"); dir != "" {
			name := filepath.Join(dir, fmt.Sprintf("ali-2615-%dx%d.txt", w, h))
			if err := os.WriteFile(name, []byte(plainText(out)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// sampleClients is the app at w×h on the sample data, on the Clients tab
// with Harbor & Pine selected.
func sampleClients(t *testing.T, w, h int) AppModel {
	t.Helper()
	m := sampleApp(t, w, h)
	for _, msg := range []tea.Msg{runeKey('2'), m.clients.Init()()} {
		u, _ := m.Update(msg)
		m = u.(AppModel)
	}
	return m
}

// TestRenderClients checks the Clients screen fills the terminal exactly at
// the board's two sizes, and writes plain-text renders to
// $NOTCH_RENDER_DIR, when set.
func TestRenderClients(t *testing.T) {
	for _, size := range [][2]int{{140, 40}, {90, 32}} {
		w, h := size[0], size[1]
		m := sampleClients(t, w, h)
		out := m.View()
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%d×%d: %d lines, want %d", w, h, len(lines), h)
		}
		for i, l := range lines {
			if lw := lipgloss.Width(l); lw != w {
				t.Errorf("%d×%d: line %d is %d wide: %q", w, h, i, lw, plainText(l))
			}
		}
		if dir := os.Getenv("NOTCH_RENDER_DIR"); dir != "" {
			name := filepath.Join(dir, fmt.Sprintf("ali-2617-%dx%d.txt", w, h))
			if err := os.WriteFile(name, []byte(plainText(out)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestRenderReportsSample checks the Reports tab fills the terminal
// exactly at the board's two sizes, with the custom range modal open too,
// and writes plain-text renders to $NOTCH_RENDER_DIR, when set.
func TestRenderReportsSample(t *testing.T) {
	for _, size := range [][2]int{{140, 40}, {90, 32}} {
		w, h := size[0], size[1]
		m := sampleApp(t, w, h)
		u, cmd := m.Update(runeKey('3'))
		m = u.(AppModel)
		u, _ = m.Update(cmd())
		m = u.(AppModel)
		u, cmd = m.Update(runeKey('w'))
		m = u.(AppModel)
		u, _ = m.Update(cmd())
		m = u.(AppModel)
		for _, state := range []string{"report", "custom"} {
			if state == "custom" {
				u, _ = m.Update(runeKey('f'))
				m = u.(AppModel)
				if !m.activeViewBusy() {
					t.Fatalf("%d×%d: the custom range modal should capture keys", w, h)
				}
				// q types in it rather than quitting.
				if _, cmd := m.Update(runeKey('q')); cmd != nil {
					if _, quit := cmd().(tea.QuitMsg); quit {
						t.Errorf("%d×%d: q quit from the custom range modal", w, h)
					}
				}
			}
			out := m.View()
			lines := strings.Split(out, "\n")
			if len(lines) != h {
				t.Errorf("%d×%d %s: %d lines, want %d", w, h, state, len(lines), h)
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw != w {
					t.Errorf("%d×%d %s: line %d is %d wide: %q", w, h, state, i, lw, plainText(l))
				}
			}
			plain := plainText(out)
			for _, want := range []string{"BY DAY", "BY CLIENT AND PROJECT", "HOURS", "UNBILLED"} {
				if state == "report" && !strings.Contains(plain, want) {
					t.Errorf("%d×%d: missing %q:\n%s", w, h, want, plain)
				}
			}
			if dir := os.Getenv("NOTCH_RENDER_DIR"); dir != "" {
				name := filepath.Join(dir, fmt.Sprintf("ali-2618-%s-%dx%d.txt", state, w, h))
				if err := os.WriteFile(name, []byte(plain+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// runCmd runs cmd and every command a batch holds, and feeds their
// messages to m.
func runCmd(m AppModel, cmd tea.Cmd) AppModel {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			m = runCmd(m, c)
		}
	default:
		u, _ := m.Update(msg)
		m = u.(AppModel)
	}
	return m
}

// A write from another process (dbWatch) reloads the Reports tab too, so
// it and its export show the database as it is now.
func TestDBWatch_ReloadsReports(t *testing.T) {
	m := sampleApp(t, 140, 40)
	m.dbWatch = nil // no watcher to wait on in the test
	u, cmd := m.Update(runeKey('3'))
	m = runCmd(u.(AppModel), cmd)
	u, cmd = m.Update(runeKey('a')) // all time, whatever today's date
	m = runCmd(u.(AppModel), cmd)
	before := strings.Count(plainText(m.View()), "Late addition")
	c, err := m.db.CreateClient("Late addition", 10)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := m.db.CreateProject(c.ID, "Late addition project")
	start := sampleNow.Add(-2 * time.Hour)
	end := start.Add(time.Hour)
	if _, err := m.db.AddEntry(p.ID, "from the CLI", "", start, &end); err != nil {
		t.Fatal(err)
	}
	u, cmd = m.Update(dbWatchMsg{})
	m = runCmd(u.(AppModel), cmd)
	if after := strings.Count(plainText(m.View()), "Late addition"); before != 0 || after == 0 {
		t.Errorf("Reports should show the new client after dbWatch (before %d, after %d):\n%s", before, after, plainText(m.View()))
	}
}
