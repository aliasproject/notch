package views

// Drawing the Reports tab (ALI-2618). From theme.WideMin columns, and tall
// enough, the hours bars sit left of the table, as on the 140×40 board;
// narrower or shorter terminals stack them, with shorter bars, and drop
// the bars when the table would get fewer than tui-report-min-rows rows.
//
// Colour is never the only signal: the on range chip is a filled block,
// each bar has its hours written under it and today's day name is bold,
// invoiced and paid are counts, and the selected row has the ▌ cursor.

import (
	"fmt"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/report"
	"github.com/aliasproject/notch/internal/status"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/lipgloss"
)

// Rows of the screen's top: the range chips and a blank, then the stat
// cards and a blank. Wide cards are boxes (their lines between a top and a
// bottom border); compact ones drop the borders.
const (
	reportTopRows        = 2 + statCardLines + 2 + 1
	reportTopRowsCompact = 2 + statCardLines + 1
)

// barsRows is the chart's height at a bar height: its title, the bars, and
// the day and hours labels under them.
func barsRows(barRows int) int { return 1 + barRows + 2 }

func (m ReportsModel) innerWidth() int  { return usableWidth(m.width) }
func (m ReportsModel) innerHeight() int { return max(1, m.height-2) }

// wide reports whether the bars sit beside the table: theme.WideMin
// columns and up, with room under the cards for the bars and the running
// note.
func (m ReportsModel) wide() bool {
	return m.width >= theme.WideMin &&
		m.innerHeight()-reportTopRows >= max(barsRows(theme.BarRows)+2, m.tableFixed()+theme.ReportMinRows)
}

// compactChartRows is what the stacked bars take, with the blank under
// them, or 0 when the table needs the room.
func (m ReportsModel) compactChartRows() int {
	rows := barsRows(theme.BarRowsCompact) + 1
	if m.compactRowsWith(rows) < theme.ReportMinRows {
		return 0
	}
	return rows
}

func (m ReportsModel) compactRowsWith(chart int) int {
	rows := m.innerHeight() - reportTopRowsCompact - chart - m.tableFixed()
	if m.running() != nil {
		rows-- // the running note under the table
	}
	return rows
}

// rowsBudget is how many table rows fit.
func (m ReportsModel) rowsBudget() int {
	if m.wide() {
		return max(1, m.innerHeight()-reportTopRows-m.tableFixed())
	}
	return max(1, m.compactRowsWith(m.compactChartRows()))
}

// clampOffset keeps the cursor's row inside the visible window, scrolling
// only when it reaches an edge.
func (m *ReportsModel) clampOffset() {
	budget := m.rowsBudget()
	n := len(m.lines)
	if n <= budget {
		m.offset = 0
		return
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+budget {
		m.offset = m.cursor - budget + 1
	}
	m.offset = max(0, min(m.offset, n-budget))
}

// ── View ──────────────────────────────────────────────────────────────────────

func (m ReportsModel) View() string {
	w, h := m.innerWidth(), m.innerHeight()
	switch m.mode {
	case reportsModeCustom:
		return modalOver(m.renderReport(), w, h, m.viewCustom(w, h))
	case reportsModeEntries:
		return m.renderEntriesView()
	case reportsModeEditEntry:
		return modalOver(m.renderEntriesView(), w, h, m.editForm.view(w, h, "Save"))
	}
	return m.renderReport()
}

// renderReport is the report screen: chips, cards, then the bars and the
// table, side by side or stacked.
func (m ReportsModel) renderReport() string {
	w := m.innerWidth()
	now := m.clock()
	out := []string{m.renderRangeChips(w), blankLine(w)}
	wide := m.wide()
	out = append(out, m.renderCards(w, wide)...)
	out = append(out, blankLine(w))

	if wide {
		tableW := w / 2
		chartW := w - tableW - theme.PaneGap
		left := m.renderBars(chartW, theme.BarRows, now)
		if m.running() != nil {
			left = append(left, blankLine(chartW), renderSegs(cBg, seg{s: truncate(runningNote, chartW), fg: cSubtle}))
		}
		right := m.renderTable(tableW)
		for i := 0; i < max(len(left), len(right)); i++ {
			l, r := blankLine(chartW), blankLine(tableW)
			if i < len(left) {
				l = padTo(left[i], chartW)
			}
			if i < len(right) {
				r = right[i]
			}
			out = append(out, l+blankLine(theme.PaneGap)+r)
		}
		return strings.Join(out, "\n")
	}

	if m.compactChartRows() > 0 {
		out = append(out, m.renderBars(w, theme.BarRowsCompact, now)...)
		out = append(out, blankLine(w))
	}
	out = append(out, m.renderTable(w)...)
	if m.running() != nil {
		out = append(out, padTo(renderSegs(cBg, seg{s: truncate(runningNote, w), fg: cSubtle}), w))
	}
	return strings.Join(out, "\n")
}

// runningNote says why the running timer's time isn't in the report.
const runningNote = "Running timer not counted until it stops."

// ── Numbers ───────────────────────────────────────────────────────────────────

// fitHours renders secs as h:mm:ss in at most w cells, or as whole hours
// ("1235h") when that's too wide; like fitMoney (money.go), it never cuts.
func fitHours(secs int64, w int) string {
	if s := model.FormatDuration(time.Duration(secs) * time.Second); lipgloss.Width(s) <= w {
		return s
	}
	return fmt.Sprintf("%.0fh", float64(secs)/3600)
}

// ── Range chips ───────────────────────────────────────────────────────────────

type reportsChip struct {
	key, label string
	preset     reportsPreset
}

var reportsChips = []reportsChip{
	{"t", "Today", reportsPresetToday},
	{"w", "Week", reportsPresetWeek},
	{"m", "Month", reportsPresetMonth},
	{"y", "Year", reportsPresetYear},
	{"a", "All", reportsPresetAll},
	{"f", "Custom…", reportsPresetCustom},
}

// renderRangeChips is the Range line: each chip with its key before it in
// subtle, as on the Timers tab, the on one filled; then the dates, when
// there's room.
func (m ReportsModel) renderRangeChips(w int) string {
	left := []seg{{s: "Range", fg: cSubtle}, {s: " "}}
	for _, c := range reportsChips {
		chip := seg{s: " " + c.label + " ", fg: cDim}
		if c.preset == m.preset {
			chip = seg{s: chip.s, fg: cBg, bg: cPrimary, bold: true}
		}
		left = append(left, seg{s: " "}, seg{s: c.key, fg: cSubtle}, chip)
	}
	if room := w - segsWidth(left) - 3; room >= 8 {
		left = append(left, seg{s: "   "}, seg{s: truncate(rangeLabel(m.rng), room), fg: cDim})
	}
	return spread(w, cBg, left, nil)
}

// rangeLabel names a range's dates: "Nov 30 – Dec 3, 2026", "Dec 3, 2026"
// for one day, "From …" or "Up to …" for an open side, or "All time".
func rangeLabel(r report.Range) string {
	parse := func(s string) (time.Time, bool) {
		t, err := time.ParseInLocation("2006-01-02", s, time.Local)
		return t, err == nil
	}
	from, okF := parse(r.From)
	to, okT := parse(r.To)
	switch {
	case !okF && !okT:
		return "All time"
	case !okF:
		return "Up to " + to.Format("Jan 2, 2006")
	case !okT:
		return "From " + from.Format("Jan 2, 2006")
	case r.From == r.To:
		return to.Format("Jan 2, 2006")
	case from.Year() == to.Year():
		return from.Format("Jan 2") + " – " + to.Format("Jan 2, 2006")
	}
	return from.Format("Jan 2, 2006") + " – " + to.Format("Jan 2, 2006")
}

// ── Stat cards ────────────────────────────────────────────────────────────────

type statCard struct {
	label string
	value func(w int) string // fitted to w cells
	sub   func(w int) string
	fg    lipgloss.Color
}

// cardText is what a card shows, a line each: its label, its value and
// the line under the value.
type cardText [3]seg

// statCardLines is how many lines of text a card has.
const statCardLines = len(cardText{})

func (c statCard) text(inner int) cardText {
	return cardText{
		{s: fit(c.label, inner), fg: cSubtle, bold: true},
		{s: fit(c.value(inner), inner), fg: c.fg, bold: true},
		{s: fit(c.sub(inner), inner), fg: cSubtle},
	}
}

// countText is "6 entries", or just "6" when that doesn't fit w.
func countText(n, w int) string {
	if s := fmt.Sprintf("%d %s", n, plural(n, "entry", "entries")); lipgloss.Width(s) <= w {
		return s
	}
	return fmt.Sprint(n)
}

// statCards are the four cards, from report.Report: the hours, what they
// earned, what's invoiced and not paid, and what isn't invoiced yet.
func (m ReportsModel) statCards() []statCard {
	rep := m.rep
	money := func(x float64) func(int) string { return func(w int) string { return fitMoney(x, w) } }
	return []statCard{
		{label: "HOURS", fg: cHighlight,
			value: func(w int) string { return fitHours(rep.Seconds, w) },
			sub:   func(w int) string { return countText(rep.Entries, w) }},
		{label: "EARNED", fg: cGreen, value: money(rep.Earned),
			sub: func(w int) string {
				if rep.Seconds == 0 {
					return "avg —"
				}
				if s := "avg " + fitRate(rep.AverageRate, w-4); lipgloss.Width(s) <= w {
					return s
				}
				return fitRate(rep.AverageRate, w)
			}},
		{label: "OUTSTANDING", fg: cAmber, value: money(rep.Outstanding),
			sub: func(w int) string {
				if s := "invoiced, not paid"; lipgloss.Width(s) <= w {
					return s
				}
				return "not paid yet"
			}},
		{label: "UNBILLED", fg: cText, value: money(rep.Unbilled),
			sub: func(w int) string { return countText(rep.UnbilledEntries, w) }},
	}
}

// renderCards draws the four cards across w, tui-card-gap apart: boxed when
// wide, and as their lines after a rule when compact.
func (m ReportsModel) renderCards(w int, boxed bool) []string {
	cards := m.statCards()
	cw := max(6, (w-(len(cards)-1)*theme.CardGap)/len(cards))
	side := lipgloss.Width(boxSide().s)
	pad := seg{s: strings.Repeat(" ", theme.CardPad)}
	gap := seg{s: strings.Repeat(" ", theme.CardGap)}
	rows := statCardLines
	inner := cw - side - theme.CardPad
	if boxed {
		rows += 2 // the top and bottom borders
		inner = cw - 2*(side+theme.CardPad)
	}
	out := make([]string, rows)
	for i, c := range cards {
		text := c.text(inner)
		lines := make([][]seg, 0, rows)
		if boxed {
			lines = append(lines, []seg{{s: "╭" + strings.Repeat("─", cw-2*side) + "╮", fg: cBorder}})
		}
		for _, t := range text {
			l := []seg{boxSide(), pad, t}
			if boxed {
				l = append(l, pad, boxSide())
			}
			lines = append(lines, l)
		}
		if boxed {
			lines = append(lines, []seg{{s: "╰" + strings.Repeat("─", cw-2*side) + "╯", fg: cBorder}})
		}
		for r, l := range lines {
			if i > 0 {
				out[r] += renderSegs(cBg, gap)
			}
			out[r] += renderSegs(cBg, l...)
		}
	}
	for i := range out {
		out[i] = padTo(out[i], w)
	}
	return out
}

// ── Hours bars ────────────────────────────────────────────────────────────────

// bar is one bar: a day, or a week, month or year of them when the range
// has more days than fit.
type bar struct {
	label string
	secs  int64
	today bool
}

// barGlyphs are the eighth blocks a bar's top row is drawn in.
var barGlyphs = []rune(" ▁▂▃▄▅▆▇█")

// hoursLabel is a bar's value: "—" for none, "2.5h" under ten hours, then
// whole hours.
func hoursLabel(secs int64) string {
	h := float64(secs) / 3600
	switch {
	case secs == 0:
		return "—"
	case h < 9.95:
		return fmt.Sprintf("%.1fh", h)
	}
	return fmt.Sprintf("%.0fh", h)
}

// chartBars groups the report's days into bars that fit w: one a day when
// they fit, else one a week, a month or a year. A range of years too long
// for even that keeps its latest. slot is each bar's width with its gap,
// and barW the bar's own.
func chartBars(days []report.Day, w int, today string) (bars []bar, slot, barW int) {
	if len(days) == 0 {
		return nil, 0, 0
	}
	dates := make([]time.Time, len(days))
	for i, d := range days {
		dates[i], _ = time.ParseInLocation("2006-01-02", d.Date, time.Local)
	}
	oneYear := dates[0].Year() == dates[len(dates)-1].Year()
	type level struct {
		key   func(time.Time) string
		label func(time.Time) string
	}
	dayLabel := func(t time.Time) string { return t.Format("Jan 2") }
	if len(days) <= 7 {
		dayLabel = func(t time.Time) string { return t.Format("Mon") }
	}
	monthLabel := func(t time.Time) string { return t.Format("Jan '06") }
	if oneYear {
		monthLabel = func(t time.Time) string { return t.Format("Jan") }
	}
	levels := []level{
		{func(t time.Time) string { return t.Format("2006-01-02") }, dayLabel},
		{func(t time.Time) string { return status.StartOfWeek(t).Format("2006-01-02") }, func(t time.Time) string { return t.Format("Jan 2") }},
		{func(t time.Time) string { return t.Format("2006-01") }, monthLabel},
		{func(t time.Time) string { return t.Format("2006") }, func(t time.Time) string { return t.Format("2006") }},
	}
	minSlot := 0
	for _, lv := range levels {
		bars = bars[:0]
		last := ""
		for i, d := range days {
			k := lv.key(dates[i])
			if k != last || len(bars) == 0 {
				bars = append(bars, bar{label: lv.label(dates[i])})
				last = k
			}
			b := &bars[len(bars)-1]
			b.secs += d.Seconds
			b.today = b.today || d.Date == today
		}
		minSlot = 0
		for _, b := range bars {
			minSlot = max(minSlot, lipgloss.Width(b.label), lipgloss.Width(hoursLabel(b.secs)))
		}
		minSlot++ // a gap after each
		if len(bars)*minSlot <= w {
			break
		}
	}
	if n := max(1, w/minSlot); len(bars) > n {
		bars = bars[len(bars)-n:]
	}
	slot = max(minSlot, min(theme.BarWidth+theme.BarGap, w/len(bars)))
	barW = max(1, min(theme.BarWidth, slot-1))
	return bars, slot, barW
}

// chartDays is the report's days for the bars. This week runs to today,
// as in "notch report"; its bars run on to Sunday, empty, as on the board,
// so the week always reads Mon to Sun.
func (m ReportsModel) chartDays() []report.Day {
	days := m.rep.Days
	if m.preset != reportsPresetWeek || len(days) == 0 {
		return days
	}
	last, err := time.ParseInLocation("2006-01-02", days[len(days)-1].Date, time.Local)
	if err != nil {
		return days
	}
	days = append([]report.Day(nil), days...)
	for d := last.AddDate(0, 0, 1); d.Weekday() != time.Monday; d = d.AddDate(0, 0, 1) {
		days = append(days, report.Day{Date: d.Format("2006-01-02")})
	}
	return days
}

// renderBars is the BY DAY chart, w wide: its title, the bars barRows
// tall in eighth blocks, then each bar's day and hours. Today's bar is in
// success and its day name in bold.
func (m ReportsModel) renderBars(w, barRows int, now time.Time) []string {
	title := renderSegs(cBg, seg{s: fit("BY DAY", w), fg: cSubtle, bold: true})
	indent := theme.Gutter
	bars, slot, barW := chartBars(m.chartDays(), w-indent, now.Format("2006-01-02"))
	if len(bars) == 0 {
		out := []string{title}
		for i := 0; i < barRows+2; i++ {
			out = append(out, blankLine(w))
		}
		out[barRows] = padTo(renderSegs(cBg, seg{s: strings.Repeat(" ", indent)}, seg{s: truncate("No time in this range.", w-indent), fg: cSubtle}), w)
		return out
	}
	var top int64
	for _, b := range bars {
		top = max(top, b.secs)
	}
	eighths := make([]int, len(bars))
	for i, b := range bars {
		if b.secs > 0 {
			eighths[i] = max(1, int(b.secs*int64(barRows*8)/top))
		}
	}
	lead := seg{s: strings.Repeat(" ", indent)}
	out := []string{title}
	for r := 0; r < barRows; r++ {
		segs := []seg{lead}
		base := (barRows - 1 - r) * 8
		for i, b := range bars {
			fill := min(8, max(0, eighths[i]-base))
			fg := cPrimary
			if b.today {
				fg = cGreen
			}
			segs = append(segs, seg{s: strings.Repeat(string(barGlyphs[fill]), barW), fg: fg}, seg{s: strings.Repeat(" ", slot-barW)})
		}
		out = append(out, padTo(renderSegs(cBg, segs...), w))
	}
	days, hours := []seg{lead}, []seg{lead}
	for _, b := range bars {
		d := seg{s: fit(b.label, slot), fg: cSubtle}
		if b.today {
			d = seg{s: d.s, fg: cText, bold: true}
		}
		days = append(days, d)
		hours = append(hours, seg{s: fit(hoursLabel(b.secs), slot), fg: cDim})
	}
	return append(out, padTo(renderSegs(cBg, days...), w), padTo(renderSegs(cBg, hours...), w))
}

// ── Table ─────────────────────────────────────────────────────────────────────

// reportNameW is the NAME column's width in a table w wide: what the cursor
// gutter and the fixed columns leave.
func reportNameW(w int) int {
	return max(4, w-theme.Gutter-theme.ReportColHours-2*theme.ReportColCount-theme.ReportColEarned-theme.ReportTrail)
}

// reportRowSegs lays out one row of the table after its lead: the name,
// then hours, invoiced, paid and earned, right-aligned.
func reportRowSegs(w int, name string, nameSeg seg, hours, inv, paid, earned seg) []seg {
	nameW := reportNameW(w)
	nameSeg.s = fit(truncate(name, nameW-1), nameW)
	hours.s = fitRight(hours.s, theme.ReportColHours)
	inv.s = fitRight(inv.s, theme.ReportColCount)
	paid.s = fitRight(paid.s, theme.ReportColCount)
	earned.s = fitRight(earned.s, theme.ReportColEarned)
	return []seg{nameSeg, hours, inv, paid, earned, {s: strings.Repeat(" ", theme.ReportTrail)}}
}

// earnedCell is the EARNED column's text: the amount fitted to the column
// with a gap before it, or "—" for none.
func earnedCell(x float64) string {
	if x == 0 {
		return "—"
	}
	return fitMoney(x, theme.ReportColEarned-1)
}

// amountOrDash is x in full, or "—" for none.
func amountOrDash(x float64) string {
	if x == 0 {
		return "—"
	}
	return formatMoney(x)
}

// hoursCell is the HOURS column's text, fitted with a gap before it.
func hoursCell(secs int64) string { return fitHours(secs, theme.ReportColHours-1) }

// tableHead is the table's lines above its rows: the title, the column
// titles and a rule, with ▲ and ▼ when rows are hidden.
func (m ReportsModel) tableHead(w int, above, below bool) []string {
	head := func(s string) seg { return seg{s: s, fg: cSubtle, bold: true} }
	lead := seg{s: strings.Repeat(" ", theme.Gutter)}
	return []string{
		renderSegs(cBg, seg{s: fit("BY CLIENT AND PROJECT", w), fg: cSubtle, bold: true}),
		spread(w, cBg, append([]seg{lead}, reportRowSegs(w, "NAME", head(""), head("HOURS"), head("INVOICED"), head("PAID"), head("EARNED"))...), nil),
		rule(w, above, below),
	}
}

// tableFoot is the table's lines under its rows: a rule and the total.
func (m ReportsModel) tableFoot(w int) []string {
	rep := m.rep
	total := reportRowSegs(w, "Total", seg{bold: true},
		seg{s: hoursCell(rep.Seconds), bold: true},
		seg{s: fmt.Sprintf("%d/%d", rep.Invoiced, rep.Entries), fg: cAccent, bold: true},
		seg{s: fmt.Sprintf("%d/%d", rep.Paid, rep.Entries), fg: cGreen, bold: true},
		seg{s: earnedCell(rep.Earned), bold: true})
	return []string{rule(w, false, false), spread(w, cBg, append([]seg{{s: strings.Repeat(" ", theme.Gutter)}}, total...), nil)}
}

// tableFixed is how many of the table's lines aren't rows.
func (m ReportsModel) tableFixed() int {
	return len(m.tableHead(1, false, false)) + len(m.tableFoot(1))
}

// renderTable is the BY CLIENT AND PROJECT table, w wide: its title, the
// column titles, the window of client and project rows, and the total.
func (m ReportsModel) renderTable(w int) []string {
	lead := seg{s: strings.Repeat(" ", theme.Gutter)}
	budget := m.rowsBudget()
	start := m.offset
	end := min(len(m.lines), start+budget)
	out := m.tableHead(w, start > 0, end < len(m.lines))
	if len(m.lines) == 0 {
		out = append(out, renderSegs(cBg, lead, seg{s: fit(truncate("No finished time in this range.", w-theme.Gutter), w-theme.Gutter), fg: cSubtle}))
	}
	for i := start; i < end; i++ {
		out = append(out, m.renderLine(m.lines[i], i == m.cursor, w))
	}
	if len(m.lines) > budget {
		for n := end - start; n < budget; n++ {
			out = append(out, blankLine(w))
		}
	}
	return append(out, m.tableFoot(w)...)
}

// renderLine draws a client row (bold) or a project row (indented, dim).
// The selected one sits on bg_alt with the ▌ cursor before it.
func (m ReportsModel) renderLine(l reportLine, sel bool, w int) string {
	bg := cBg
	lead := seg{s: strings.Repeat(" ", theme.Gutter)}
	if sel {
		bg = cBgAlt
		lead = seg{s: theme.GlyphCursor + strings.Repeat(" ", theme.Gutter-lipgloss.Width(theme.GlyphCursor)), fg: cPrimary}
	}
	name := l.name
	nameSeg, numFg, bold := seg{bold: true}, cText, true
	if !l.client {
		name = strings.Repeat(" ", theme.ReportIndent) + name
		nameSeg, numFg, bold = seg{fg: cDim, bold: sel}, cDim, false
	}
	segs := reportRowSegs(w, name, nameSeg,
		seg{s: hoursCell(l.Seconds), fg: numFg, bold: bold},
		seg{s: fmt.Sprintf("%d/%d", l.Invoiced, l.Entries), fg: cAccent},
		seg{s: fmt.Sprintf("%d/%d", l.Paid, l.Entries), fg: cGreen},
		seg{s: earnedCell(l.Earned), fg: numFg, bold: bold})
	return spread(w, bg, append([]seg{lead}, segs...), nil)
}

// ── Custom range modal ────────────────────────────────────────────────────────

func (m ReportsModel) viewCustom(w, h int) []string {
	sw := stripWidth(modalInner(theme.ModalWidth, w))
	field := func(label string, idx int, in, hint string) modalField {
		return modalField{
			label:   label,
			focused: m.focusIdx == idx,
			mark:    m.focusIdx == idx,
			strip:   true,
			value:   in,
			err:     m.errs[idx],
			hint:    hint,
		}
	}
	return formModal{
		title: "Custom range",
		fields: []modalField{
			field("From", customFieldFrom, stripInput(m.fromInput, sw), "First day, YYYY-MM-DD; blank for no start"),
			field("To", customFieldTo, stripInput(m.toInput, sw), "Last day; blank for no end"),
		},
		left: []modalButton{
			{label: "Apply", kind: buttonPrimary, focused: m.focusIdx == customFieldApply},
			{label: "Cancel", kind: buttonSecondary, focused: m.focusIdx == customFieldCancel},
		},
		hint: "tab next · esc close",
	}.render(w, h)
}

// ── Entries behind a row ──────────────────────────────────────────────────────

// entryCols returns the entries table's column widths, for both its drawing
// and its scrolling: each fixed column is its widest usual value plus the
// cells' padding, and TASK takes what's left. A longer value is fitted
// (see fitHours and fitMoney), never cut mid-number.
func (m ReportsModel) entryCols() (date, task, dur, earned, stat int) {
	pad := StyleTableRow.GetHorizontalFrameSize()
	date = lipgloss.Width("Sep 30, 2026") + pad
	dur = lipgloss.Width(model.FormatDuration(99*time.Hour+59*time.Minute+59*time.Second)) + pad
	earned = lipgloss.Width(formatMoney(9999.99)) + pad
	stat = lipgloss.Width(theme.GlyphInvoiced+" invoiced") + pad
	task = max(1, usableWidth(m.width)-(theme.Gutter+date+dur+earned+stat))
	return date, task, dur, earned, stat
}

// entryEarned is an entry's earnings fitted to w, or "—" with no rate.
func entryEarned(e *model.Entry, now time.Time, w int) string {
	if x, ok := earned(e, now); ok {
		return fitMoney(x, w)
	}
	return "—"
}

// renderEntryDetail shows the selected entry's start and end, notes and
// status, like the Timers tab's detail.
func (m ReportsModel) renderEntryDetail(e *model.Entry) string {
	started := e.StartTime.Local().Format("Jan 2, 2006  3:04 PM")
	dateLine := StyleMuted.Render("Started  ") + StyleTableRow.Render(started)
	if e.EndTime != nil {
		dateLine += StyleMuted.Render("  –  ") + StyleTableRow.Render(e.EndTime.Local().Format("3:04 PM"))
	}
	notesLine := StyleMuted.Render(noteDetailLabel) + formatNoteDetail(e.Notes, usableWidth(m.width))
	statusLine := StyleMuted.Render("Status   ") + invoiceLabel(e)
	return strings.Join([]string{dateLine, notesLine, statusLine}, "\n")
}

// entriesRowsBudget is how many entry rows fit: the header, a blank, the
// column titles, the rule and a blank before the detail, then the detail.
func (m ReportsModel) entriesRowsBudget() int {
	detailLines := 1
	if m.selectedEntry() != nil {
		detailLines = entryDetailLines
	}
	return max(1, m.height-2-5-detailLines)
}

// clampEntriesOffset keeps entriesCursor's row in the visible window.
func (m *ReportsModel) clampEntriesOffset() {
	n := len(m.selectedEntries())
	budget := m.entriesRowsBudget()
	if n <= budget {
		m.entriesOffset = 0
		return
	}
	if m.entriesCursor < m.entriesOffset {
		m.entriesOffset = m.entriesCursor
	}
	if m.entriesCursor >= m.entriesOffset+budget {
		m.entriesOffset = m.entriesCursor - budget + 1
	}
	m.entriesOffset = max(0, min(m.entriesOffset, n-budget))
}

// renderEntriesView is the entries behind the selected row, newest first,
// with the selected entry's details under them.
func (m ReportsModel) renderEntriesView() string {
	l := m.openLine()
	if l == nil {
		return m.renderReport()
	}
	title := l.name
	if !l.client {
		title = l.clientName + " › " + l.name
	}
	header := StyleTitle.Render(title) +
		StyleMuted.Render("  ·  ") +
		StyleMuted.Render(model.FormatDuration(time.Duration(l.Seconds)*time.Second)+"  ·  "+amountOrDash(l.Earned)+"  ·  "+rangeLabel(m.rng))
	entries := m.selectedEntries()
	if len(entries) == 0 {
		return header + "\n\n" + StyleMuted.Render("No entries for this period.")
	}

	colDate, colTask, colDur, colEarned, colStatus := m.entryCols()
	totalW := usableWidth(m.width)
	hdr := RowPrefix(false) +
		StyleTableHeader.Width(colDate).Render("Date") +
		StyleTableHeader.Width(colTask).Render("Task") +
		StyleTableHeader.Width(colDur).Align(lipgloss.Right).Render("Duration") +
		StyleTableHeader.Width(colEarned).Align(lipgloss.Right).Render("Earned") +
		StyleTableHeader.Width(colStatus).Render("Status")

	m.clampEntriesOffset()
	start := m.entriesOffset
	end := min(len(entries), start+m.entriesRowsBudget())
	rows := []string{hdr, rule(totalW, start > 0, end < len(entries))}
	now := m.clock()
	pad := StyleTableRow.GetHorizontalFrameSize()
	for i := start; i < end; i++ {
		e := entries[i]
		sel := i == m.entriesCursor
		base, rowBg := StyleTableRow, cBg
		if sel {
			base, rowBg = StyleTableRowSel, cBgAlt
		}
		statText, statFg := entryStatus(e)
		rows = append(rows, RowPrefix(sel)+
			base.Width(colDate).Render(e.StartTime.Local().Format("Jan 2, 2006"))+
			base.Width(colTask).Render(truncate(e.Task, colTask-3))+
			base.Width(colDur).Align(lipgloss.Right).Render(fitHours(int64(durationAt(e, now)/time.Second), colDur-pad))+
			base.Width(colEarned).Align(lipgloss.Right).Render(entryEarned(e, now, colEarned-pad))+
			lipgloss.NewStyle().Foreground(statFg).Background(rowBg).Padding(0, 1).Width(colStatus).Render(statText))
	}
	detail := ""
	if e := m.selectedEntry(); e != nil {
		detail = m.renderEntryDetail(e)
	}
	return header + "\n\n" + strings.Join(rows, "\n") + "\n\n" + detail
}
