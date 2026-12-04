package views

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/report"
	"github.com/aliasproject/notch/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// reportsNow is the sample's clock: Thursday 3 December 2026, 3 PM.
var reportsNow = time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local)

// seedReports fills d with the Reports board's sample week (Monday 30
// November to today), one older entry this month, and a running timer.
func seedReports(t *testing.T, d *db.DB) {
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
	add := func(pid int64, task string, day, hour, min, mins int, invoiced, paid bool) {
		start := time.Date(2026, 11, day, hour, min, 0, 0, time.Local) // day 31 and up roll into December
		end := start.Add(time.Duration(mins) * time.Minute)
		e, err := d.AddEntry(pid, task, "", start, &end)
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
	add(web, "Kickoff", 20, 10, 0, 60, true, true)                 // Fri 20 Nov: this month, not this week
	add(brand, "Moodboard review call", 30, 15, 0, 60, true, true) // Mon
	add(notch, "Bar widget panel", 31, 10, 0, 130, false, false)   // Tue 1 Dec
	add(web, "Homepage hero and nav", 32, 9, 0, 105, true, false)  // Wed
	add(booking, "Calendar sync bug", 32, 13, 0, 200, true, false) // Wed
	add(web, "Homepage hero and nav", 33, 9, 0, 105, false, false) // Thu
	add(brand, "Logo explorations", 33, 11, 0, 90, false, false)   // Thu
	if _, err := d.AddEntry(web, "Pricing page layout", "", reportsNow.Add(-83*time.Minute), nil); err != nil {
		t.Fatal(err)
	}
}

// sampleReports is the Reports tab on the sample, at a content column
// w×h (as app.go's SetSize gives it), on This week.
func sampleReports(t *testing.T, w, h int) (ReportsModel, *db.DB) {
	t.Helper()
	d := newTestDB(t)
	seedReports(t, d)
	m := NewReports(d)
	m.now = func() time.Time { return reportsNow }
	m.SetSize(w, h)
	m, _ = m.Update(m.loadCmd()())
	m, _ = m.Update(runeKey('w'))
	return m, d
}

// press sends keys to m, running any command that loads the report.
func pressReports(m ReportsModel, keys ...tea.KeyMsg) ReportsModel {
	for _, k := range keys {
		var cmd tea.Cmd
		m, cmd = m.Update(k)
		if cmd == nil {
			continue
		}
		if msg, ok := cmd().(reportEntriesMsg); ok {
			m, _ = m.Update(msg)
		}
	}
	return m
}

func typeKeys(s string) []tea.KeyMsg {
	var out []tea.KeyMsg
	for _, r := range s {
		out = append(out, runeKey(r))
	}
	return out
}

func plainLines(s string) []string { return strings.Split(ansi.Strip(s), "\n") }

// ── Range switching ───────────────────────────────────────────────────────────

func TestReports_RangeKeysSwitchToReportPresets(t *testing.T) {
	m, _ := sampleReports(t, 140, 36)
	for _, c := range []struct {
		key    rune
		preset string
		label  string
	}{
		{'t', "today", "Dec 3, 2026"},
		{'m', "month", "Dec 1 – Dec 3, 2026"},
		{'y', "year", "Jan 1 – Dec 3, 2026"},
		{'a', "all", "All time"},
		{'w', "week", "Nov 30 – Dec 3, 2026"},
	} {
		m = pressReports(m, runeKey(c.key))
		want, _ := report.Preset(c.preset, reportsNow)
		if string(m.preset) != c.preset || m.rng != want {
			t.Errorf("%c: preset %q range %+v, want %q %+v", c.key, m.preset, m.rng, c.preset, want)
		}
		if m.rep.Range != want {
			t.Errorf("%c: the report is for %+v, want %+v", c.key, m.rep.Range, want)
		}
		chips := plainLines(m.View())[0]
		if !strings.Contains(chips, c.label) {
			t.Errorf("%c: range line %q is missing %q", c.key, chips, c.label)
		}
	}
	// The on chip is the filled one, so it's not colour alone; its label is
	// bold too.
	if !strings.Contains(m.renderRangeChips(136), lipgloss.NewStyle().Foreground(cBg).Background(cPrimary).Bold(true).Render(" Week ")) {
		t.Error("the Week chip should be filled while This week is on")
	}
}

func TestReports_CustomRangeModal(t *testing.T) {
	m, _ := sampleReports(t, 140, 36)
	m = pressReports(m, runeKey('f'))
	if m.mode != reportsModeCustom || !m.IsBusy() {
		t.Fatalf("f should open the custom range modal and capture keys, mode %v", m.mode)
	}
	if v := m.fromInput.Value(); v != "2026-11-30" {
		t.Errorf("From opens on the current range's first day, got %q", v)
	}
	if !strings.Contains(plainLines(m.View())[0], "Custom range") && !strings.Contains(ansi.Strip(m.View()), "Custom range") {
		t.Errorf("the modal should be titled Custom range:\n%s", ansi.Strip(m.View()))
	}

	// q types in the field rather than quitting.
	m.fromInput.SetValue("")
	m = pressReports(m, typeKeys("q")...)
	if m.fromInput.Value() != "q" {
		t.Errorf("q should type into From, got %q", m.fromInput.Value())
	}
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != reportsModeCustom || m.errs[customFieldFrom] != errCustomDate || m.FieldErrors() != 1 {
		t.Fatalf("a bad date should stay open with an error under From, mode %v errs %v", m.mode, m.errs)
	}
	if !strings.Contains(ansi.Strip(m.View()), "✕ "+errCustomDate) {
		t.Errorf("the error should show under its field:\n%s", ansi.Strip(m.View()))
	}

	// The last day before the first is an error on To.
	m.fromInput.SetValue("2026-12-02")
	m.toInput.SetValue("2026-12-01")
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.errs[customFieldTo] != errCustomOrder || m.focusIdx != customFieldTo {
		t.Fatalf("To before From should be an error on To, errs %v focus %d", m.errs, m.focusIdx)
	}

	m.toInput.SetValue("2026-12-02")
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != reportsModeView || m.preset != reportsPresetCustom || m.rng != (report.Range{From: "2026-12-02", To: "2026-12-02"}) {
		t.Fatalf("enter should apply the range, mode %v preset %q rng %+v", m.mode, m.preset, m.rng)
	}
	if m.rep.Entries != 2 {
		t.Errorf("Wed 2 Dec has 2 finished entries, report has %d", m.rep.Entries)
	}

	// esc leaves the range alone; blank dates open both sides.
	m = pressReports(m, runeKey('f'))
	m.fromInput.SetValue("")
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != reportsModeView || m.rng.From != "2026-12-02" {
		t.Errorf("esc should cancel, rng %+v", m.rng)
	}
	m = pressReports(m, runeKey('f'))
	m.fromInput.SetValue("")
	m.toInput.SetValue("")
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.rng != (report.Range{}) || !strings.Contains(plainLines(m.View())[0], "All time") {
		t.Errorf("blank dates should mean all time, rng %+v", m.rng)
	}
}

// ── Numbers ───────────────────────────────────────────────────────────────────

// The tab's numbers are report.Build's for the range, as "notch report
// -json" prints them: same entries (the CLI lists them without the running
// one), same range, same JSON.
func TestReports_NumbersMatchReportJSON(t *testing.T) {
	m, d := sampleReports(t, 140, 36)
	cliEntries, err := d.ListEntries(0, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []rune{'t', 'w', 'm', 'y', 'a'} {
		m = pressReports(m, runeKey(k))
		want, _ := json.Marshal(report.Build(cliEntries, m.rng))
		got, _ := json.Marshal(m.rep)
		if !bytes.Equal(got, want) {
			t.Errorf("%c: the tab's report differs from notch report -json:\n got %s\nwant %s", k, got, want)
		}
	}
}

func TestReports_StatCardsShowTheReport(t *testing.T) {
	m, _ := sampleReports(t, 140, 36)
	view := ansi.Strip(m.View())
	// This week on the board's sample: 11:30:00 over six entries, $1,057.50
	// earned, $610.00 invoiced and not paid, $352.50 over three entries not
	// invoiced. The running timer isn't counted.
	for _, want := range []string{
		"HOURS", "11:30:00", "6 entries",
		"EARNED", "$1,057.50", "avg $91.96/h",
		"OUTSTANDING", "$610.00", "invoiced, not paid",
		"UNBILLED", "$352.50", "3 entries",
		"Running timer not counted until it stops.",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("the cards are missing %q:\n%s", want, view)
		}
	}
	rep := m.rep
	if rep.Seconds != 690*60 || rep.Earned != 1057.5 || rep.Outstanding != 610 || rep.Unbilled != 352.5 || rep.UnbilledEntries != 3 {
		t.Errorf("report %+v", rep)
	}
	// Each card's value is the report's, formatted.
	cards := m.statCards()
	for i, want := range []string{model.FormatDuration(time.Duration(rep.Seconds) * time.Second), formatMoney(rep.Earned), formatMoney(rep.Outstanding), formatMoney(rep.Unbilled)} {
		if cards[i].value != want {
			t.Errorf("card %s = %q, want %q", cards[i].label, cards[i].value, want)
		}
	}
}

// ── Bars ──────────────────────────────────────────────────────────────────────

func TestReports_BarsByDay(t *testing.T) {
	m, _ := sampleReports(t, 140, 36)
	bars, slot, barW := chartBars(m.rep.Days, 64, "2026-12-03")
	if len(bars) != 4 || slot != theme.BarWidth+theme.BarGap || barW != theme.BarWidth {
		t.Fatalf("a week to Thursday is four day bars %d wide in %d, got %d bars %d in %d", theme.BarWidth, slot, len(bars), barW, slot)
	}
	var labels, hours []string
	for _, b := range bars {
		labels = append(labels, b.label)
		hours = append(hours, hoursLabel(b.secs))
	}
	if got := strings.Join(labels, " "); got != "Mon Tue Wed Thu" {
		t.Errorf("labels %q", got)
	}
	if got := strings.Join(hours, " "); got != "1.0h 2.2h 5.1h 3.2h" {
		t.Errorf("hours %q", got)
	}
	if !bars[3].today || bars[0].today {
		t.Error("only Thursday is today")
	}

	lines := m.renderBars(66, theme.BarRows, reportsNow)
	if len(lines) != barsRows(theme.BarRows) {
		t.Fatalf("%d lines, want %d", len(lines), barsRows(theme.BarRows))
	}
	plain := make([]string, len(lines))
	for i, l := range lines {
		plain[i] = ansi.Strip(l)
		if w := lipgloss.Width(l); w != 66 {
			t.Errorf("line %d is %d wide", i, w)
		}
	}
	// Wednesday, the most, fills every row; Monday, a fifth of it, only the
	// bottom one; the days and hours are written under the bars.
	col := func(i int) int { return theme.Gutter + i*(theme.BarWidth+theme.BarGap) }
	for r := 1; r <= theme.BarRows; r++ {
		if got := []rune(plain[r])[col(2)]; got != '█' {
			t.Errorf("Wednesday's row %d is %q, want a full block", r, got)
		}
	}
	if got := []rune(plain[1])[col(0)]; got != ' ' {
		t.Errorf("Monday's top row should be empty, got %q", got)
	}
	// This week's bars run on to Sunday, empty.
	if !strings.Contains(plain[theme.BarRows+1], "Mon      Tue      Wed      Thu      Fri      Sat      Sun") || !strings.Contains(plain[theme.BarRows+2], "1.0h     2.2h     5.1h     3.2h     —        —        —") {
		t.Errorf("labels:\n%s\n%s", plain[theme.BarRows+1], plain[theme.BarRows+2])
	}
	// Today's name is bold, so it isn't marked by the bar's colour alone.
	if !strings.Contains(lines[theme.BarRows+1], lipgloss.NewStyle().Foreground(cText).Background(cBg).Bold(true).Render(fit("Thu", theme.BarWidth+theme.BarGap))) {
		t.Error("today's day name should be bold")
	}
}

func TestReports_BarsGroupLongRanges(t *testing.T) {
	days := func(from, to string) []report.Day {
		a, _ := time.ParseInLocation("2006-01-02", from, time.Local)
		b, _ := time.ParseInLocation("2006-01-02", to, time.Local)
		var out []report.Day
		for d := a; !d.After(b); d = d.AddDate(0, 0, 1) {
			out = append(out, report.Day{Date: d.Format("2006-01-02"), Seconds: 3600})
		}
		return out
	}
	for _, c := range []struct {
		name, from, to string
		w              int
		first, last    string
		n              int
	}{
		{"a month is weeks", "2026-12-01", "2026-12-31", 66, "Dec 1", "Dec 28", 5},
		{"a year is months", "2026-01-01", "2026-12-31", 66, "Jan", "Dec", 12},
		{"years are years", "2023-03-01", "2026-12-03", 66, "2023", "2026", 4},
		{"a week fits by day in narrow bars", "2026-02-01", "2026-02-07", 40, "Sun", "Sat", 7},
		{"but not in too little room", "2026-02-01", "2026-02-07", 30, "Feb 1", "Feb 2", 2},
	} {
		bars, slot, _ := chartBars(days(c.from, c.to), c.w, "")
		if len(bars) != c.n || bars[0].label != c.first || bars[len(bars)-1].label != c.last {
			var got []string
			for _, b := range bars {
				got = append(got, b.label)
			}
			t.Errorf("%s: got %v", c.name, got)
			continue
		}
		if len(bars)*slot > c.w {
			t.Errorf("%s: %d bars of %d don't fit %d", c.name, len(bars), slot, c.w)
		}
		for _, b := range bars {
			if lipgloss.Width(b.label) >= slot || lipgloss.Width(hoursLabel(b.secs)) >= slot {
				t.Errorf("%s: %q / %q don't fit a slot of %d", c.name, b.label, hoursLabel(b.secs), slot)
			}
		}
	}
}

// ── Table ─────────────────────────────────────────────────────────────────────

// reportRowRE finds a table row: its name, then hours, invoiced, paid and
// earned.
var reportRowRE = regexp.MustCompile(`(\S.*?)\s{2,}(\d+:\d\d:\d\d)\s+(\d+/\d+)\s+(\d+/\d+)\s+(\S+)\s*$`)

func TestReports_NestedTableAt140And90(t *testing.T) {
	for _, size := range [][2]int{{140, 36}, {90, 28}} {
		w, h := size[0], size[1]
		m, _ := sampleReports(t, w, h)
		view := m.View()
		lines := plainLines(view)
		if len(lines) > h-2 {
			t.Errorf("%d: %d lines, more than the %d rows inside the padding", w, len(lines), h-2)
		}
		for i, l := range strings.Split(view, "\n") {
			if lw := lipgloss.Width(l); lw != w-2*theme.Margin {
				t.Errorf("%d: line %d is %d wide, want %d: %q", w, i, lw, w-2*theme.Margin, ansi.Strip(l))
			}
		}

		want := []struct{ name, hours, inv, paid, earned string }{
			{"Fieldnote Studio", "2:30:00", "1/2", "1/2", "$237.50"},
			{"  Brand refresh", "2:30:00", "1/2", "1/2", "$237.50"},
			{"Harbor & Pine", "6:50:00", "2/3", "0/3", "$820.00"},
			{"  Booking app", "3:20:00", "1/1", "0/1", "$400.00"},
			{"  Website rebuild", "3:30:00", "1/2", "0/2", "$420.00"},
			{"Internal", "2:10:00", "0/1", "0/1", "—"},
			{"  notch", "2:10:00", "0/1", "0/1", "—"},
			{"Total", "11:30:00", "3/6", "1/6", "$1,057.50"},
		}
		var rows []string
		tableCol := 0
		for _, l := range lines {
			if i := strings.Index(l, "BY CLIENT AND PROJECT"); i >= 0 {
				tableCol = len([]rune(l[:i]))
			}
		}
		for _, l := range lines {
			r := []rune(l)
			if len(r) < tableCol {
				continue
			}
			if g := reportRowRE.FindStringSubmatch(string(r[tableCol:])); g != nil {
				rows = append(rows, strings.Join(g[1:], "|"))
			}
		}
		if len(rows) != len(want) {
			t.Fatalf("%d: table rows:\n%s\n\nview:\n%s", w, strings.Join(rows, "\n"), strings.Join(lines, "\n"))
		}
		for i, r := range want {
			// The cursor's ▌ starts the first row.
			name := strings.Repeat(" ", theme.Gutter-1) + r.name
			if i == 0 {
				name = theme.GlyphCursor + name[1:]
			}
			if got, w := rows[i], strings.Join([]string{strings.TrimSpace(name), r.hours, r.inv, r.paid, r.earned}, "|"); strings.TrimLeft(got, theme.GlyphCursor+" ") != strings.TrimLeft(w, theme.GlyphCursor+" ") {
				t.Errorf("row %d = %q, want %q", i, got, w)
			}
		}
		// Projects sit tui-report-indent in from their client.
		var clientAt, projectAt int
		for _, l := range lines {
			if i := strings.Index(l, "Harbor & Pine"); i >= 0 {
				clientAt = len([]rune(l[:i]))
			}
			if i := strings.Index(l, "Booking app"); i >= 0 && !strings.Contains(l, "Calendar") {
				projectAt = len([]rune(l[:i]))
			}
		}
		if projectAt-clientAt != theme.ReportIndent {
			t.Errorf("%d: project at %d, client at %d, want %d in", w, projectAt, clientAt, theme.ReportIndent)
		}

		// Wide: the bars beside the table. Narrow: above it.
		byDay, byClient := -1, -1
		for i, l := range lines {
			if strings.Contains(l, "BY DAY") {
				byDay = i
			}
			if strings.Contains(l, "BY CLIENT AND PROJECT") {
				byClient = i
			}
		}
		if w >= theme.WideMin && byDay != byClient {
			t.Errorf("%d: the bars should sit beside the table:\n%s", w, strings.Join(lines, "\n"))
		}
		if w < theme.WideMin && !(byDay >= 0 && byDay < byClient) {
			t.Errorf("%d: the bars should sit above the table:\n%s", w, strings.Join(lines, "\n"))
		}
		if dir := os.Getenv("NOTCH_RENDER_DIR"); dir != "" {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("ali-2618-reports-%d.txt", w)), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
		}
	}
}

// A short terminal drops the bars before the table gets fewer than
// minReportRows rows, and scrolls the table to keep the cursor in view.
func TestReports_ShortTerminalKeepsTableRows(t *testing.T) {
	m, _ := sampleReports(t, 90, 18)
	if m.compactChartRows() != 0 || strings.Contains(ansi.Strip(m.View()), "BY DAY") {
		t.Errorf("at 90×18 the bars should go:\n%s", ansi.Strip(m.View()))
	}
	if m.rowsBudget() < minReportRows {
		t.Errorf("rows budget %d", m.rowsBudget())
	}
	if n := len(plainLines(m.View())); n > 16 {
		t.Errorf("%d lines in 16 rows", n)
	}
	for i := 0; i < len(m.lines); i++ {
		m = pressReports(m, runeKey('j'))
		if !strings.Contains(ansi.Strip(m.View()), theme.GlyphCursor) {
			t.Fatalf("cursor on row %d is off screen", m.cursor)
		}
	}
}

// ── Export ────────────────────────────────────────────────────────────────────

func TestReports_ExportCSV(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DOWNLOAD_DIR", dir)
	m, _ := sampleReports(t, 140, 36)

	m, cmd := m.Update(runeKey('e'))
	if cmd == nil || m.IsBusy() {
		t.Fatal("e should export without opening anything")
	}
	msg, ok := cmd().(StatusMsg)
	path := filepath.Join(dir, "notch-2026-11-30-to-2026-12-03.csv")
	if !ok || !strings.Contains(string(msg), "Exported 6 entries to ") || !strings.HasSuffix(string(msg), "notch-2026-11-30-to-2026-12-03.csv") {
		t.Fatalf("status %T %q", msg, msg)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := report.WriteCSV(&want, report.Entries(m.all, m.rng)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("the file isn't report.WriteCSV's:\n%s\nwant:\n%s", got, want.String())
	}
	if n := strings.Count(string(got), "\n"); n != 7 {
		t.Errorf("%d lines, want the header and six entries", n)
	}

	// Again: a new file, the first one kept.
	if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg2 := m.exportCmd()().(StatusMsg)
	if !strings.HasSuffix(string(msg2), "notch-2026-11-30-to-2026-12-03 (2).csv") {
		t.Errorf("second export: %q", msg2)
	}
	if b, _ := os.ReadFile(path); string(b) != "keep me" {
		t.Error("the second export overwrote the first")
	}

	// A range with nothing in it says so and writes nothing.
	m = pressReports(m, runeKey('f'))
	m.fromInput.SetValue("2020-01-01")
	m.toInput.SetValue("2020-01-02")
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if e, ok := m.exportCmd()().(ErrMsg); !ok || !strings.Contains(string(e), "Nothing to export") {
		t.Errorf("empty export: %v", e)
	}
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Errorf("%d files, want 2", len(files))
	}
}

func TestReports_ExportNamesAndFolder(t *testing.T) {
	for r, want := range map[report.Range]string{
		{}:                                     "notch-all-time",
		{From: "2026-12-03", To: "2026-12-03"}: "notch-2026-12-03",
		{From: "2026-12-01"}:                   "notch-from-2026-12-01",
		{To: "2026-12-03"}:                     "notch-to-2026-12-03",
	} {
		if got := exportName(r); got != want {
			t.Errorf("exportName(%+v) = %q, want %q", r, got, want)
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DOWNLOAD_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if d, _ := exportDir(); d != home {
		t.Errorf("with no Downloads, exports go home: %q", d)
	}
	os.Mkdir(filepath.Join(home, "Downloads"), 0o755)
	if d, _ := exportDir(); d != filepath.Join(home, "Downloads") {
		t.Errorf("~/Downloads: %q", d)
	}
	os.MkdirAll(filepath.Join(home, ".config"), 0o755)
	os.Mkdir(filepath.Join(home, "Téléchargements"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte("# xdg\nXDG_DOWNLOAD_DIR=\"$HOME/Téléchargements\"\n"), 0o644)
	if d, _ := exportDir(); d != filepath.Join(home, "Téléchargements") {
		t.Errorf("user-dirs.dirs: %q", d)
	}
	if got := tildePath(filepath.Join(home, "Downloads", "x.csv")); got != "~/Downloads/x.csv" {
		t.Errorf("tildePath = %q", got)
	}
}

// ── Enter: the entries behind a row ───────────────────────────────────────────

func TestReports_EnterShowsTheRowsEntries(t *testing.T) {
	m, _ := sampleReports(t, 140, 36)
	tasks := func(es []*model.Entry) string {
		var out []string
		for _, e := range es {
			out = append(out, e.Task)
		}
		return strings.Join(out, ", ")
	}

	// Harbor & Pine is the third row (after Fieldnote Studio and its
	// project): all its entries this week, newest first.
	m = pressReports(m, runeKey('j'), runeKey('j'))
	if l := m.selectedLine(); l == nil || l.name != "Harbor & Pine" {
		t.Fatalf("selected %+v", l)
	}
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != reportsModeEntries || !m.IsBusy() {
		t.Fatalf("enter should open the entries, mode %v", m.mode)
	}
	if got := tasks(m.selectedEntries()); got != "Homepage hero and nav, Calendar sync bug, Homepage hero and nav" {
		t.Errorf("Harbor & Pine's entries: %s", got)
	}
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Harbor & Pine  ·  6:50:00  ·  $820.00") || !strings.Contains(view, "Calendar sync bug") {
		t.Errorf("entries view:\n%s", view)
	}

	// A project row: only its entries.
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEsc}, runeKey('j'))
	m = pressReports(m, tea.KeyMsg{Type: tea.KeyEnter})
	if got := tasks(m.selectedEntries()); got != "Calendar sync bug" {
		t.Errorf("Booking app's entries: %s", got)
	}
	if !strings.Contains(ansi.Strip(m.View()), "Harbor & Pine › Booking app") {
		t.Errorf("project title:\n%s", ansi.Strip(m.View()))
	}

	// e edits the selected entry there.
	m, cmd := m.Update(runeKey('e'))
	if cmd == nil {
		t.Fatal("e should load the edit form")
	}
	m, _ = m.Update(cmd())
	if m.mode != reportsModeEditEntry || m.editForm.inputs[0].Value() != "Calendar sync bug" {
		t.Fatalf("edit form: mode %v task %q", m.mode, m.editForm.inputs[0].Value())
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != reportsModeEntries {
		t.Errorf("esc should close the form back to the entries, mode %v", m.mode)
	}
}

func TestReports_EnterWithNoRowsIsNoOp(t *testing.T) {
	m := ReportsModel{mode: reportsModeView}
	got, _ := m.updateView(tea.KeyMsg{Type: tea.KeyEnter})
	if got.mode != reportsModeView {
		t.Errorf("mode after enter with no rows = %v, want to stay reportsModeView", got.mode)
	}
}

func TestReports_EntriesScrollAndEveryEntryIsReachable(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 100)
	p, _ := d.CreateProject(c.ID, "Web")
	base := time.Date(2024, 5, 1, 9, 0, 0, 0, time.Local)
	const total = 15
	for i := 0; i < total; i++ {
		start := base.Add(time.Duration(i) * time.Hour)
		end := start.Add(10 * time.Minute)
		if _, err := d.AddEntry(p.ID, fmt.Sprintf("task %d", i), "", start, &end); err != nil {
			t.Fatal(err)
		}
	}
	m := NewReports(d)
	m.SetSize(120, 15)
	m, _ = m.Update(m.loadCmd()())
	m = pressReports(m, runeKey('a'), tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != reportsModeEntries {
		t.Fatalf("mode %v", m.mode)
	}
	if m.entriesRowsBudget() >= total {
		t.Fatalf("budget %d must be smaller than %d entries", m.entriesRowsBudget(), total)
	}
	seen := map[string]bool{}
	for i := 0; i < total+3; i++ {
		view := m.View()
		for j := 0; j < total; j++ {
			if strings.Contains(view, fmt.Sprintf("task %d", j)) {
				seen[fmt.Sprintf("task %d", j)] = true
			}
		}
		m = pressReports(m, runeKey('j'))
	}
	if len(seen) != total {
		t.Errorf("saw %d of %d entries", len(seen), total)
	}
	if max := total - m.entriesRowsBudget(); m.entriesOffset > max {
		t.Errorf("entriesOffset %d past %d", m.entriesOffset, max)
	}
}

// ── Modes, keys and loading ───────────────────────────────────────────────────

func TestReports_HelpAndBusyByMode(t *testing.T) {
	keys := func(hs []Hotkey) string {
		var out []string
		for _, h := range hs {
			out = append(out, h.Key+" "+h.Label)
		}
		return strings.Join(out, ", ")
	}
	m := ReportsModel{}
	if got := keys(m.Help()); got != "t today, w week, m month, f custom, e export CSV, ↵ entries" || m.IsBusy() {
		t.Errorf("report keys %q busy %v", got, m.IsBusy())
	}
	for _, mode := range []reportsMode{reportsModeCustom, reportsModeEntries, reportsModeEditEntry} {
		m.mode = mode
		if !m.IsBusy() {
			t.Errorf("mode %v should capture keys", mode)
		}
	}
	m.mode = reportsModeEntries
	if got := keys(m.Help()); !strings.Contains(got, "esc back") || !strings.Contains(got, "e edit") {
		t.Errorf("entries keys %q", got)
	}
}

func TestReports_LoadCmdError(t *testing.T) {
	d := newTestDB(t)
	d.Close()
	m := ReportsModel{db: d}
	if _, ok := m.loadCmd()().(ErrMsg); !ok {
		t.Error("loadCmd on a closed db should report an error")
	}
}

// TestEntryCols_RowWidthMatchesDivider: an entry row wider than the
// content column wraps onto a second line under app.go's Width(cw) and
// pushes the header off screen.
func TestEntryCols_RowWidthMatchesDivider(t *testing.T) {
	for _, w := range []int{64, 80, 100, 120, 150, 200} {
		m := ReportsModel{width: w}
		date, task, dur, earned, status := m.entryCols()
		if got := theme.Gutter + date + task + dur + earned + status; got != usableWidth(w) {
			t.Errorf("width %d: entry row is %d wide, want %d", w, got, usableWidth(w))
		}
	}
}
