package views

import (
	"fmt"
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
// entry that day has a rate. The subtotals line up in two right-aligned
// columns, "—" included.
func TestDayHeaders_ShowAlignedSubtotals(t *testing.T) {
	m := boardTimers(140, 36)
	got := plain(m.viewListAt(time.Now()))
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`Mon Dec 2 +5:05:00  ·  \$610\.00 `),
		regexp.MustCompile(`Sun Dec 1 +2:10:00  · +— `),
		regexp.MustCompile(`Sat Nov 30 +1:00:00  · +\$95\.00 `),
		regexp.MustCompile(`7 entries +Total  `),
	} {
		if !want.MatchString(got) {
			t.Errorf("list should match %s, got:\n%s", want, got)
		}
	}
	dot := -1
	for _, l := range strings.Split(got, "\n") {
		if !regexp.MustCompile(`^ (Today|Mon Dec 2|Sun Dec 1|Sat Nov 30) `).MatchString(l) {
			continue
		}
		col := len([]rune(l[:strings.Index(l, "·")]))
		if dot >= 0 && col != dot {
			t.Errorf("day header %q has its · at column %d, others at %d", l, col, dot)
		}
		dot = col
	}
	if dot < 0 {
		t.Fatal("no day headers found")
	}
}

// The hero and the list take every running time from the same now, so the
// hero's Today and today's subtotal can't differ by a second.
func TestHeroAndDaySubtotal_AgreeOnRunningTime(t *testing.T) {
	m := boardTimers(140, 36)
	now := time.Now()
	for i, e := range m.entries {
		if e.IsRunning() {
			r := *e
			r.StartTime = now.Add(-(83*time.Minute + 46*time.Second + 600*time.Millisecond))
			m.entries[i] = &r
		}
	}
	m.recomputeFiltered()
	got := plain(m.viewListAt(now))
	hero := regexp.MustCompile(`Today +(\d+:\d\d:\d\d)`).FindStringSubmatch(got)
	day := regexp.MustCompile(`(?m)^ Today +(\d+:\d\d:\d\d)  ·`).FindStringSubmatch(got)
	if hero == nil || day == nil || hero[1] != day[1] || hero[1] != "1:23:46" {
		t.Errorf("hero Today %v and the Today subtotal %v should both be 1:23:46:\n%s", hero, day, got)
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

// On a short terminal the wide layout's detail pane drops spacing and
// lesser fields to fit, keeping its borders and every key; with no room at
// all it isn't drawn.
func TestDetailPane_FitsShortTerminal(t *testing.T) {
	tall := boardTimers(140, 36)
	if got := plain(tall.viewListAt(time.Now())); !strings.Contains(got, "Rate ") || !strings.Contains(got, "r  resume") {
		t.Fatalf("a tall terminal should show the whole pane:\n%s", got)
	}
	short := boardTimers(140, 26)
	got := plain(short.viewListAt(time.Now()))
	if n := len(strings.Split(got, "\n")); n > short.innerHeight() {
		t.Errorf("short terminal: %d lines, more than %d", n, short.innerHeight())
	}
	for _, want := range []string{"╭─ Entry", "Logo explorations", "i  mark invoiced", "r  resume", "d  delete"} {
		if !strings.Contains(got, want) {
			t.Errorf("short terminal: the pane lost %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Rate ") || strings.Count(got, "╰") != 2 { // the hero's and the pane's
		t.Errorf("short terminal: the pane should drop Rate and stay closed:\n%s", got)
	}

	tiny := boardTimers(140, 10)
	if got := plain(tiny.viewListAt(time.Now())); strings.Contains(got, "╭─ Entry") {
		t.Errorf("no room for the pane: it should be hidden:\n%s", got)
	}
}

func TestFitBox(t *testing.T) {
	box := []boxRow{{"top", 0}, {"blank", dropSpacing}, {"task", 0}, {"rate", dropRate}, {"key", 0}, {"bottom", 0}}
	for rows, want := range map[int]string{
		-3: "", 0: "", 3: "",
		4: "top|task|key|bottom", 5: "top|task|rate|key|bottom", 6: "top|blank|task|rate|key|bottom", 9: "top|blank|task|rate|key|bottom",
	} {
		if got := strings.Join(fitBox(box, rows), "|"); got != want {
			t.Errorf("fitBox(rows=%d) = %q, want %q", rows, got, want)
		}
	}
}

// At 80×24 (a 20-row body) the compact layout's details still fit: border,
// task and every key, with lesser rows dropped.
func TestDetailOverlay_FitsBody(t *testing.T) {
	m := boardTimers(80, 20)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := plain(m.viewListAt(time.Now()))
	lines := strings.Split(got, "\n")
	if len(lines) != m.innerHeight() {
		t.Errorf("%d lines, want %d", len(lines), m.innerHeight())
	}
	// The box's top and bottom corners share a column.
	top, bottom, col := -1, -1, -1
	for i, l := range lines {
		r := []rune(l)
		if j := strings.Index(l, "╭─ Entry"); j >= 0 && top < 0 {
			top, col = i, len([]rune(l[:j]))
		} else if top >= 0 && bottom < 0 && col < len(r) && r[col] == '╰' {
			bottom = i
		}
	}
	if top < 0 || bottom < 0 {
		t.Fatalf("the overlay should open and close inside the body:\n%s", got)
	}
	var box string
	for _, l := range lines[top : bottom+1] {
		box += string([]rune(l)[col:col+theme.DetailWidth]) + "\n"
	}
	for _, want := range []string{"Logo explorations", "i  mark invoiced", "p  mark paid", "e  edit", "r  resume", "d  delete"} {
		if !strings.Contains(box, want) {
			t.Errorf("overlay lost %q:\n%s", want, box)
		}
	}
}

// Each range chip shows its key, so t w m a f (and y) stay discoverable.
func TestRangeChips_ShowKeys(t *testing.T) {
	wide := boardTimers(140, 36)
	got := plain(wide.renderRangeChips(wide.innerWidth(), time.Now()))
	for _, want := range []string{"t Today ", "w Week ", "m Month ", "a All ", "f Custom… "} {
		if !strings.Contains(got, want) {
			t.Errorf("wide chips %q are missing %q", got, want)
		}
	}
	compact := boardTimers(90, 28)
	compact, _ = compact.Update(runeKey('y'))
	got = plain(compact.renderRangeChips(compact.innerWidth(), time.Now()))
	for _, want := range []string{"t Today ", "y Yesterday ", "w Week ", "a All ", "f … "} {
		if !strings.Contains(got, want) {
			t.Errorf("compact chips %q are missing %q", got, want)
		}
	}
}

// A range key scrolls the list back to its top as well as moving the cursor.
func TestRangeKey_ResetsOffset(t *testing.T) {
	m := boardTimers(90, 22)
	for range m.filtered {
		m, _ = m.Update(runeKey('j'))
	}
	if m.offset == 0 {
		t.Fatal("setup: the list should have scrolled")
	}
	for _, k := range []rune{'a', 't', 'w', 'm', 'y'} {
		m.offset, m.cursor = 5, 3
		m, _ = m.Update(runeKey(k))
		if m.offset != 0 || m.cursor != 0 {
			t.Errorf("%c: offset %d, cursor %d; want 0, 0", k, m.offset, m.cursor)
		}
	}
}

// The compact details close when an edit or delete starts from them.
func TestDetailOpen_ClearedByEditAndDelete(t *testing.T) {
	m := boardTimers(90, 28)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = m.Update(runeKey('e'))
	if m.detailOpen {
		t.Error("e should close the details")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = m.Update(runeKey('d'))
	m, _ = m.Update(runeKey('y'))
	if m.detailOpen {
		t.Error("confirming a delete should close the details")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m = m.CloseDetail(); m.detailOpen {
		t.Error("CloseDetail should close the details")
	}
}

// A reload keeps the cursor on the same entry; after r or space starts a
// timer, the start's own result selects the new entry. (The races around
// that are in timers_start_test.go.)
func TestReload_KeepsSelectionByID(t *testing.T) {
	m := boardTimers(140, 36) // cursor on "Logo explorations", ID 2
	c := mkClient(9, "New", 50)
	newer := mkEntry(99, mkProject(9, "P", c), "Arrived from elsewhere", time.Now().Add(-time.Hour), 5)
	m, _ = m.Update(timerEntriesMsg(append([]*model.Entry{newer}, m.entries...)))
	if e := m.selectedEntry(); e == nil || e.ID != 2 {
		t.Fatalf("after a reload the cursor is on %+v, want entry 2", e)
	}

	for _, k := range []tea.KeyMsg{runeKey('r'), {Type: tea.KeySpace, Runes: []rune{' '}}} {
		m := m
		m, _ = m.Update(k)
		// The started timer comes back as a new running entry; the old one
		// is stopped.
		var reloaded []*model.Entry
		for _, e := range m.entries {
			e := *e
			if e.IsRunning() {
				end := time.Now()
				e.EndTime = &end
			}
			reloaded = append(reloaded, &e)
		}
		started := mkRunningEntry(100, m.selectedEntry().Project, m.selectedEntry().Task, time.Now())
		m, _ = m.Update(timerStartedMsg{entries: append([]*model.Entry{started}, reloaded...), id: started.ID})
		if e := m.selectedEntry(); e == nil || e.ID != 100 {
			t.Errorf("%q: after the start, the cursor is on %+v, want the new running entry", k.String(), e)
		}
	}
}

// Rows cut long text by display width, not runes, so wide characters
// can't push a row past its columns.
func TestRows_WideCharactersStayInColumns(t *testing.T) {
	for _, w := range []int{140, 90} {
		m := boardTimers(w, 36)
		for _, e := range m.entries {
			e.Task = "日本語のタスク名がとても長い場合 🎉🎉🎉🎉"
		}
		m.entries[1].Project.Client.Name = "株式会社サンプルクライアント"
		for i, l := range strings.Split(m.viewListAt(time.Now()), "\n") {
			if got := lipgloss.Width(l); got != m.innerWidth() {
				t.Errorf("%d cols, line %d is %d wide, want %d: %q", w, i, got, m.innerWidth(), plain(l))
			}
		}
	}
}

func TestHeroRows_FromTokens(t *testing.T) {
	m := boardTimers(140, 36)
	if got := len(m.heroWide(m.innerWidth(), time.Now())); got != theme.HeroRows {
		t.Errorf("wide hero is %d rows, want %d", got, theme.HeroRows)
	}
	c := boardTimers(90, 28)
	if got := len(c.heroCompact(c.innerWidth(), time.Now())); got != theme.HeroRowsCompact {
		t.Errorf("compact hero is %d rows, want %d", got, theme.HeroRowsCompact)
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

// The wide layout needs the width and the rows for its pane: one row short,
// a wide terminal gets the compact layout instead of a blank pane column.
func TestWide_NeedsRoomForThePane(t *testing.T) {
	// innerHeight = height-2; the pane starts below the hero and the chips.
	need := theme.HeroRows + chipRows + paneMinRows() + 2
	short := boardTimers(130, need-1)
	got := plain(short.viewListAt(time.Now()))
	if short.wide() || strings.Contains(got, "NOW TRACKING") || !strings.Contains(got, "enter for details") {
		t.Errorf("130×%d should get the compact layout:\n%s", need-1, got)
	}
	tall := boardTimers(130, need)
	got = plain(tall.viewListAt(time.Now()))
	for _, want := range []string{"NOW TRACKING", "╭─ Entry", "Logo explorations", "i  mark invoiced", "d  delete"} {
		if !tall.wide() || !strings.Contains(got, want) {
			t.Errorf("130×%d should get the wide layout with the whole pane (missing %q):\n%s", need, want, got)
		}
	}
	if n := len(strings.Split(got, "\n")); n > tall.innerHeight() {
		t.Errorf("130×%d: %d lines, more than %d", need, n, tall.innerHeight())
	}
}

// y's Yesterday shows as the active chip in the wide layout too.
func TestRangeChips_WideYesterday(t *testing.T) {
	m := boardTimers(140, 36)
	m, _ = m.Update(runeKey('y'))
	got := m.renderRangeChips(m.innerWidth(), time.Now())
	if !strings.Contains(plain(got), "y Yesterday ") {
		t.Errorf("wide chips after y: %q", plain(got))
	}
	forceTrueColor(t)
	got = m.renderRangeChips(m.innerWidth(), time.Now())
	var r, g, b int
	fmt.Sscanf(string(cPrimary), "#%02x%02x%02x", &r, &g, &b)
	primary := fmt.Sprintf("%d;%d;%d", r, g, b)
	if bg := activeBackgroundAt(got, "Yesterday"); bg != primary {
		t.Errorf("the Yesterday chip's background is %q, want primary %s", bg, primary)
	}
}

// The compact details close when a new-timer form opens, and when the
// terminal widens into the wide layout (so they don't come back on a later
// narrowing).
func TestDetailOpen_ClearedByNewAndWidening(t *testing.T) {
	m := boardTimers(90, 28)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = m.Update(runeKey('n'))
	if m.detailOpen {
		t.Error("n should close the details")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.SetSize(140, 36)
	m.SetSize(90, 28)
	if m.detailOpen {
		t.Error("widening and narrowing again should leave the details closed")
	}
}
