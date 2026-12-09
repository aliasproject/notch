package ui

import (
	"fmt"
	"regexp"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/ui/views"
	tea "github.com/charmbracelet/bubbletea"
)

// TabByName maps "timers", "clients" and "reports" to their tab.
var TabByName = map[string]int{"timers": TabTimers, "clients": TabClients, "reports": TabReports}

// Frame draws one frame of the TUI, w×h, on tab, from the database as it
// is now (ALI-2994): the screen a person sees right after opening notch
// and pressing the tab's number. "notch render" prints it, so an agent
// can read the TUI without a terminal; for a terminal app the frame is
// what stands in for an accessibility tree.
func Frame(d *db.DB, tab, w, h int, clock views.Clock) (string, error) {
	if w < 1 || h < 1 {
		return "", fmt.Errorf("size %d×%d: width and height must be at least 1", w, h)
	}
	m, err := NewAt(d, clock)
	if err != nil {
		return "", err
	}
	m.dbWatch = nil // one frame: nothing to watch for
	step := func(msg tea.Msg) {
		u, _ := m.Update(msg)
		m = u.(AppModel)
	}
	step(tea.WindowSizeMsg{Width: w, Height: h})
	// Each tab's Init is its load command; run it and feed the result, as
	// the program would. (Ticks and the watchers aren't started.)
	switch tab {
	case TabTimers:
		step(m.timers.Init()())
	case TabClients:
		m.activeTab = TabClients
		step(m.clients.Init()())
	case TabReports:
		m.activeTab = TabReports
		step(m.reports.Init()())
	default:
		return "", fmt.Errorf("unknown tab %d", tab)
	}
	return m.View(), nil
}

var ansiSeq = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// PlainText strips the colour and style codes from a frame.
func PlainText(s string) string { return ansiSeq.ReplaceAllString(s, "") }
