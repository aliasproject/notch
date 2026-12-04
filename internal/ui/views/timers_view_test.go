package views

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var viewANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func plain(s string) string { return viewANSI.ReplaceAllString(s, "") }

// boardTimers is the design board's sample on fixed past days (so "Today"
// never races midnight), with a running timer started 1:23:46 ago, the All
// range, and the cursor on "Logo explorations".
func boardTimers(width, height int) TimersModel {
	harbor, field, internal := mkClient(1, "Harbor & Pine", 120), mkClient(2, "Fieldnote Studio", 95), mkClient(3, "Internal", 0)
	web, booking := mkProject(1, "Website rebuild", harbor), mkProject(2, "Booking app", harbor)
	brand, notch := mkProject(3, "Brand refresh", field), mkProject(4, "notch", internal)
	day := func(y int, mo time.Month, d, h, min int) time.Time {
		return time.Date(y, mo, d, h, min, 0, 0, time.Local)
	}

	logo := mkEntry(2, brand, "Logo explorations", day(2024, 12, 3, 11, 0), 90)
	logo.Notes = "Three directions, one to keep."
	invoiced1 := mkEntry(4, booking, "Calendar sync bug", day(2024, 12, 2, 13, 0), 200)
	invoiced1.Invoiced = true
	invoiced2 := mkEntry(5, web, "Homepage hero and nav", day(2024, 12, 2, 9, 0), 105)
	invoiced2.Invoiced = true
	paid := mkEntry(7, brand, "Moodboard review call", day(2024, 11, 30, 15, 0), 60)
	paid.Invoiced, paid.Paid = true, true
	entries := []*model.Entry{
		mkRunningEntry(1, web, "Pricing page layout", time.Now().Add(-(83*time.Minute + 46*time.Second))),
		logo,
		mkEntry(3, web, "Homepage hero and nav", day(2024, 12, 3, 9, 0), 105),
		invoiced1, invoiced2,
		mkEntry(6, notch, "Bar widget panel", day(2024, 12, 1, 10, 0), 130),
		paid,
	}
	m := NewTimers(nil)
	m.SetSize(width, height)
	m, _ = m.Update(timerEntriesMsg(entries))
	m, _ = m.Update(runeKey('a'))
	m, _ = m.Update(runeKey('j'))
	return m
}

func TestBlockText_MatchesBoard(t *testing.T) {
	got := blockText("1:23:46")
	want := [3]string{
		"▀█    ▀▀█ ▀▀█   █ █ █▀▀",
		" █  ▀ █▀▀  ▀█ ▀ ▀▀█ █▀█",
		"▄█▄ ▀ █▄▄ ▄▄█ ▀   █ █▄█",
	}
	if got != want {
		t.Errorf("blockText(1:23:46) =\n%s\nwant\n%s", strings.Join(got[:], "\n"), strings.Join(want[:], "\n"))
	}
	for r, g := range blockGlyphs {
		if r != ':' && (lipgloss.Width(g[0]) != 3 || lipgloss.Width(g[1]) != 3 || lipgloss.Width(g[2]) != 3) {
			t.Errorf("glyph %q isn't 3 cells wide on every row: %q", r, g)
		}
	}
}

func TestFormatMoney(t *testing.T) {
	for x, want := range map[float64]string{
		0: "$0.00", 5: "$5.00", 167.533: "$167.53", 1057.5: "$1,057.50",
		1234567.891: "$1,234,567.89", -42.5: "-$42.50",
	} {
		if got := formatMoney(x); got != want {
			t.Errorf("formatMoney(%v) = %q, want %q", x, got, want)
		}
	}
	if got := formatRate(120); got != "$120/h" {
		t.Errorf("formatRate(120) = %q", got)
	}
	if got := formatRate(87.5); got != "$87.50/h" {
		t.Errorf("formatRate(87.5) = %q", got)
	}
}

// Each day's header carries its subtotal: time and money, or "—" when no
// entry that day has a rate.
func TestDayHeaders_ShowSubtotals(t *testing.T) {
	m := boardTimers(140, 36)
	got := plain(m.viewListAt(time.Now()))
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`Mon Dec 2 +5:05:00  ·  \$610\.00`),
		regexp.MustCompile(`Sun Dec 1 +2:10:00  ·  —`),
		regexp.MustCompile(`Sat Nov 30 +1:00:00  ·  \$95\.00`),
		regexp.MustCompile(`7 entries +Total  `),
	} {
		if !want.MatchString(got) {
			t.Errorf("list should match %s, got:\n%s", want, got)
		}
	}
}

func TestViewList_WideLayout(t *testing.T) {
	m := boardTimers(140, 36)
	out := m.viewListAt(time.Now())
	lines := strings.Split(out, "\n")
	if len(lines) > m.innerHeight() {
		t.Errorf("%d lines, more than the %d available", len(lines), m.innerHeight())
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w != m.innerWidth() {
			t.Errorf("line %d is %d wide, want %d: %q", i, w, m.innerWidth(), plain(l))
		}
	}
	got := plain(out)
	for _, want := range []string{
		"NOW TRACKING", "Pricing page layout", "Harbor & Pine › Website rebuild", "$120/h",
		blockText("1:23:4")[0][:10], "Today", "This week", "Unbilled",
		"Range", "Custom…", "CLIENT › PROJECT", "DURATION", "STATUS", "EARNED",
		theme.GlyphRunning + " running", theme.GlyphUnbilled + " unbilled",
		theme.GlyphInvoiced + " invoiced", theme.GlyphPaid + " paid",
		"╭─ Entry ", "Logo explorations", "Three directions, one", "i  mark invoiced", "r  resume",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("wide layout is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "enter for details") {
		t.Error("wide layout shows the compact summary")
	}
	// The selected row has the cursor glyph and is the only row with it.
	if n := strings.Count(got, theme.GlyphCursor); n != 1 {
		t.Errorf("%d cursor glyphs, want 1", n)
	}
	if !regexp.MustCompile(theme.GlyphCursor + `  Logo explorations`).MatchString(got) {
		t.Error("the cursor isn't on the selected row")
	}
}

func TestViewList_CompactLayout(t *testing.T) {
	m := boardTimers(90, 28)
	out := m.viewListAt(time.Now())
	lines := strings.Split(out, "\n")
	if len(lines) != m.innerHeight() {
		t.Errorf("%d lines, want exactly %d (the summary sits at the bottom)", len(lines), m.innerHeight())
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w != m.innerWidth() {
			t.Errorf("line %d is %d wide, want %d: %q", i, w, m.innerWidth(), plain(l))
		}
	}
	got := plain(out)
	for _, want := range []string{"▶ Pricing page layout", "today ", "TASK", "STATUS", "Week", "…",
		"Logo explorations  · Fieldnote Studio › Brand refresh · 11:00 AM–12:30 PM", "enter for details"} {
		if !strings.Contains(got, want) {
			t.Errorf("compact layout is missing %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"CLIENT › PROJECT", "NOW TRACKING", "╭─ Entry ", "Custom…", "Month"} {
		if strings.Contains(got, not) {
			t.Errorf("compact layout shows %q", not)
		}
	}

	// enter opens the detail pane over the list; esc closes it.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := plain(m.viewListAt(time.Now())); !strings.Contains(got, "╭─ Entry ") || !strings.Contains(got, "Fieldnote Studio") {
		t.Errorf("enter should open the detail pane:\n%s", got)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got := plain(m.viewListAt(time.Now())); strings.Contains(got, "╭─ Entry ") {
		t.Error("esc should close the detail pane")
	}
}

// The compact layout still shows an active preset that has no chip of its
// own there.
func TestRangeChips_CompactShowsActivePreset(t *testing.T) {
	m := boardTimers(90, 28)
	m, _ = m.Update(runeKey('m'))
	if got := plain(m.renderRangeChips(m.innerWidth(), time.Now())); !strings.Contains(got, " Month ") {
		t.Errorf("month preset in the compact layout: chips %q should include Month", got)
	}
}

func TestMonthPreset(t *testing.T) {
	m := boardTimers(140, 36)
	m, _ = m.Update(runeKey('m'))
	now := time.Now()
	if m.preset != timersPresetMonth || m.dateFrom != now.Format("2006-01")+"-01" || m.dateTo != now.Format("2006-01-02") {
		t.Errorf("m: preset %v, %s..%s; want this month", m.preset, m.dateFrom, m.dateTo)
	}
}

func TestResumeKey(t *testing.T) {
	m := boardTimers(140, 36) // cursor on a finished entry
	if _, cmd := m.Update(runeKey('r')); cmd == nil {
		t.Error("r on a finished entry should start it again")
	}
	m.cursor = 0 // the running timer
	if _, cmd := m.Update(runeKey('r')); cmd != nil {
		t.Error("r on the running timer should do nothing")
	}
}

func TestDetailKeys(t *testing.T) {
	c := mkClient(1, "Acme", 10)
	p := mkProject(1, "Web", c)
	running := mkRunningEntry(1, p, "t", time.Now().Add(-time.Minute))
	if keys := detailKeys(running); len(keys) != 3 || keys[0][1] != "stop" {
		t.Errorf("running entry's keys: %v", keys)
	}
	done := mkEntry(2, p, "t", time.Now().Add(-time.Hour), 10)
	done.Invoiced = true
	keys := detailKeys(done)
	if keys[0][1] != "unmark invoiced" || keys[1][1] != "mark paid" {
		t.Errorf("invoiced entry's keys: %v", keys)
	}
}

// The hero's today and week include the running timer's time so far;
// unbilled counts finished entries only.
func TestHeroTotals(t *testing.T) {
	now := time.Now()
	c := mkClient(1, "Acme", 100)
	p := mkProject(1, "Web", c)
	running := mkRunningEntry(1, p, "live", now.Add(-10*time.Minute))
	m := TimersModel{entries: []*model.Entry{running}}
	got := m.heroTotalsAt(now)
	if got.today < 9*time.Minute || got.week < got.today || got.unbilled != 0 {
		t.Errorf("hero totals %+v: want today and week to include the running 10 minutes, unbilled 0", got)
	}
}

// On a short terminal the wide layout's detail pane drops its key list
// before it would run past the bottom.
func TestDetailPane_FitsShortTerminal(t *testing.T) {
	tall := boardTimers(140, 36)
	short := boardTimers(140, 26)
	if !strings.Contains(plain(tall.viewListAt(time.Now())), "r  resume") {
		t.Fatal("a tall terminal should show the pane's keys")
	}
	got := plain(short.viewListAt(time.Now()))
	if n := len(strings.Split(got, "\n")); n > short.innerHeight() {
		t.Errorf("short terminal: %d lines, more than %d", n, short.innerHeight())
	}
	if strings.Contains(got, "r  resume") || !strings.Contains(got, "╰") {
		t.Errorf("short terminal: the pane should drop its keys and stay closed:\n%s", got)
	}
}

func TestWrapWords(t *testing.T) {
	got := wrapWords("Three directions, one to keep.", 21)
	if strings.Join(got, "|") != "Three directions, one|to keep." {
		t.Errorf("wrapWords = %q", got)
	}
	if got := wrapWords("abcdefghij", 4); strings.Join(got, "|") != "abcd|efgh|ij" {
		t.Errorf("long word: %q", got)
	}
}
