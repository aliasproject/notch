package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Tests for the app's side of ALI-2616: the ? keys sheet and the status
// line's count of a form's field errors.

func (m AppModel) press(msgs ...tea.Msg) AppModel {
	for _, msg := range msgs {
		u, _ := m.Update(msg)
		m = u.(AppModel)
	}
	return m
}

func TestKeySheet_OpensGroupedByTabAndCloses(t *testing.T) {
	for _, size := range [][2]int{{140, 40}, {90, 32}} {
		m := sampleApp(t, size[0], size[1]).press(runeKey('?'))
		if !m.showKeys {
			t.Fatalf("%v: ? should open the keys sheet", size)
		}
		view := plainText(m.View())
		for _, want := range []string{"╭─ Keys ─", "EVERYWHERE", "TIMERS", "RANGES", "CLIENTS", "add project", "back to clients", "REPORTS", "FORMS", "shift+tab", "toggle invoiced", "esc  close"} {
			if !strings.Contains(view, want) {
				t.Errorf("%v: the keys sheet is missing %q:\n%s", size, want, view)
			}
		}
		if strings.Contains(view, "PROJECTS") || strings.Contains(view, "1 2 3 4") {
			t.Errorf("%v: the keys sheet still lists the Projects tab:\n%s", size, view)
		}
		if strings.Contains(view, "↑↓ scroll") {
			t.Errorf("%v: the whole sheet should fit without scrolling:\n%s", size, view)
		}
		if lines := strings.Split(m.View(), "\n"); len(lines) != size[1] {
			t.Errorf("%v: frame is %d rows, want %d", size, len(lines), size[1])
		}
		// Keys under the sheet don't reach the tab.
		m = m.press(runeKey('n'), runeKey('2'))
		if m.activeTab != TabTimers || m.timers.IsBusy() {
			t.Errorf("%v: keys behind the sheet acted on the tab", size)
		}
		if m = m.press(tea.KeyMsg{Type: tea.KeyEsc}); m.showKeys {
			t.Errorf("%v: esc should close the sheet", size)
		}
		if m = m.press(runeKey('?'), runeKey('?')); m.showKeys {
			t.Errorf("%v: ? should close the sheet too", size)
		}
	}
}

func TestKeySheet_ScrollsOnTheSmallestTerminal(t *testing.T) {
	m := sampleApp(t, MinWidth, MinHeight).press(runeKey('?'))
	view := plainText(m.View())
	if !strings.Contains(view, "↑↓ scroll") || !strings.Contains(view, "EVERYWHERE") {
		t.Fatalf("at %d×%d the sheet should start at the top and say it scrolls:\n%s", MinWidth, MinHeight, view)
	}
	for range 40 {
		m = m.press(tea.KeyMsg{Type: tea.KeyDown})
	}
	if view = plainText(m.View()); !strings.Contains(view, "cancel") || strings.Contains(view, "EVERYWHERE") {
		t.Errorf("scrolled to the end, the sheet should show its last key:\n%s", view)
	}
	for i, l := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(l); w != MinWidth {
			t.Errorf("line %d is %d cells, want %d", i, w, MinWidth)
		}
	}
}

func TestKeySheet_QuestionMarkTypesInAForm(t *testing.T) {
	m := sampleApp(t, 140, 40)
	_, cmd := m.Update(runeKey('n'))
	m = m.press(runeKey('n'), cmd())
	if !m.timers.IsBusy() {
		t.Fatal("setup: n should open New timer")
	}
	if m = m.press(runeKey('?')); m.showKeys {
		t.Error("? in a form should type, not open the sheet")
	}
}

func TestBottomBar_CountsFieldErrors(t *testing.T) {
	m := sampleApp(t, 140, 40)
	_, cmd := m.Update(runeKey('n'))
	m = m.press(cmd(), tea.KeyMsg{Type: tea.KeyEnter}) // save with no task
	line := strings.Split(plainText(m.renderBottomBar()), "\n")[1]
	if !strings.HasSuffix(strings.TrimRight(line, " "), "✕ 1 field needs fixing") {
		t.Errorf("bottom line %q should end with the error count", line)
	}
	if strings.Contains(line, "? all keys") {
		t.Errorf("a form's key line shouldn't offer ?: %q", line)
	}
}

func TestBottomBar_OffersTheKeysSheet(t *testing.T) {
	m := sampleApp(t, 140, 40)
	line := strings.Split(plainText(m.renderBottomBar()), "\n")[1]
	if !strings.HasSuffix(strings.TrimRight(line, " "), "? all keys") {
		t.Errorf("bottom line %q should end with ? all keys", line)
	}
}

// In a form, q is typing: "quote" in Task mustn't quit and lose the form.
// ctrl+c still quits.
func TestQuit_QTypesInAFormAndCtrlCQuits(t *testing.T) {
	m := sampleApp(t, 140, 40)
	_, cmd := m.Update(runeKey('n'))
	m = m.press(cmd())
	if !m.timers.IsBusy() {
		t.Fatal("setup: n should open New timer")
	}
	for _, r := range "quote" {
		u, cmd := m.Update(runeKey(r))
		m = u.(AppModel)
		if cmd != nil {
			if _, quit := cmd().(tea.QuitMsg); quit {
				t.Fatalf("typing %q in Task quit the app", r)
			}
		}
	}
	if !strings.Contains(plainText(m.View()), "quote") {
		t.Errorf("Task should hold what was typed:\n%s", plainText(m.View()))
	}
	if line := strings.Split(plainText(m.renderBottomBar()), "\n")[1]; !strings.Contains(line, "ctrl+c  quit") {
		t.Errorf("a form's key line should say ctrl+c quits: %q", line)
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("ctrl+c should quit")
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Error("ctrl+c should quit")
	}
}
