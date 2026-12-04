package ui

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/aliasproject/notch/internal/ui/views"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func newTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestTruncateStr(t *testing.T) {
	cases := []struct {
		name string
		s    string
		max  int
		want string
	}{
		{"empty string", "", 5, ""},
		{"negative max, non-empty string", "hello", -1, ""},
		{"zero max, non-empty string", "hello", 0, ""},
		{"zero max, empty string", "", 0, ""},
		{"fits exactly", "hello", 5, "hello"},
		{"shorter than max", "hi", 10, "hi"},
		{"truncates with ellipsis", "hello world", 5, "hell…"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := truncateStr(c.s, c.max); got != c.want {
				t.Errorf("truncateStr(%q, %d) = %q, want %q", c.s, c.max, got, c.want)
			}
		})
	}
}

// runeKey builds a tea.KeyMsg for a single-character keybinding like "f" or "q".
func runeKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func TestQuit_AlwaysEscapesBusyMode(t *testing.T) {
	// Enter timers filter mode via the exported Update path (pure, no DB touch)
	// so the model is genuinely "busy" without reaching into unexported views fields.
	busyTimers, _ := views.NewTimers(nil).Update(runeKey('f'))
	if !busyTimers.IsBusy() {
		t.Fatal("expected timers model to be busy after pressing 'f' (filter mode)")
	}

	m := AppModel{activeTab: TabTimers, timers: busyTimers}

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("ctrl+c while busy: want a quit cmd, got nil")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Errorf("ctrl+c while busy: want tea.QuitMsg, got %T", msg)
	}

	// "q" must behave the same way.
	next, cmd2 := m.Update(runeKey('q'))
	m2 := next.(AppModel)
	if cmd2 == nil {
		t.Fatal("'q' while busy: want a quit cmd, got nil")
	}
	if _, ok := cmd2().(tea.QuitMsg); !ok {
		t.Errorf("'q' while busy: want tea.QuitMsg, got %T", cmd2())
	}
	if m2.activeTab != TabTimers {
		t.Errorf("quit should not otherwise mutate model state, activeTab = %d", m2.activeTab)
	}
}

func TestTabSwitching(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	cases := []struct {
		key  rune
		want int
	}{
		{'2', TabProjects},
		{'3', TabClients},
		{'4', TabReports},
		{'1', TabTimers},
	}
	for _, c := range cases {
		var cmd tea.Cmd
		var next tea.Model
		next, cmd = m.Update(runeKey(c.key))
		m = next.(AppModel)
		if m.activeTab != c.want {
			t.Errorf("after pressing %q, activeTab = %d, want %d", c.key, m.activeTab, c.want)
		}
		if cmd == nil {
			t.Errorf("after pressing %q, want a non-nil Init cmd for the newly active tab", c.key)
		}
	}
}

func TestBusyTab_IgnoresTabSwitchKeys(t *testing.T) {
	busyTimers, _ := views.NewTimers(nil).Update(runeKey('f'))
	m := AppModel{activeTab: TabTimers, timers: busyTimers}

	next, _ := m.Update(runeKey('2'))
	got := next.(AppModel)
	if got.activeTab != TabTimers {
		t.Errorf("tab switch key while busy: activeTab = %d, want it to stay on TabTimers (%d)", got.activeTab, TabTimers)
	}
}

func TestRenderBars_MatchWidth(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, w := range []int{40, 80, 120, 200} {
		m.width = w
		m.height = 40
		for name, bar := range map[string]string{"top": m.renderTopBar(), "bottom": m.renderBottomBar()} {
			for i, line := range strings.Split(bar, "\n") {
				if got := lipgloss.Width(line); got != w {
					t.Errorf("%s bar line %d at m.width=%d is %d wide, want %d", name, i, w, got, w)
				}
			}
		}
	}
}

// The tab bar has the ◷ notch wordmark, the numbered tabs, and a primary
// underline under the active tab's label in the rule below.
func TestRenderTopBar_WordmarkTabsAndUnderline(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m.width, m.height = 140, 40

	lines := strings.Split(plainText(m.renderTopBar()), "\n")
	if len(lines) != 2 {
		t.Fatalf("top bar has %d lines, want 2", len(lines))
	}
	if !strings.HasPrefix(lines[0], "  "+theme.GlyphWordmark+" notch") {
		t.Errorf("tab bar starts %q, want the margin and the wordmark", lines[0])
	}
	for i := range tabNames {
		if !strings.Contains(lines[0], tabLabel(i)) {
			t.Errorf("tab bar is missing %q: %q", tabLabel(i), lines[0])
		}
	}
	for _, tab := range []int{TabTimers, TabReports} {
		m.activeTab = tab
		rule := []rune(strings.Split(plainText(m.renderTopBar()), "\n")[1])
		col := theme.Margin + lipgloss.Width(wordmark()) + theme.WordmarkGap
		for i := 0; i < tab; i++ {
			col += len([]rune(tabLabel(i))) + theme.TabGap
		}
		under := string(rule[col : col+len([]rune(tabLabel(tab)))])
		if strings.Trim(under, "━") != "" || strings.Count(string(rule), "━") != len([]rune(tabLabel(tab))) {
			t.Errorf("tab %d: rule %q should underline exactly %q", tab, string(rule), tabLabel(tab))
		}
	}
}

// appCsiRE/fgColorRE/forceTrueColor/activeForegroundAt/withTestPalette mirror
// the equivalent helpers in internal/ui/views/common_test.go — duplicated
// rather than shared since the two are separate packages and this is the
// only place internal/ui needs them.
var appCsiRE = regexp.MustCompile(`\x1b\[([0-9;?]*)([A-Za-z@])`)
var fgColorRE = regexp.MustCompile(`38;2;(\d+;\d+;\d+)`)

func forceTrueColor(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

// activeForegroundAt scans a truecolor-rendered string (see forceTrueColor)
// and returns the "r;g;b" truecolor foreground active at the first
// occurrence of needle, or "" if none is active there (or needle isn't found
// at all).
func activeForegroundAt(s, needle string) string {
	fg := ""
	i := 0
	for i < len(s) {
		if s[i] == 0x1b {
			if loc := appCsiRE.FindStringSubmatchIndex(s[i:]); loc != nil && loc[0] == 0 {
				params := s[i+loc[2] : i+loc[3]]
				final := s[i+loc[4] : i+loc[5]]
				if final == "m" {
					switch {
					case params == "" || params == "0":
						fg = ""
					default:
						if m := fgColorRE.FindStringSubmatch(params); m != nil {
							fg = m[1]
						}
					}
				}
				i += loc[1]
				continue
			}
			i++
			continue
		}
		if strings.HasPrefix(s[i:], needle) {
			return fg
		}
		i++
	}
	return ""
}

// withTestPalette sets theme.Colors to a known Palette for the duration of
// the test (restoring the previous one after) and rebuilds every app.go and
// views Style*/appColor* var from it, the same way a live theme change does.
func withTestPalette(t *testing.T, p theme.Palette) {
	t.Helper()
	prev := theme.Colors
	t.Cleanup(func() {
		theme.Colors = prev
		refreshAppTheme()
		views.RefreshTheme()
	})
	theme.Colors = p
	refreshAppTheme()
	views.RefreshTheme()
}

// The wordmark is drawn in highlight, as the brand board specifies.
func TestRenderTopBar_WordmarkUsesHighlight(t *testing.T) {
	withTestPalette(t, theme.Palette{
		Primary: "#111111", Accent: "#222222", Success: "#333333",
		Warning: "#444444", Danger: "#555555", Text: "#e5e4e8",
		Dim: "#acabae", Subtle: "#5d6466", Bg: "#020d10",
		BgAlt: "#0a0f11", Border: "#5d6466", Highlight: "#666666",
	})

	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m.width, m.height = 80, 40

	forceTrueColor(t)
	got := m.renderTopBar()
	if fg := activeForegroundAt(got, "notch"); fg != "102;102;102" {
		t.Errorf("wordmark foreground = %q, want 102;102;102 (Highlight)", fg)
	}
}

// TestChromeRows_MatchesActualBarHeights is a regression test: the
// ChromeRows constant (used to compute each view's usable content height —
// contentDims subtracts it from the terminal height) had drifted from its
// own doc comment's derivation before, and views quietly trusted whichever
// number was actually in the constant. If ChromeRows ever again
// under-counts the real combined height of the three bars, every view's
// content gets more height budget than truly exists, overflows past the
// real terminal size, and can push earlier content (even the top bar
// itself) off-screen via the terminal's own scrolling — exactly the
// mechanism behind a real bug found in the reports entries view. This
// checks the constant against the bars' actual rendered height directly,
// not against a hand-derived number that can go stale the same way the
// comment did.
func TestChromeRows_MatchesActualBarHeights(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m.width, m.height = 100, 40

	top := lipgloss.Height(m.renderTopBar())
	bottom := lipgloss.Height(m.renderBottomBar())
	if total := top + bottom; total != ChromeRows {
		t.Errorf("actual chrome height = %d (top=%d bottom=%d), but ChromeRows = %d",
			total, top, bottom, ChromeRows)
	}
}

// TestRenderBody_MatchWidth is a regression test: renderBody's content
// column is centered via two gutters each sized by ContentPad, which
// truncates (termWidth-MaxContentWidth)/2. Reusing that same truncated value
// for both gutters left the whole row 1 column short of termWidth whenever
// that difference is odd — matching TestRenderBars_MatchWidth's bars (which
// all render at the untouched Width(m.width)) only by coincidence, on the
// widths that happen to produce an even difference. The width list here
// deliberately includes both parities on both sides of MaxContentWidth (150).
func TestRenderBody_MatchWidth(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, w := range []int{40, 80, 120, 150, 151, 152, 155, 200, 201, 251} {
		m.width = w
		m.height = 40
		if got := lipgloss.Width(m.renderBody()); got != w {
			t.Errorf("renderBody width at m.width=%d = %d, want %d", w, got, w)
		}
	}
}

// The running timer's task and elapsed time sit at the right of the tab
// bar, on every tab.
func TestRenderTopBar_ShowsRunningTimer(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartEntry(p.ID, "build feature"); err != nil {
		t.Fatal(err)
	}

	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m.width = 120
	for _, tab := range []int{TabTimers, TabClients} {
		m.activeTab = tab
		bar := plainText(m.renderTopBar())
		if !strings.Contains(bar, "build feature") || !strings.Contains(bar, theme.GlyphLive+" 0:00:0") {
			t.Errorf("tab %d: tab bar should show the running task and its pill, got: %q", tab, bar)
		}
	}
}

// TestReportsEntriesView_LongNoteDoesNotOverflow is a regression test: a
// long note used to be rendered on its own, unbounded line (no Width, no
// truncation), which could word-wrap under the outer content column's
// Width() and grow the frame past the terminal's actual height — pushing
// the top bar off-screen via bubbletea's own top-line-dropping (see
// standardRenderer.flush, which keeps only the last r.height lines when a
// frame is taller than the terminal). This drives the full app (not just
// ReportsModel in isolation) through switching to the Reports tab and
// opening its entries view with a maximal-length note, and checks the
// fully assembled frame never exceeds the terminal height across a range
// of realistic window sizes, including short ones.
func TestReportsEntriesView_LongNoteDoesNotOverflow(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(c.ID, "Web")
	if err != nil {
		t.Fatal(err)
	}
	e, err := d.StartEntry(p.ID, "task with a long note")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.StopEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	e = entries[0]
	e.Notes = strings.Repeat("a very long note that would wrap around multiple times if not truncated properly. ", 6)
	if err := d.UpdateEntry(e); err != nil {
		t.Fatal(err)
	}

	for _, sz := range []struct{ w, h int }{{80, 24}, {100, 24}, {100, 30}, {120, 40}, {100, 18}, {70, 20}} {
		m, err := New(d)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var model tea.Model = m
		model, _ = model.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})

		// Switch to the Reports tab, then open the entries view for the
		// selected row — both trigger async load commands that must be
		// executed and fed back through Update for m.rows to populate.
		var cmd tea.Cmd
		model, cmd = model.Update(runeKey('4'))
		if cmd != nil {
			model, _ = model.Update(cmd())
		}
		model, cmd = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd != nil {
			model, _ = model.Update(cmd())
		}

		out := model.View()
		if h := lipgloss.Height(out); h > sz.h {
			t.Errorf("size=%dx%d: rendered frame height %d exceeds terminal height %d — top bar would be pushed off-screen", sz.w, sz.h, h, sz.h)
		}
	}
}

func TestRenderTopBar_IdleWhenNoRunningEntry(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m.width = 100

	if bar := m.renderTopBar(); !strings.Contains(bar, "idle") {
		t.Errorf("renderTopBar() should show 'idle' with no running entry, got: %q", bar)
	}
}

// The bottom line carries the view's keys on the left and the latest status
// on the right; keys that don't fit are dropped whole.
func TestRenderBottomBar_KeysAndStatus(t *testing.T) {
	d := newTestDB(t)
	m, err := New(d)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	m.width, m.height = 140, 40
	m.timers.SetSize(ContentWidth(140), 36)
	m.statusMsg = `Started "Pricing page layout"`
	line := strings.Split(plainText(m.renderBottomBar()), "\n")[1]
	for _, want := range []string{" n  new", " space  start/stop", " d  delete", `✓ Started "Pricing page layout"`} {
		if !strings.Contains(line, want) {
			t.Errorf("bottom line %q is missing %q", line, want)
		}
	}
	m.width = 40
	m.err = "Stop the timer before invoicing"
	line = strings.Split(plainText(m.renderBottomBar()), "\n")[1]
	if !strings.Contains(line, "✕ ") || strings.Count(line, " n  new") > 1 {
		t.Errorf("narrow bottom line: %q", line)
	}
	if strings.Contains(line, "start/sto") && !strings.Contains(line, "start/stop") {
		t.Errorf("a key was cut mid-chip: %q", line)
	}
}

// The running pill keeps its place on a short tab bar: the task name goes
// first, then the inactive tabs' names, then the wordmark's name.
func TestRenderTopBar_PillHasPriority(t *testing.T) {
	m := sampleApp(t, 140, 40)
	for _, w := range []int{MinWidth, 70, 80, 100, 140} {
		m.width = w
		for _, tab := range []int{TabTimers, TabProjects, TabReports} {
			m.activeTab = tab
			lines := strings.Split(plainText(m.renderTopBar()), "\n")
			if got := lipgloss.Width(lines[0]); got != w {
				t.Errorf("%d cols: tab bar is %d wide", w, got)
			}
			if !regexp.MustCompile(theme.GlyphLive + ` \d+:\d\d:\d\d   $`).MatchString(lines[0]) {
				t.Errorf("%d cols, tab %d: the pill is cut: %q", w, tab, lines[0])
			}
			if !strings.Contains(lines[0], tabNames[tab]) {
				t.Errorf("%d cols: the active tab's name is gone: %q", w, lines[0])
			}
			// The underline sits under the active tab's label.
			rule := []rune(lines[1])
			from := strings.IndexRune(string(rule), '━')
			label := []rune(lines[0])[len([]rune(string(rule)[:from])):]
			if from < 0 || !strings.HasPrefix(string(label), fmt.Sprintf(" %d %s ", tab+1, tabNames[tab])) {
				t.Errorf("%d cols, tab %d: underline at %d doesn't sit under the tab: %q / %q", w, tab, from, lines[0], lines[1])
			}
		}
	}
	m.width, m.activeTab = 140, TabTimers
	if bar := plainText(m.renderTopBar()); !strings.Contains(bar, "◷ notch") || !strings.Contains(bar, "2 Projects") || !strings.Contains(bar, "Pricing page layout") {
		t.Errorf("a wide bar should keep everything: %q", bar)
	}
}

// A task in wide characters is cut by display width, so it can't push the
// pill off the bar.
func TestRenderTopBar_WideCharacterTask(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 100)
	p, _ := d.CreateProject(c.ID, "Website")
	if _, err := d.StartEntry(p.ID, "日本語のとても長いタスク名前をここに書きます🎉🎉🎉🎉🎉🎉"); err != nil {
		t.Fatal(err)
	}
	m, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	m.running, _ = d.GetRunningEntry()
	for _, w := range []int{80, 100} {
		m.width = w
		line := strings.Split(plainText(m.renderTopBar()), "\n")[0]
		if lipgloss.Width(line) != w || !regexp.MustCompile(theme.GlyphLive+` \d+:\d\d:\d\d   $`).MatchString(line) {
			t.Errorf("%d cols: %q (%d wide)", w, line, lipgloss.Width(line))
		}
	}
	if got := truncateStr("日本語テキスト", 5); got != "日本…" {
		t.Errorf("truncateStr by width = %q, want 日本…", got)
	}
}

// Below the minimum size the whole screen is a centred note, not a layout
// that wraps over itself.
func TestView_TooSmall(t *testing.T) {
	for _, sz := range [][2]int{{MinWidth - 1, 40}, {120, MinHeight - 1}, {20, 5}} {
		m := sampleApp(t, sz[0], sz[1])
		out := m.View()
		lines := strings.Split(out, "\n")
		if len(lines) != sz[1] {
			t.Errorf("%v: %d lines", sz, len(lines))
		}
		for _, l := range lines {
			if lipgloss.Width(l) != sz[0] {
				t.Errorf("%v: a line is %d wide", sz, lipgloss.Width(l))
			}
		}
		got := plainText(out)
		want := fmt.Sprintf("need at least %d×%d", MinWidth, MinHeight)
		if sz[0] >= lipgloss.Width(want) && (!strings.Contains(got, "Terminal too small") || !strings.Contains(got, want)) {
			t.Errorf("%v: no too-small note:\n%s", sz, got)
		}
		if strings.Contains(got, "TASK") {
			t.Errorf("%v: the layout still draws", sz)
		}
	}
	m := sampleApp(t, MinWidth, MinHeight)
	if got := plainText(m.View()); strings.Contains(got, "Terminal too small") || !strings.Contains(got, "TASK") {
		t.Errorf("at exactly the minimum the layout should draw:\n%s", got)
	}
}

// q quit ends the key line when there's room, and is the first key dropped.
func TestRenderBottomBar_Quit(t *testing.T) {
	m := sampleApp(t, 140, 40)
	if line := plainText(m.renderBottomBar()); !strings.Contains(line, "d  delete    q  quit") {
		t.Errorf("wide key line should end in q quit: %q", line)
	}
	m.width = 75
	line := plainText(m.renderBottomBar())
	if strings.Contains(line, "q  quit") || !strings.Contains(line, "e  edit") {
		t.Errorf("a short key line should drop q quit first: %q", line)
	}
}

// With no message, every chip that fits is shown: the key gap is only
// kept between the keys and a message.
func TestRenderBottomBar_NoMessageNoGap(t *testing.T) {
	m := sampleApp(t, 140, 40)
	m.err, m.statusMsg = "", ""
	need := 0
	for i, h := range append(m.activeViewHelp(), views.Hotkey{Key: "q", Label: "quit"}) {
		if i > 0 {
			need += len(hotkeySep)
		}
		need += hotkeyChipWidth(h)
	}
	m.width = need + 2*theme.Margin // every key, exactly
	if line := plainText(m.renderBottomBar()); !strings.Contains(line, "q  quit") {
		t.Errorf("at %d columns the keys fit exactly, but q quit was dropped: %q", m.width, line)
	}
}

// Switching tabs closes the compact layout's details.
func TestTabSwitch_ClosesDetails(t *testing.T) {
	m := sampleApp(t, 90, 32)
	step := func(msg tea.Msg) {
		u, _ := m.Update(msg)
		m = u.(AppModel)
	}
	for _, k := range []rune{'1', '2', '3', '4'} {
		step(runeKey('1'))
		step(tea.KeyMsg{Type: tea.KeyEnter})
		if !strings.Contains(plainText(m.View()), "╭─ Entry") {
			t.Fatal("setup: enter should open the details")
		}
		step(runeKey(k))
		step(runeKey('1'))
		if strings.Contains(plainText(m.View()), "╭─ Entry") {
			t.Errorf("after switching to tab %c and back, the details are still open", k)
		}
	}
}

// The pill cuts the running time to whole seconds, as the Timers view does,
// so the two never disagree by a rounded-up second.
func TestRenderTopBar_PillTruncatesSeconds(t *testing.T) {
	m := sampleApp(t, 140, 40)
	r := *m.running
	r.StartTime = time.Now().Add(-(time.Minute + 700*time.Millisecond))
	m.running = &r
	if bar := plainText(m.renderTopBar()); !strings.Contains(bar, theme.GlyphLive+" 0:01:00 ") {
		t.Errorf("pill should read 0:01:00 for 1m0.7s: %q", bar)
	}
}

// A status or error message takes the room it needs before the keys do.
func TestRenderBottomBar_MessageBeforeKeys(t *testing.T) {
	m := sampleApp(t, MinWidth, 30)
	m.err = "Mark as invoiced first (press i)"
	line := strings.Split(plainText(m.renderBottomBar()), "\n")[1]
	if !strings.Contains(line, "✕ Mark as invoiced first (press i)") {
		t.Errorf("%d cols: the error is cut: %q", MinWidth, line)
	}
	if lipgloss.Width(line) != MinWidth {
		t.Errorf("line is %d wide", lipgloss.Width(line))
	}
}

// At 22 rows a wide terminal gets the compact Timers layout, every key
// reachable; at 23 the wide one, with its whole pane.
func TestView_WideNeedsRows(t *testing.T) {
	short := plainText(sampleApp(t, 130, MinHeight).View())
	if strings.Contains(short, "NOW TRACKING") || !strings.Contains(short, "enter for details") {
		t.Errorf("130×%d should be compact:\n%s", MinHeight, short)
	}
	tall := plainText(sampleApp(t, 130, MinHeight+1).View())
	if !strings.Contains(tall, "NOW TRACKING") || !strings.Contains(tall, "d  delete") {
		t.Errorf("130×%d should be wide with the whole pane:\n%s", MinHeight+1, tall)
	}
}
