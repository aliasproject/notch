package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// press sends keys to the app the way the program would, running each
// key's commands and feeding their messages back, so the database writes
// happen and the next frame shows them.
func press(m AppModel, keys ...tea.KeyMsg) AppModel {
	for _, k := range keys {
		u, cmd := m.Update(k)
		m = runQuick(u.(AppModel), cmd)
	}
	return m
}

// runQuick is runCmd that skips timers: a command still running after
// 200ms is a tick (cursor blink, status timeout) and its message is
// dropped, so the test doesn't wait seconds on them. Database commands
// on a scratch file finish well inside that.
func runQuick(m AppModel, cmd tea.Cmd) AppModel {
	if cmd == nil {
		return m
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(200 * time.Millisecond):
		return m
	}
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			m = runQuick(m, c)
		}
	default:
		u, next := m.Update(msg)
		m = runQuick(u.(AppModel), next)
	}
	return m
}

func typed(s string) []tea.KeyMsg {
	var keys []tea.KeyMsg
	for _, r := range s {
		if r == ' ' {
			keys = append(keys, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
		} else {
			keys = append(keys, runeKey(r))
		}
	}
	return keys
}

// TestDriveByKeys starts, edits and deletes an entry by keys alone, and
// checks both the next frame and the database after each (ALI-2994).
func TestDriveByKeys(t *testing.T) {
	m := sampleApp(t, 140, 40)
	m.dbWatch = nil // nothing to wait on
	sel := m.timers.Selected()
	if sel == nil || sel.EndTime == nil {
		t.Fatalf("setup: selected %+v, want a finished sample entry", sel)
	}

	// space resumes the selected task as the running timer.
	m = press(m, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	running, err := m.db.GetRunningEntry()
	if err != nil || running == nil || running.Task != sel.Task || running.ID == sel.ID {
		t.Fatalf("after space, running = %+v (%v), want a new %q timer", running, err, sel.Task)
	}
	top := strings.SplitN(plainText(m.View()), "\n", 2)[0]
	if !strings.Contains(top, sel.Task) || !strings.Contains(top, "●") {
		t.Errorf("after space, the tab bar should show the running %q:\n%s", sel.Task, top)
	}

	// e edits the selected (now running) entry: rename it.
	if s := m.timers.Selected(); s == nil || s.ID != running.ID {
		t.Fatalf("after space, selected %+v, want the new running entry %d", s, running.ID)
	}
	m = press(m, runeKey('e'))
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	m = press(m, typed("Renamed by keys")...)
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	e, err := m.db.GetEntry(running.ID)
	if err != nil || e == nil || e.Task != "Renamed by keys" {
		t.Fatalf("after the edit, entry = %+v (%v), want it renamed", e, err)
	}
	if frame := plainText(m.View()); !strings.Contains(frame, "Renamed by keys") {
		t.Errorf("the frame after the edit doesn't show the new name:\n%s", frame)
	}

	// d, y deletes it.
	m = press(m, runeKey('d'))
	if frame := plainText(m.View()); !strings.Contains(frame, "Renamed by keys") || !strings.Contains(strings.ToLower(frame), "delete") {
		t.Errorf("d should ask to delete the entry:\n%s", frame)
	}
	m = press(m, runeKey('y'))
	if e, err := m.db.GetEntry(running.ID); err != nil || e != nil {
		t.Errorf("after d y, entry = %+v (%v), want it gone", e, err)
	}
	if frame := plainText(m.View()); strings.Contains(frame, "Renamed by keys") {
		t.Errorf("the frame after the delete still shows the entry:\n%s", frame)
	}
}
