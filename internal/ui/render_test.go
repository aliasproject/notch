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

// sampleApp is the app at w×h on the sample data, Timers tab, All range,
// with the cursor on "Logo explorations".
func sampleApp(t *testing.T, w, h int) AppModel {
	t.Helper()
	d := newTestDB(t)
	seedSample(t, d, time.Now())
	m, err := New(d)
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
