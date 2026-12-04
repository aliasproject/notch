package views

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// startRaceTimers is a Timers list on a real database with two finished
// entries, the All range, and the cursor on the older one ("older").
func startRaceTimers(t *testing.T) TimersModel {
	t.Helper()
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(c.ID, "Web")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, task := range []string{"older", "newer"} {
		start := now.Add(-time.Duration(4-i) * time.Hour)
		end := start.Add(30 * time.Minute)
		if _, err := d.AddEntry(p.ID, task, "", start, &end); err != nil {
			t.Fatal(err)
		}
	}
	m := NewTimers(d)
	m.SetSize(140, 36)
	m, _ = m.Update(loadTimerEntriesCmd(d)())
	m, _ = m.Update(runeKey('a'))
	m, _ = m.Update(runeKey('j'))
	if e := m.selectedEntry(); e == nil || e.Task != "older" {
		t.Fatalf("setup: cursor on %+v, want older", e)
	}
	return m
}

// feed runs cmd and every command it batches, feeding each message to m.
func feed(m TimersModel, cmd tea.Cmd) TimersModel {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			m = feed(m, c)
		}
	default:
		m, _ = m.Update(msg)
	}
	return m
}

// A start that fails leaves nothing behind: a later reload, even one with a
// timer another process started, keeps the cursor where it was.
func TestStart_FailedStartDoesNotMoveLaterReloads(t *testing.T) {
	m := startRaceTimers(t)
	m, _ = m.Update(runeKey('r')) // its command fails: never run it
	m, _ = m.Update(ErrMsg("database is locked"))
	if _, err := m.db.StartEntry(m.entries[0].ProjectID, "from the bar widget"); err != nil {
		t.Fatal(err)
	}
	m, _ = m.Update(loadTimerEntriesCmd(m.db)())
	if e := m.selectedEntry(); e == nil || e.Task != "older" {
		t.Errorf("after a failed start and an unrelated reload, the cursor is on %+v, want older", e)
	}
}

// A watcher reload that lands before the new entry exists doesn't use up
// the start's selection: the start's own result still selects the new entry.
func TestStart_SelectsNewEntryDespiteEarlierReload(t *testing.T) {
	for _, k := range []tea.KeyMsg{runeKey('r'), {Type: tea.KeySpace, Runes: []rune{' '}}} {
		m := startRaceTimers(t)
		m, cmd := m.Update(k)
		m, _ = m.Update(loadTimerEntriesCmd(m.db)()) // the watcher, first
		m = feed(m, cmd)
		e := m.selectedEntry()
		if e == nil || !e.IsRunning() || e.Task != "older" {
			t.Errorf("%q: after the start, the cursor is on %+v, want the new running \"older\"", k.String(), e)
		}
	}
}

// A timer started from the new-timer form is selected, like one started
// with r or space.
func TestStart_FormSelectsNewEntry(t *testing.T) {
	m := startRaceTimers(t)
	m, _ = m.Update(runeKey('n'))
	m.form.inputs[fieldTask].SetValue("from the form")
	m.form.inputs[fieldClient].SetValue("Acme")
	m.form.inputs[fieldProject].SetValue("Web")
	m, cmd := m.submitForm(time.Now())
	m = feed(m, cmd)
	if e := m.selectedEntry(); e == nil || !e.IsRunning() || e.Task != "from the form" {
		t.Errorf("after starting from the form, the cursor is on %+v, want the new running entry", e)
	}
}

// Changing the range closes the compact details, which would otherwise
// reopen on the new range's first entry.
func TestSetRange_ClosesDetails(t *testing.T) {
	m := startRaceTimers(t)
	m.SetSize(90, 28)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.detailOpen {
		t.Fatal("setup: enter should open the details")
	}
	m, _ = m.Update(runeKey('t'))
	if m.detailOpen {
		t.Error("a range key should close the details")
	}
}
