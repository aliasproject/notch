package views

// The Timers tab's list screen (ALI-2615), drawn from the design canvas's
// "Redesign · TUI · Timers" (140×40) and "90 columns" boards:
//
//   - a hero for the running timer: block-digit elapsed time, and today's,
//     this week's and unbilled totals beside it;
//   - range chips (t w m a f);
//   - the entries grouped by day, each day with its subtotal, and a total;
//   - at theme.WideMin columns and up, the selected entry's detail pane;
//     below that, a compact hero, no CLIENT › PROJECT column, and a one-line
//     summary of the selected entry (enter opens the detail pane over it).
//
// Status reads as a glyph and a word (○ unbilled, ◐ invoiced, ● paid,
// ▶ running), so colour is never the only signal.

import (
	"fmt"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/status"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// ── Styled segments ───────────────────────────────────────────────────────────
//
// Every visible character, spaces included, carries an explicit background:
// lipgloss drops leading unstyled whitespace when the body column re-renders
// a line, and an unstyled gap would show the terminal's own background.

type seg struct {
	s    string
	fg   lipgloss.Color // "" means cText
	bg   lipgloss.Color // "" means the line's background
	bold bool
}

func segsWidth(segs []seg) int {
	w := 0
	for _, s := range segs {
		w += lipgloss.Width(s.s)
	}
	return w
}

func renderSegs(bg lipgloss.Color, segs ...seg) string {
	var b strings.Builder
	for _, s := range segs {
		if s.s == "" {
			continue
		}
		st := lipgloss.NewStyle().Background(bg).Foreground(cText)
		if s.bg != "" {
			st = st.Background(s.bg)
		}
		if s.fg != "" {
			st = st.Foreground(s.fg)
		}
		if s.bold {
			st = st.Bold(true)
		}
		b.WriteString(st.Render(s.s))
	}
	return b.String()
}

// spread lays left out from the start of a w-wide line and right against its
// end, filling the gap with bg. The caller keeps the two from overlapping.
func spread(w int, bg lipgloss.Color, left, right []seg) string {
	gap := w - segsWidth(left) - segsWidth(right)
	if gap < 0 {
		gap = 0
	}
	return renderSegs(bg, left...) + renderSegs(bg, seg{s: strings.Repeat(" ", gap)}) + renderSegs(bg, right...)
}

func blankLine(w int) string {
	return renderSegs(cBg, seg{s: strings.Repeat(" ", max(0, w))})
}

// fit truncates s to w cells and pads it to exactly w.
func fit(s string, w int) string {
	s = truncate(s, w)
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// fitRight truncates s to w cells and right-aligns it in w.
func fitRight(s string, w int) string {
	s = truncate(s, w)
	return strings.Repeat(" ", max(0, w-lipgloss.Width(s))) + s
}

// ── Money and time ────────────────────────────────────────────────────────────

// formatMoney renders an amount as "$1,057.50".
func formatMoney(x float64) string {
	s := fmt.Sprintf("%.2f", status.Cents(x))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := "$" + b.String() + "." + frac
	if neg {
		out = "-" + out
	}
	return out
}

// formatRate renders an hourly rate as "$120/h", dropping zero cents.
func formatRate(r float64) string {
	m := formatMoney(r)
	return strings.TrimSuffix(m, ".00") + "/h"
}

func clockTime(t time.Time) string { return t.Local().Format("3:04 PM") }

// entryTimes is an entry's start and end, "11:00 AM – 12:30 PM", or
// "2:12 PM – now" while it runs. sep goes between them.
func entryTimes(e *model.Entry, sep string) string {
	end := "now"
	if e.EndTime != nil {
		end = clockTime(*e.EndTime)
	}
	return clockTime(e.StartTime) + sep + end
}

// durationAt is e's length at now: a running entry's time so far, in whole
// seconds, so the hero, the rows and the day subtotals drawn from one now
// always agree.
func durationAt(e *model.Entry, now time.Time) time.Duration {
	if e.EndTime != nil {
		return e.EndTime.Sub(e.StartTime)
	}
	return max(0, now.Sub(e.StartTime).Truncate(time.Second))
}

// earned is e's earnings at now at its client's usable rate, and whether it
// has a rate at all.
func earned(e *model.Entry, now time.Time) (float64, bool) {
	rate := status.HourlyRate(e)
	if rate == 0 {
		return 0, false
	}
	return durationAt(e, now).Hours() * rate, true
}

func earnedText(e *model.Entry, now time.Time) string {
	if x, ok := earned(e, now); ok {
		return formatMoney(x)
	}
	return "—"
}

func placeText(e *model.Entry) string {
	if e.Project == nil {
		return ""
	}
	if e.Project.Client == nil {
		return e.Project.Name
	}
	return e.Project.Client.Name + " › " + e.Project.Name
}

// entryStatus is e's status glyph and word, and the colour it's drawn in.
func entryStatus(e *model.Entry) (string, lipgloss.Color) {
	switch {
	case e.IsRunning():
		return theme.GlyphRunning + " running", cGreen
	case e.Paid:
		return theme.GlyphPaid + " paid", cGreen
	case e.Invoiced:
		return theme.GlyphInvoiced + " invoiced", cAccent
	default:
		return theme.GlyphUnbilled + " unbilled", cSubtle
	}
}

// ── Block digits ──────────────────────────────────────────────────────────────

// blockGlyphs draws digits three cells wide and three rows tall in half
// blocks, as on the board.
var blockGlyphs = map[rune][3]string{
	'0': {"█▀█", "█ █", "█▄█"},
	'1': {"▀█ ", " █ ", "▄█▄"},
	'2': {"▀▀█", "█▀▀", "█▄▄"},
	'3': {"▀▀█", " ▀█", "▄▄█"},
	'4': {"█ █", "▀▀█", "  █"},
	'5': {"█▀▀", "▀▀█", "▄▄█"},
	'6': {"█▀▀", "█▀█", "█▄█"},
	'7': {"▀▀█", "  █", "  █"},
	'8': {"█▀█", "█▀█", "█▄█"},
	'9': {"█▀█", "▀▀█", "▄▄█"},
	':': {" ", "▀", "▀"},
}

// blockText renders s ("1:23:46") as three rows of block digits, one
// column apart.
func blockText(s string) [3]string {
	var rows [3][]string
	for _, r := range s {
		g, ok := blockGlyphs[r]
		if !ok {
			continue
		}
		for i := range rows {
			rows[i] = append(rows[i], g[i])
		}
	}
	var out [3]string
	for i := range rows {
		out[i] = strings.Join(rows[i], " ")
	}
	return out
}

// ── Totals ────────────────────────────────────────────────────────────────────

// heroTotals is the hero's today, this week and unbilled. Today and the
// week include the running timer's time so far, clipped to midnight and to
// Monday, so they tick with it; unbilled counts finished entries only, like
// `notch summary`.
type heroTotals struct {
	today, week time.Duration
	unbilled    float64
}

func (m TimersModel) heroTotalsAt(now time.Time) heroTotals {
	s := status.Summarize(m.entries, m.entries, now)
	t := heroTotals{
		today:    time.Duration(s.TodaySeconds) * time.Second,
		week:     time.Duration(s.WeekSeconds) * time.Second,
		unbilled: s.Unbilled,
	}
	if r := m.runningEntry(); r != nil {
		t.today += clipSince(r.StartTime, status.StartOfDay(now), now)
		t.week += clipSince(r.StartTime, status.StartOfWeek(now), now)
	}
	return t
}

// clipSince is the part of [start, now] after from.
func clipSince(start, from, now time.Time) time.Duration {
	if start.Before(from) {
		start = from
	}
	if !now.After(start) {
		return 0
	}
	return now.Sub(start).Truncate(time.Second)
}

func (m TimersModel) runningEntry() *model.Entry {
	for _, e := range m.entries {
		if e.IsRunning() {
			return e
		}
	}
	return nil
}

// total is a set of entries' time, and their earnings rounded once, with
// paid false if none of them has a rate.
type total struct {
	d    time.Duration
	x    float64
	paid bool
}

func (t total) duration() string { return model.FormatDuration(t.d) }

func (t total) money() string {
	if !t.paid {
		return "—"
	}
	return formatMoney(t.x)
}

func (t total) text() string { return t.duration() + "  ·  " + t.money() }

func sumEntries(es []*model.Entry, now time.Time) total {
	var t total
	for _, e := range es {
		t.d += durationAt(e, now)
		if v, ok := earned(e, now); ok {
			t.x += v
			t.paid = true
		}
	}
	t.x = status.Cents(t.x)
	return t
}

// dayTotals sums the filtered entries by local day ("2006-01-02"), and
// returns the widest duration and amount among them, so every day header's
// subtotal lines up in the same two columns.
func (m TimersModel) dayTotals(now time.Time) (days map[string]total, durW, moneyW int) {
	byDay := map[string][]*model.Entry{}
	for _, e := range m.filtered {
		k := e.StartTime.Local().Format("2006-01-02")
		byDay[k] = append(byDay[k], e)
	}
	days = make(map[string]total, len(byDay))
	for k, es := range byDay {
		t := sumEntries(es, now)
		days[k] = t
		durW = max(durW, lipgloss.Width(t.duration()))
		moneyW = max(moneyW, lipgloss.Width(t.money()))
	}
	return days, durW, moneyW
}

// ── Layout ────────────────────────────────────────────────────────────────────

// chipRows is the blank, the range chips and the blank under the hero.
const chipRows = 3

// paneMinRows is the least the detail pane shrinks to (see renderDetailBox):
// its two borders, the task, and the most keys an entry offers.
func paneMinRows() int {
	finished := &model.Entry{EndTime: &time.Time{}}
	return 3 + len(detailKeys(finished))
}

// wide reports whether the view gets the wide layout: theme.WideMin columns
// and up, and tall enough for the detail pane to fit below the hero and
// the range chips. Shorter terminals get the compact layout, whose details
// open over the list, rather than a wide one with a blank pane.
func (m TimersModel) wide() bool {
	return m.width >= theme.WideMin && m.innerHeight()-theme.HeroRows-chipRows >= paneMinRows()
}

// innerWidth is the content column's width inside its margins.
func (m TimersModel) innerWidth() int { return usableWidth(m.width) }

// innerHeight is the content column's height inside its top and bottom
// padding.
func (m TimersModel) innerHeight() int { return max(1, m.height-2) }

// tableWidth is the list's width: all of it in the compact layout, and what
// the detail pane and its two-column gap leave in the wide one.
func (m TimersModel) tableWidth() int {
	if m.wide() {
		return m.innerWidth() - theme.PaneGap - theme.DetailWidth
	}
	return m.innerWidth()
}

// Fixed list columns (design/tokens.json): the cursor gutter and the space
// after it, then DURATION, a gap, STATUS, EARNED and a trailing space.
const (
	tLead     = theme.Gutter + 1
	tDuration = theme.ColDuration
	tGap      = theme.ColGap
	tStatus   = theme.ColStatus
	tEarned   = theme.ColEarned
	tTrail    = theme.ColTrail
)

// tableCols returns the flexible column widths: TASK, CLIENT › PROJECT
// (0 in the compact layout) and STATUS.
func (m TimersModel) tableCols() (task, place, stat int) {
	tw := m.tableWidth()
	if m.wide() {
		flex := max(2, tw-tLead-tDuration-tGap-tStatus-tEarned-tTrail)
		place = flex/2 - 1
		return flex - place, place, tStatus
	}
	flex := max(2, tw-tLead-tDuration-tGap-tEarned-tTrail)
	stat = max(tStatus, flex*5/12)
	return max(1, flex-stat), 0, stat
}

// Fixed rows around the list: the hero (tui-hero-rows, or
// tui-hero-rows-compact), a blank,
// the range chips and a blank; then the column titles and a rule above the
// rows, and a rule and the totals below. The compact layout also keeps a
// blank and two summary rows at the bottom.
func (m TimersModel) heroRows() int {
	if m.wide() {
		return theme.HeroRows
	}
	return theme.HeroRowsCompact
}

func (m TimersModel) fixedRows() int {
	rows := m.heroRows() + chipRows + 2 + 2
	if !m.wide() {
		rows += 3
	}
	return rows
}

// ── Hero ──────────────────────────────────────────────────────────────────────

func boxTop(w int) string {
	return renderSegs(cBg, seg{s: "╭" + strings.Repeat("─", max(0, w-2)) + "╮", fg: cBorder})
}

func boxBottom(w int) string {
	return renderSegs(cBg, seg{s: "╰" + strings.Repeat("─", max(0, w-2)) + "╯", fg: cBorder})
}

func boxSide() seg { return seg{s: "│", fg: cBorder} }

func (m TimersModel) heroWide(w int, now time.Time) []string {
	t := m.heroTotalsAt(now)
	stats := [3][2]string{
		{"Today", model.FormatDuration(t.today)},
		{"This week", model.FormatDuration(t.week)},
		{"Unbilled", formatMoney(t.unbilled)},
	}
	labelW, valueW := 0, 0
	for _, s := range stats {
		labelW = max(labelW, lipgloss.Width(s[0]))
		valueW = max(valueW, lipgloss.Width(s[1]))
	}
	// At least a "$1,000.00" wide, so the column doesn't shift as totals
	// grow past a thousand.
	valueW = max(valueW, lipgloss.Width(formatMoney(1000)))
	statsW := 1 + labelW + 2 + valueW + 2
	leftW := max(10, w-2-1-statsW)

	var left [theme.HeroRows - 2][2][]seg // per row inside the borders: left- and right-aligned parts
	if r := m.runningEntry(); r != nil {
		digits := blockText(model.FormatDuration(durationAt(r, now)))
		meta := "since " + clockTime(r.StartTime)
		if rate := status.HourlyRate(r); rate != 0 {
			x, _ := earned(r, now)
			meta += "  ·  " + formatRate(rate) + "  ·  " + formatMoney(x) + " so far"
		}
		textW := max(1, leftW-2-lipgloss.Width(digits[0])-4)
		left[0] = [2][]seg{{{s: "NOW TRACKING", fg: cGreen, bold: true}}, {{s: digits[0], fg: cGreen, bold: true}}}
		left[1] = [2][]seg{{{s: truncate(r.Task, textW), bold: true}}, {{s: digits[1], fg: cGreen, bold: true}}}
		left[2] = [2][]seg{{{s: truncate(placeText(r), textW), fg: cDim}}, {{s: digits[2], fg: cGreen, bold: true}}}
		left[3] = [2][]seg{{{s: truncate(meta, textW), fg: cSubtle}}, {{s: "elapsed", fg: cSubtle}}}
	} else {
		textW := max(1, leftW-4)
		left[0] = [2][]seg{{{s: "NOT TRACKING", fg: cSubtle, bold: true}}, nil}
		left[1] = [2][]seg{{{s: "Nothing is running", bold: true}}, nil}
		left[2] = [2][]seg{{{s: truncate("n starts a timer · r resumes the selected entry", textW), fg: cDim}}, nil}
	}

	out := []string{boxTop(w)}
	for i := range left {
		row := renderSegs(cBg, boxSide()) +
			spread(leftW, cBg, append([]seg{{s: "  "}}, left[i][0]...), append(left[i][1], seg{s: "  "})) +
			renderSegs(cBg, boxSide())
		var statSegs []seg
		if i < 3 {
			valFg := cText
			if i == 2 {
				valFg = cAmber
			}
			statSegs = []seg{
				{s: " " + fit(stats[i][0], labelW), fg: cSubtle},
				{s: "  " + fitRight(stats[i][1], valueW), fg: valFg, bold: true},
				{s: "  "},
			}
		}
		row += spread(statsW, cBg, statSegs, nil) + renderSegs(cBg, boxSide())
		out = append(out, row)
	}
	return append(out, boxBottom(w))
}

func (m TimersModel) heroCompact(w int, now time.Time) []string {
	t := m.heroTotalsAt(now)
	inner := max(10, w-2)
	today := "today " + model.FormatDuration(t.today)
	var rows [theme.HeroRowsCompact - 2][2][]seg
	if r := m.runningEntry(); r != nil {
		elapsed := model.FormatDuration(durationAt(r, now))
		taskW := max(1, inner-2-2-lipgloss.Width(elapsed)-4)
		placeW := max(1, inner-4-lipgloss.Width(today)-4)
		rows[0] = [2][]seg{
			{{s: "  "}, {s: theme.GlyphRunning + " ", fg: cGreen, bold: true}, {s: truncate(r.Task, taskW), bold: true}},
			{{s: elapsed, fg: cGreen, bold: true}, {s: "  "}},
		}
		rows[1] = [2][]seg{
			{{s: "    "}, {s: truncate(placeText(r), placeW), fg: cDim}},
			{{s: today, fg: cSubtle}, {s: "  "}},
		}
	} else {
		rows[0] = [2][]seg{{{s: "  "}, {s: "Nothing is running", bold: true}}, {{s: "  "}}}
		rows[1] = [2][]seg{{{s: "  "}, {s: "n starts a timer", fg: cDim}}, {{s: today, fg: cSubtle}, {s: "  "}}}
	}
	out := []string{boxTop(w)}
	for _, r := range rows {
		out = append(out, renderSegs(cBg, boxSide())+spread(inner, cBg, r[0], r[1])+renderSegs(cBg, boxSide()))
	}
	return append(out, boxBottom(w))
}

// ── Range chips ───────────────────────────────────────────────────────────────

type rangeChip struct {
	key, label string
	preset     timersPreset
}

func (m TimersModel) rangeChips() []rangeChip {
	today := rangeChip{"t", "Today", timersPresetToday}
	week := rangeChip{"w", "Week", timersPresetWeek}
	month := rangeChip{"m", "Month", timersPresetMonth}
	all := rangeChip{"a", "All", timersPresetAll}
	yesterday := rangeChip{"y", "Yesterday", timersPresetYesterday}
	// A preset with no chip of its own (y's Yesterday, and Month in the
	// compact layout) still shows while it's the active one.
	if m.wide() {
		chips := []rangeChip{today, week, month, all}
		if m.preset == timersPresetYesterday {
			chips = []rangeChip{today, yesterday, week, month, all}
		}
		return append(chips, rangeChip{"f", "Custom…", timersPresetCustom})
	}
	chips := []rangeChip{today, week, all}
	switch m.preset {
	case timersPresetMonth:
		chips = []rangeChip{today, week, month, all}
	case timersPresetYesterday:
		chips = []rangeChip{today, yesterday, week, all}
	}
	return append(chips, rangeChip{"f", "…", timersPresetCustom})
}

func (m TimersModel) renderRangeChips(w int, now time.Time) string {
	left := []seg{{s: "Range", fg: cSubtle}, {s: " "}}
	// Each chip's key sits just before it, in subtle, so the range keys
	// stay on screen.
	for _, c := range m.rangeChips() {
		chip := seg{s: " " + c.label + " ", fg: cDim}
		if c.preset == m.preset {
			chip = seg{s: chip.s, fg: cBg, bg: cPrimary, bold: true}
		}
		left = append(left, seg{s: " "}, seg{s: c.key, fg: cSubtle}, chip)
	}
	var right []seg
	if m.preset == timersPresetCustom || m.preset == timersPresetYesterday {
		right = []seg{{s: truncate(m.rangeLabelAt(now), max(0, w-segsWidth(left)-2)), fg: cSubtle}}
	}
	return spread(w, cBg, left, right)
}

// ── List ──────────────────────────────────────────────────────────────────────

func (m TimersModel) renderTableHead(tw int) []string {
	task, place, stat := m.tableCols()
	segs := []seg{{s: strings.Repeat(" ", tLead)}, {s: fit("TASK", task), fg: cSubtle, bold: true}}
	if place > 0 {
		segs = append(segs, seg{s: fit("CLIENT › PROJECT", place), fg: cSubtle, bold: true})
	}
	segs = append(segs,
		seg{s: fitRight("DURATION", tDuration), fg: cSubtle, bold: true},
		seg{s: strings.Repeat(" ", tGap)},
		seg{s: fit("STATUS", stat), fg: cSubtle, bold: true},
		seg{s: fitRight("EARNED", tEarned), fg: cSubtle, bold: true},
	)
	return []string{spread(tw, cBg, segs, nil)}
}

// rule draws a tw-wide rule, with ▲ and ▼ at its ends when more rows are
// above or below the window.
func rule(tw int, above, below bool) string {
	runes := []rune(strings.Repeat("─", max(1, tw)))
	if above {
		runes[0] = '▲'
	}
	if below {
		runes[len(runes)-1] = '▼'
	}
	return renderSegs(cBg, seg{s: string(runes), fg: cBorder})
}

// dayHeads is what every day header in one frame shares: the subtotals and
// the widths that line their two columns up.
type dayHeads struct {
	days         map[string]total
	durW, moneyW int
	now          time.Time
}

func (m TimersModel) renderDayHeaderLine(day time.Time, tw int, h dayHeads) string {
	t := h.days[day.Format("2006-01-02")]
	return spread(tw, cBg,
		[]seg{{s: " "}, {s: friendlyDayAt(day, h.now), fg: cPrimary, bold: true}},
		[]seg{{s: fitRight(t.duration(), h.durW) + "  ·  " + fitRight(t.money(), h.moneyW), fg: cSubtle}, {s: strings.Repeat(" ", tTrail)}})
}

func (m TimersModel) renderEntryRow(e *model.Entry, sel bool, tw int, now time.Time) string {
	task, place, stat := m.tableCols()
	bg := cBg
	lead := seg{s: strings.Repeat(" ", tLead)}
	if sel {
		bg = cBgAlt
		lead = seg{s: theme.GlyphCursor + strings.Repeat(" ", tLead-lipgloss.Width(theme.GlyphCursor)), fg: cPrimary}
	}
	durSeg := seg{s: fitRight(model.FormatDuration(durationAt(e, now)), tDuration)}
	if e.IsRunning() {
		durSeg.fg, durSeg.bold = cGreen, true
	}
	statText, statFg := entryStatus(e)
	segs := []seg{lead, {s: fit(truncate(e.Task, max(1, task-2)), task), bold: sel}}
	if place > 0 {
		segs = append(segs, seg{s: fit(placeText(e), place), fg: cDim})
	}
	segs = append(segs,
		durSeg,
		seg{s: strings.Repeat(" ", tGap)},
		seg{s: fit(statText, stat), fg: statFg},
		seg{s: fitRight(earnedText(e, now), tEarned), fg: cDim},
	)
	return spread(tw, bg, segs, nil)
}

func (m TimersModel) renderListFoot(tw int, now time.Time) []string {
	n := len(m.filtered)
	all := sumEntries(m.filtered, now)
	return []string{
		rule(tw, false, false),
		spread(tw, cBg,
			[]seg{{s: " "}, {s: fmt.Sprintf("%d %s", n, plural(n, "entry", "entries")), fg: cSubtle}},
			[]seg{{s: "Total  " + all.text(), bold: true}, {s: strings.Repeat(" ", tTrail)}}),
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// renderList is the list's column titles, its window of day headers and
// entries (with a sticky day header when the window starts mid-day), and
// the totals: always the same height while scrolling.
func (m TimersModel) renderList(tw int, now time.Time) []string {
	h := dayHeads{now: now}
	h.days, h.durW, h.moneyW = m.dayTotals(now)
	out := m.renderTableHead(tw)
	lines := m.buildLines()
	budget := m.rowsBudget()
	start := max(0, m.offset)
	end := windowEnd(lines, start, budget)
	visible := lines[start:end]
	out = append(out, rule(tw, start > 0, end < len(lines)))
	rows := 0
	if len(visible) > 0 && visible[0].kind != timersLineHeader {
		e := m.filtered[visible[0].entryIdx]
		out = append(out, m.renderDayHeaderLine(e.StartTime.Local(), tw, h))
		rows++
	}
	for _, l := range visible {
		if l.kind == timersLineHeader {
			out = append(out, m.renderDayHeaderLine(l.day, tw, h))
		} else {
			out = append(out, m.renderEntryRow(m.filtered[l.entryIdx], l.entryIdx == m.cursor, tw, now))
		}
		rows++
	}
	if len(lines) > budget {
		for ; rows < budget; rows++ {
			out = append(out, blankLine(tw))
		}
	}
	return append(out, m.renderListFoot(tw, now)...)
}

// ── Detail pane ───────────────────────────────────────────────────────────────

// detailKeys lists the keys the detail pane offers for e.
func detailKeys(e *model.Entry) [][2]string {
	if e.IsRunning() {
		return [][2]string{{"space", "stop"}, {"e", "edit"}, {"d", "delete"}}
	}
	inv, paid := "mark invoiced", "mark paid"
	if e.Invoiced {
		inv = "unmark invoiced"
	}
	if e.Paid {
		paid = "unmark paid"
	}
	return [][2]string{{"i", inv}, {"p", paid}, {"e", "edit"}, {"r", "resume"}, {"d", "delete"}}
}

// boxRow is one row of the detail box and how readily it goes when the box
// must fit fewer rows: 0 never goes (the borders, the task and the keys);
// higher numbers go first.
type boxRow struct {
	s    string
	drop int
}

// Drop ranks, highest first: spacing, then the extra lines of a long note,
// then the fields the list or summary already shows, then the rest. The
// borders, the task and the keys always stay, so the box stays closed and
// every key stays reachable.
const (
	dropSpacing   = 9
	dropMoreNotes = 8
	dropSpacer    = 7
	dropRate      = 6
	dropPlace     = 5
	dropDate      = 4
	dropRule      = 3
	dropMoney     = 2
	dropCore      = 1
)

// renderDetailBox draws e's detail box w wide and at most rows tall,
// dropping rows by rank to fit (see boxRow). It returns nil when even the
// borders, the task and the keys don't fit, or rows is 0 or less.
func (m TimersModel) renderDetailBox(e *model.Entry, w, rows int, now time.Time) []string {
	inner := max(10, w-2)
	labelW := theme.DetailLabel
	valueW := max(1, inner-2-labelW)
	side := renderSegs(cBg, boxSide())
	row := func(segs ...seg) string {
		return side + spread(inner, cBg, append([]seg{{s: " "}}, segs...), []seg{{s: " "}}) + side
	}
	field := func(label string, value seg, drop int) boxRow {
		value.s = truncate(value.s, valueW)
		if value.fg == "" {
			value.fg = cDim
		}
		return boxRow{row(seg{s: fit(label, labelW), fg: cSubtle}, value), drop}
	}

	title := " Entry "
	top := renderSegs(cBg,
		seg{s: "╭─", fg: cBorder}, seg{s: title, bold: true},
		seg{s: strings.Repeat("─", max(0, w-3-lipgloss.Width(title))) + "╮", fg: cBorder})

	statText, statFg := entryStatus(e)
	rate := "—"
	if r := status.HourlyRate(e); r != 0 {
		rate = formatRate(r)
	}
	client, project := "—", "—"
	if e.Project != nil {
		project = e.Project.Name
		if e.Project.Client != nil {
			client = e.Project.Client.Name
		}
	}

	box := []boxRow{{top, 0}, {row(), dropSpacing},
		field("Task", seg{s: e.Task, fg: cText, bold: true}, 0),
		field("Client", seg{s: client}, dropPlace),
		field("Project", seg{s: project}, dropPlace),
		field("Date", seg{s: e.StartTime.Local().Format("Mon, Jan 2")}, dropDate),
		field("Time", seg{s: entryTimes(e, " – ")}, dropCore),
		field("Duration", seg{s: model.FormatDuration(durationAt(e, now))}, dropRate),
		field("Rate", seg{s: rate}, dropRate),
		field("Earned", seg{s: earnedText(e, now), fg: cText, bold: true}, dropMoney),
		field("Status", seg{s: statText, fg: statFg}, dropCore),
	}
	notes := wrapWords(strings.TrimSpace(e.Notes), valueW)
	if len(notes) == 0 {
		notes = []string{"—"}
	}
	if len(notes) > theme.DetailNoteRows {
		notes = notes[:theme.DetailNoteRows]
		notes[len(notes)-1] = truncate(notes[len(notes)-1]+" …", valueW)
	}
	for i, n := range notes {
		label, drop := "", dropMoreNotes
		if i == 0 {
			label, drop = "Notes", dropDate
		}
		box = append(box, field(label, seg{s: n}, drop))
	}
	box = append(box, boxRow{row(), dropSpacer}, boxRow{row(seg{s: strings.Repeat("─", max(0, inner-2)), fg: cBorder}), dropRule})
	for _, k := range detailKeys(e) {
		box = append(box, boxRow{row(seg{s: " " + k[0] + " ", bg: cBgAlt, bold: true}, seg{s: " " + k[1], fg: cSubtle}), 0})
	}
	box = append(box, boxRow{row(), dropSpacing}, boxRow{boxBottom(w), 0})
	return fitBox(box, rows)
}

// fitBox drops rows from box, highest rank first and the last of a rank
// first, until it fits in rows. It returns nil when it can't, and for rows
// of 0 or less: no box at all rather than one past the bottom.
func fitBox(box []boxRow, rows int) []string {
	if rows <= 0 {
		return nil
	}
	box = append([]boxRow(nil), box...)
	for len(box) > rows {
		at := -1
		for i, r := range box {
			if r.drop > 0 && (at < 0 || r.drop >= box[at].drop) {
				at = i
			}
		}
		if at < 0 {
			return nil
		}
		box = append(box[:at], box[at+1:]...)
	}
	out := make([]string, len(box))
	for i, r := range box {
		out[i] = r.s
	}
	return out
}

// wrapWords wraps s into lines of at most w cells, breaking at spaces and
// hard-breaking words longer than w. Line breaks in s start new lines.
func wrapWords(s string, w int) []string {
	if s == "" || w <= 0 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for lipgloss.Width(word) > w {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				head := ansi.Truncate(word, w, "")
				if head == "" { // a character wider than w
					head = string([]rune(word)[:1])
				}
				out = append(out, head)
				word = strings.TrimPrefix(word, head)
			}
			switch {
			case line == "":
				line = word
			case lipgloss.Width(line)+1+lipgloss.Width(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// renderSummary is the compact layout's one-line summary of the selected
// entry, and the hint to open its detail pane.
func (m TimersModel) renderSummary(w int) []string {
	e := m.selectedEntry()
	if e == nil {
		return []string{blankLine(w), blankLine(w)}
	}
	task := truncate(e.Task, max(1, w/2))
	rest := "  · " + placeText(e) + " · " + entryTimes(e, "–")
	if placeText(e) == "" {
		rest = "  · " + entryTimes(e, "–")
	}
	return []string{
		spread(w, cBg, []seg{{s: task, bold: true}, {s: truncate(rest, max(0, w-lipgloss.Width(task))), fg: cDim}}, nil),
		spread(w, cBg, []seg{{s: "enter for details", fg: cSubtle}}, nil),
	}
}

// ── Assembly ──────────────────────────────────────────────────────────────────

func (m TimersModel) viewList() string {
	return m.viewListAt(time.Now())
}

func (m TimersModel) viewListAt(now time.Time) string {
	m.clampOffset() // m is a copy: this only aligns the window drawn here
	w := m.innerWidth()
	if len(m.entries) == 0 && m.mode != timersModeFilter {
		return m.viewFirstRun()
	}
	var out []string
	if m.wide() {
		out = m.heroWide(w, now)
	} else {
		out = m.heroCompact(w, now)
	}
	out = append(out, blankLine(w), m.renderRangeChips(w, now), blankLine(w))

	switch {
	case m.mode == timersModeFilter:
		out = append(out, strings.Split(m.renderFilterBar(), "\n")...)
		return strings.Join(out, "\n")
	case len(m.filtered) == 0:
		out = append(out, strings.Split(m.viewEmptyState(), "\n")...)
		return strings.Join(out, "\n")
	}

	tw := m.tableWidth()
	list := m.renderList(tw, now)
	if m.wide() {
		var pane []string
		if e := m.selectedEntry(); e != nil {
			pane = m.renderDetailBox(e, theme.DetailWidth, m.innerHeight()-len(out), now)
		}
		for i := 0; i < max(len(list), len(pane)); i++ {
			l, p := blankLine(tw), blankLine(theme.DetailWidth)
			if i < len(list) {
				l = list[i]
			}
			if i < len(pane) {
				p = pane[i]
			}
			out = append(out, l+blankLine(theme.PaneGap)+p)
		}
	} else {
		out = append(out, list...)
		for len(out) < m.innerHeight()-2 {
			out = append(out, blankLine(w))
		}
		out = append(out, m.renderSummary(w)...)
	}
	body := strings.Join(out, "\n")

	if m.detailOpen && !m.wide() {
		if e := m.selectedEntry(); e != nil {
			if box := m.renderDetailBox(e, theme.DetailWidth, m.innerHeight(), now); box != nil {
				body = centerOverlay(body, strings.Join(box, "\n"))
			}
		}
	}
	return body
}

// viewEmptyState is the list's place when the range shows no entries.
func (m TimersModel) viewEmptyState() string {
	return StyleTitle.Render("No entries for this range.") + "\n\n" +
		StyleMuted.Render("Press t for today, a for all time, or f to pick a custom range.")
}

// firstRunMark is the stopwatch drawn on the first-run screen.
var firstRunMark = []string{
	"  ╭───╮  ",
	" ╭┴───┴╮ ",
	" │  ╷  │ ",
	" │  ╰─ │ ",
	" ╰─────╯ ",
}

// viewFirstRun fills the tab before anything has been tracked: the mark,
// one sentence, one action, and a tip, centred.
func (m TimersModel) viewFirstRun() string {
	w, h := m.innerWidth(), m.innerHeight()
	center := func(s string, fg lipgloss.Color, bg lipgloss.Color, bold bool) string {
		s = truncate(s, w)
		left := (w - ansi.StringWidth(s)) / 2
		return blankLine(left) + renderSegs(cBg, seg{s: s, fg: fg, bg: bg, bold: bold}) + blankLine(w-left-ansi.StringWidth(s))
	}
	var rows []boxRow
	for _, l := range firstRunMark {
		rows = append(rows, boxRow{center(l, cHighlight, "", false), dropKeep})
	}
	rows = append(rows,
		boxRow{blankLine(w), dropGap}, boxRow{blankLine(w), dropMargin},
		boxRow{center("Nothing tracked yet", cText, "", true), dropKeep},
		boxRow{blankLine(w), dropGap},
	)
	for _, l := range wrapWords("Press n to start your first timer. Clients and projects are created as you type.", w) {
		rows = append(rows, boxRow{center(l, cDim, "", false), dropKeep})
	}
	rows = append(rows,
		boxRow{blankLine(w), dropGap}, boxRow{blankLine(w), dropMargin},
		boxRow{center("  n  New timer  ", cBg, cPrimary, true), dropKeep},
		boxRow{blankLine(w), dropGap}, boxRow{blankLine(w), dropMargin},
	)
	for _, l := range wrapWords("Tip: the aliasOS bar widget starts and stops these timers too.", w) {
		rows = append(rows, boxRow{center(l, cSubtle, "", false), dropHint})
	}
	lines := fitRows(rows, h)
	top := max(0, (h-len(lines))/2)
	out := make([]string, 0, h)
	for range top {
		out = append(out, blankLine(w))
	}
	out = append(out, lines...)
	for len(out) < h {
		out = append(out, blankLine(w))
	}
	return strings.Join(out, "\n")
}
