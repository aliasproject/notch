package views

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// ── Modes ─────────────────────────────────────────────────────────────────────

type timersMode int

const (
	timersModeList timersMode = iota
	timersModeNew
	timersModeEdit
	timersModeConfirmDelete
	timersModeFilter
)

// ── Key bindings ──────────────────────────────────────────────────────────────

type timersKeyMap struct {
	Up        key.Binding
	Down      key.Binding
	New       key.Binding
	Edit      key.Binding
	Delete    key.Binding
	Toggle    key.Binding
	Invoice   key.Binding
	Paid      key.Binding
	Today     key.Binding
	Yesterday key.Binding
	Week      key.Binding
	Month     key.Binding
	All       key.Binding
	Resume    key.Binding
	Details   key.Binding
	Filter    key.Binding
	Confirm   key.Binding
	Cancel    key.Binding
}

var timersKeys = timersKeyMap{
	Up:        key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:      key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	New:       key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new")),
	Edit:      key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit")),
	Delete:    key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete")),
	Toggle:    key.NewBinding(key.WithKeys(" "), key.WithHelp("space", "start/stop")),
	Invoice:   key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "toggle invoice")),
	Paid:      key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "toggle paid")),
	Today:     key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "today")),
	Yesterday: key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "yesterday")),
	Week:      key.NewBinding(key.WithKeys("w"), key.WithHelp("w", "this week")),
	Month:     key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "this month")),
	All:       key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "all time")),
	Resume:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "resume")),
	Details:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "details")),
	Filter:    key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "custom range")),
	Confirm:   key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "confirm")),
	Cancel:    key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
}

// ── Model ─────────────────────────────────────────────────────────────────────

type TimersModel struct {
	db       *db.DB
	clock    Clock
	width    int
	height   int
	mode     timersMode
	entries  []*model.Entry // all entries, as loaded from the DB
	loaded   bool           // a load has succeeded (see firstRun)
	filtered []*model.Entry // entries within [dateFrom, dateTo]; see recomputeFiltered
	cursor   int            // index into filtered
	offset   int            // index into buildLines() output; see clampOffset
	form     timerForm
	err      string

	// The delete confirm: the entry it deletes, whether it came from the
	// Edit entry form (Keep it goes back there), and whether Delete has
	// the focus (Keep it has it at first, so a stray enter keeps).
	deleteID       int64
	deleteFromForm bool
	deleteFocused  bool

	// Date-range filter. Both are "YYYY-MM-DD" local calendar dates; "" means
	// unbounded on that side (dateFrom == dateTo == "" is "all time").
	dateFrom string
	dateTo   string
	// preset names which quick-filter produced the current dateFrom/dateTo, so
	// the header can say "This Week" or "All time" outright instead of
	// deriving a label from date math — which, whenever the data itself only
	// spans a single day (e.g. a fresh install with only today's entries),
	// would show the same "Today" for every preset and make it look like
	// switching filters did nothing.
	preset timersPreset

	fromInput textinput.Model
	toInput   textinput.Model
	filterIdx int

	// detailOpen shows the selected entry's detail pane over the list in
	// the compact layout (enter opens it, enter or esc closes it). The wide
	// layout always shows the pane.
	detailOpen bool
}

// timerStartedMsg is the entry list after this view started a timer, with
// the new entry's ID, so that list (and no other) selects it. Carrying the
// ID in the message, not in model state, means a failed start leaves
// nothing behind, and a reload landing before the new entry exists can't
// use the selection up.
type timerStartedMsg struct {
	entries []*model.Entry
	id      int64
}

// CloseDetail closes the compact layout's detail pane; the app calls it on
// a tab switch, so coming back shows the list.
func (m TimersModel) CloseDetail() TimersModel {
	m.detailOpen = false
	return m
}

type timersPreset int

const (
	timersPresetToday timersPreset = iota
	timersPresetYesterday
	timersPresetWeek
	timersPresetMonth
	timersPresetAll
	timersPresetCustom
)

func NewTimers(database *db.DB) TimersModel {
	return NewTimersAt(database, nil)
}

// NewTimersAt is NewTimers reading the time from clock (nil: clock.Now).
func NewTimersAt(database *db.DB, clock Clock) TimersModel {
	today := clock.Now().Local().Format("2006-01-02")

	// dateFilterInputWidth, not renderDateFilterBar's box width directly —
	// see its doc comment in common.go for why they're 1 apart.
	from := makeTextInput("YYYY-MM-DD", 10, dateFilterInputWidth)
	from.SetValue(today)
	to := makeTextInput("YYYY-MM-DD", 10, dateFilterInputWidth)
	to.SetValue(today)

	m := TimersModel{
		db:        database,
		clock:     clock,
		dateFrom:  today,
		dateTo:    today,
		preset:    timersPresetToday,
		fromInput: from,
		toInput:   to,
	}
	return m
}

func (m *TimersModel) SetSize(w, h int) {
	m.width = w
	m.height = h
	// The wide layout always shows the pane, so an overlay opened while
	// compact closes rather than coming back after a later narrowing.
	if m.wide() {
		m.detailOpen = false
	}
}

// Selected is the entry under the cursor, or nil: for tests that drive
// the app by keys from outside this package.
func (m TimersModel) Selected() *model.Entry { return m.selectedEntry() }

// selectedEntry returns the entry under the cursor, or nil if filtered is
// empty or the cursor is (transiently) out of bounds.
func (m TimersModel) selectedEntry() *model.Entry {
	if m.cursor < 0 || m.cursor >= len(m.filtered) {
		return nil
	}
	return m.filtered[m.cursor]
}

// recomputeFiltered rebuilds `filtered` from `entries` using the current
// [dateFrom, dateTo] range (both "YYYY-MM-DD" local dates; "" = unbounded on
// that side), and clamps the cursor to stay in range. Entries are compared by
// their LOCAL start date (not UTC — a timer started late at night is still
// "today" to the user even if start_time's UTC date has already rolled over).
// entries is already sorted DESC by start_time (from the DB query), and
// filtering preserves that order.
func (m *TimersModel) recomputeFiltered() {
	m.filtered = m.filtered[:0]
	for _, e := range m.entries {
		d := e.StartTime.Local().Format("2006-01-02")
		if m.dateFrom != "" && d < m.dateFrom {
			continue
		}
		if m.dateTo != "" && d > m.dateTo {
			continue
		}
		m.filtered = append(m.filtered, e)
	}
	if m.cursor >= len(m.filtered) {
		m.cursor = len(m.filtered) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

// ── Day grouping ──────────────────────────────────────────────────────────────
//
// The list is rendered as a sequence of "lines": a day-header line (just the
// day label and its subtotal — see renderDayHeaderLine) followed by that day's entry rows.
// Since `filtered` is sorted DESC by start time, a day's entries are always
// contiguous, so this needs only a single pass. Each day header carries the
// day's subtotal, and the footer the range's total (see renderDayHeaderLine
// and renderListFoot in timers_view.go).

type timersLineKind int

const (
	timersLineHeader timersLineKind = iota
	timersLineEntry
)

type timersLine struct {
	kind     timersLineKind
	entryIdx int       // valid when kind == timersLineEntry: index into m.filtered
	day      time.Time // valid when kind == timersLineHeader
}

func (m TimersModel) buildLines() []timersLine {
	var lines []timersLine
	var curDay string
	for i, e := range m.filtered {
		day := e.StartTime.Local().Format("2006-01-02")
		if i == 0 || day != curDay {
			lines = append(lines, timersLine{kind: timersLineHeader, day: e.StartTime.Local()})
			curDay = day
		}
		lines = append(lines, timersLine{kind: timersLineEntry, entryIdx: i})
	}
	return lines
}

// friendlyDayAt formats a local calendar day as "Today", "Yesterday" or
// "Mon Jan 2" relative to now, as the Timers list's day headers show it.
func friendlyDayAt(t, now time.Time) string {
	now = now.Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	switch {
	case day.Equal(today):
		return "Today"
	case day.Equal(today.AddDate(0, 0, -1)):
		return "Yesterday"
	default:
		return t.Format("Mon Jan 2")
	}
}

// parseLocalDate parses a "YYYY-MM-DD" string in the local zone; ok is false
// for an empty or unparseable string.
func parseLocalDate(s string) (t time.Time, ok bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	return t, err == nil
}

// rowsBudget returns how many render lines (day headers + entry rows,
// including a synthesized sticky day header when one is needed — see
// viewList) fit between the header and the detail pane given the current
// view height. It's a cap on the total windowed items, not a per-entry
// count: when a sticky header is synthesized, it takes one of these slots
// rather than being added on top, so the table's total rendered height
// stays constant whether or not the window happens to start mid-day.
func (m TimersModel) rowsBudget() int {
	// At least two: a sticky day header plus the cursor's row.
	return max(2, m.innerHeight()-m.fixedRows())
}

// windowEnd returns the end index (exclusive) into lines for the window
// starting at offset with the given budget. When offset doesn't already
// land on a day header, viewList synthesizes a sticky copy of it (see the
// "Sticky day header" comment there), which consumes one of the budgeted
// slots — so the window holds one fewer real line in that case. Shared by
// clampOffset (to know whether the cursor's line will actually be visible)
// and viewList (to slice the same window it describes), so the two can't
// drift apart the way rowsBudget's old fixed reservation did.
func windowEnd(lines []timersLine, offset, budget int) int {
	entryBudget := budget
	if offset >= 0 && offset < len(lines) && lines[offset].kind != timersLineHeader {
		entryBudget--
	}
	if entryBudget < 0 {
		entryBudget = 0
	}
	end := offset + entryBudget
	if end > len(lines) {
		end = len(lines)
	}
	return end
}

// clampOffset keeps the cursor's line inside the visible window, scrolling
// only when it reaches the edge of the window. Unlike the entry-index-based
// version this replaces, offset/budget are measured in *render lines*
// (day headers count as lines too), since the number of lines no longer
// equals len(filtered).
func (m *TimersModel) clampOffset() {
	lines := m.buildLines()
	budget := m.rowsBudget()
	n := len(lines)
	if n == 0 {
		m.offset = 0
		return
	}
	if n <= budget {
		m.offset = 0
		return
	}
	cursorLine := 0
	for i, l := range lines {
		if l.kind == timersLineEntry && l.entryIdx == m.cursor {
			cursorLine = i
			break
		}
	}
	if cursorLine < m.offset {
		m.offset = cursorLine
	}
	if m.offset > n-budget {
		m.offset = n - budget
	}
	// Scrolling down: keep the cursor within the window that will actually
	// render, which may hold one fewer line than budget when a sticky day
	// header is synthesized at this offset (see windowEnd).
	for cursorLine >= windowEnd(lines, m.offset, budget) {
		m.offset++
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m TimersModel) IsBusy() bool {
	return m.mode != timersModeList
}

// Help returns the contextual hotkey string for the view's current mode, for
// display in the app-level hotkey bar (see app.go renderBottomBar).
func (m TimersModel) Help() []Hotkey {
	switch m.mode {
	case timersModeNew:
		return m.form.help(saveAndStart)
	case timersModeEdit:
		return m.form.help("Save")
	case timersModeConfirmDelete:
		return []Hotkey{{"y", "delete"}, {"esc", "keep"}}
	case timersModeFilter:
		return []Hotkey{{"tab", "switch"}, {"enter", "apply"}, {"esc", "cancel"}}
	default:
		if m.firstRun() {
			return []Hotkey{{"n", "new timer"}}
		}
		if !m.wide() {
			return []Hotkey{
				{"n", "new"},
				{"space", "start/stop"},
				{"e", "edit"},
				{"enter", "details"},
			}
		}
		return []Hotkey{
			{"n", "new"},
			{"space", "start/stop"},
			{"e", "edit"},
			{"i", "invoiced"},
			{"p", "paid"},
			{"d", "delete"},
		}
	}
}

func (m TimersModel) Init() tea.Cmd {
	return loadTimerEntriesCmd(m.db)
}

// ── Update ────────────────────────────────────────────────────────────────────

func (m TimersModel) Update(msg tea.Msg) (TimersModel, tea.Cmd) {
	switch msg := msg.(type) {

	case timerEntriesMsg:
		// Keep the cursor on the same entry, by ID, when the list reloads
		// (a tick, another process's change, or this view's own action).
		var keepID int64
		if e := m.selectedEntry(); e != nil {
			keepID = e.ID
		}
		m = m.setEntries(msg, keepID)
		m.loaded = true
		// The entry a confirm or Edit entry is about may be gone (another
		// process deleted it): close them rather than show nothing.
		gone := (m.mode == timersModeConfirmDelete && m.entryByID(m.deleteID) == nil) ||
			(m.mode == timersModeEdit && m.entryByID(m.form.entryID) == nil)
		if gone {
			m.mode = timersModeList
			return m, ErrCmd(errEntryGone)
		}
		return m, nil

	case timerStartedMsg:
		// After r or space starts a timer, select the new entry.
		m.loaded = true
		return m.setEntries(msg.entries, msg.id), nil

	case openFormMsg:
		if msg.entryID != 0 && m.entryByID(msg.entryID) == nil {
			return m, ErrCmd(errEntryGone)
		}
		m = m.handleOpenForm(msg)
		return m, nil

	case tea.KeyMsg:
		switch m.mode {
		case timersModeList:
			return m.updateList(msg)
		case timersModeNew, timersModeEdit:
			return m.updateForm(msg)
		case timersModeConfirmDelete:
			return m.updateConfirm(msg)
		case timersModeFilter:
			return m.updateFilter(msg)
		}
	}
	return m, nil
}

// ── List update ───────────────────────────────────────────────────────────────

func (m TimersModel) updateList(msg tea.KeyMsg) (TimersModel, tea.Cmd) {
	switch {
	case key.Matches(msg, timersKeys.Up):
		if m.cursor > 0 {
			m.cursor--
			m.clampOffset()
		}

	case key.Matches(msg, timersKeys.Down):
		if m.cursor < len(m.filtered)-1 {
			m.cursor++
			m.clampOffset()
		}

	case key.Matches(msg, timersKeys.New):
		m.detailOpen = false
		return m, m.openFormCmd(0)

	case key.Matches(msg, timersKeys.Edit):
		if e := m.selectedEntry(); e != nil {
			m.detailOpen = false
			return m, m.openFormCmd(e.ID)
		}

	case key.Matches(msg, timersKeys.Delete):
		if e := m.selectedEntry(); e != nil {
			m.mode = timersModeConfirmDelete
			m.deleteID, m.deleteFromForm, m.deleteFocused = e.ID, false, false
		}

	case key.Matches(msg, timersKeys.Toggle):
		if entry := m.selectedEntry(); entry != nil {
			if entry.IsRunning() {
				return m, m.stopCmd(entry.ID)
			}
			return m, m.startCmd(entry.ProjectID, entry.Task)
		}

	case key.Matches(msg, timersKeys.Invoice):
		if entry := m.selectedEntry(); entry != nil {
			if entry.IsRunning() {
				return m, ErrCmd("Stop the timer before invoicing")
			}
			return m, m.toggleInvoiceCmd(entry)
		}

	case key.Matches(msg, timersKeys.Paid):
		if entry := m.selectedEntry(); entry != nil {
			if !entry.Invoiced {
				return m, ErrCmd("Mark as invoiced first (press i)")
			}
			return m, m.togglePaidCmd(entry)
		}

	case key.Matches(msg, timersKeys.Today):
		today := m.clock.Now().Local().Format("2006-01-02")
		m.setRange(timersPresetToday, today, today)

	case key.Matches(msg, timersKeys.Yesterday):
		yesterday := m.clock.Now().Local().AddDate(0, 0, -1).Format("2006-01-02")
		m.setRange(timersPresetYesterday, yesterday, yesterday)

	case key.Matches(msg, timersKeys.Week):
		now := m.clock.Now().Local()
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		monday := now.AddDate(0, 0, -(weekday - 1))
		m.setRange(timersPresetWeek, monday.Format("2006-01-02"), now.Format("2006-01-02"))

	case key.Matches(msg, timersKeys.Month):
		now := m.clock.Now().Local()
		m.setRange(timersPresetMonth, now.Format("2006-01")+"-01", now.Format("2006-01-02"))

	case key.Matches(msg, timersKeys.Resume):
		if entry := m.selectedEntry(); entry != nil && !entry.IsRunning() {
			return m, m.startCmd(entry.ProjectID, entry.Task)
		}

	case key.Matches(msg, timersKeys.Details):
		// The wide layout always shows the pane, so enter only opens it
		// over the compact one.
		m.detailOpen = !m.wide() && !m.detailOpen && m.selectedEntry() != nil

	case key.Matches(msg, timersKeys.Cancel):
		m.detailOpen = false

	case key.Matches(msg, timersKeys.All):
		m.setRange(timersPresetAll, "", "")

	case key.Matches(msg, timersKeys.Filter):
		m.mode = timersModeFilter
		m.filterIdx = 0
		m.fromInput.Focus()
		m.toInput.Blur()
		return m, textinput.Blink
	}
	return m, nil
}

// setEntries replaces the entry list and puts the cursor on the entry with
// ID id when the range shows it (otherwise where recomputeFiltered clamps
// it).
func (m TimersModel) setEntries(entries []*model.Entry, id int64) TimersModel {
	m.entries = entries
	m.recomputeFiltered()
	for i, e := range m.filtered {
		if e.ID == id {
			m.cursor = i
			break
		}
	}
	m.clampOffset()
	return m
}

// setRange shows the entries from from to to ("YYYY-MM-DD", "" for no
// bound), with the list scrolled back to its first entry.
func (m *TimersModel) setRange(p timersPreset, from, to string) {
	m.preset = p
	m.dateFrom, m.dateTo = from, to
	m.fromInput.SetValue(from)
	m.toInput.SetValue(to)
	m.cursor, m.offset = 0, 0
	m.detailOpen = false // it would reopen on the new range's first entry
	m.recomputeFiltered()
}

// openFormCmd loads clients+projects then opens the form.
func (m TimersModel) openFormCmd(entryID int64) tea.Cmd {
	return func() tea.Msg {
		clients, err := m.db.ListClients()
		if err != nil {
			return ErrMsg(err.Error())
		}
		projects, err := m.db.ListProjects(0)
		if err != nil {
			return ErrMsg(err.Error())
		}
		return openFormMsg{entryID: entryID, clients: clients, projects: projects}
	}
}

type openFormMsg struct {
	entryID  int64
	clients  []*model.Client
	projects []*model.Project
}

// ── Form update ───────────────────────────────────────────────────────────────

func (m TimersModel) updateForm(msg tea.KeyMsg) (TimersModel, tea.Cmd) {
	action, cmd := updateTimerFormFields(&m.form, msg)
	switch action {
	case formCancel:
		m.mode = timersModeList
		m.err = ""
		return m, nil
	case formSubmit:
		return m.submitForm(m.clock.Now())
	case formDelete:
		m.mode = timersModeConfirmDelete
		m.deleteID, m.deleteFromForm, m.deleteFocused = m.form.entryID, true, false
		return m, nil
	}
	return m, cmd
}

// ── Confirm delete ────────────────────────────────────────────────────────────

// updateConfirm handles the delete confirm: y deletes and esc keeps,
// whichever button has the focus; tab and the arrows move it, and enter or
// space presses it. Keep it has the focus first, so a reflexive enter
// keeps the entry.
func (m TimersModel) updateConfirm(msg tea.KeyMsg) (TimersModel, tea.Cmd) {
	del := false
	switch {
	case msg.String() == "y", msg.String() == "Y":
		del = true
	case key.Matches(msg, timersKeys.Cancel), msg.String() == "n", msg.String() == "N":
		// esc and n keep it, in every tab's confirm.
	case msg.Type == tea.KeyTab, msg.Type == tea.KeyShiftTab, msg.Type == tea.KeyLeft, msg.Type == tea.KeyRight:
		m.deleteFocused = !m.deleteFocused
		return m, nil
	case msg.Type == tea.KeyEnter, msg.String() == " ":
		del = m.deleteFocused
	default:
		return m, nil
	}
	if !del {
		// Keep it: back to wherever the confirm came from.
		m.mode = timersModeList
		if m.deleteFromForm {
			m.mode = timersModeEdit
		}
		return m, nil
	}
	m.mode = timersModeList
	m.detailOpen = false
	return m, m.deleteCmd(m.deleteID)
}

// ── Filter update ─────────────────────────────────────────────────────────────

func (m TimersModel) updateFilter(msg tea.KeyMsg) (TimersModel, tea.Cmd) {
	switch {
	case key.Matches(msg, timersKeys.Cancel):
		m.mode = timersModeList
		m.fromInput.Blur()
		m.toInput.Blur()
		return m, nil

	case key.Matches(msg, timersKeys.Confirm):
		m.mode = timersModeList
		m.fromInput.Blur()
		m.toInput.Blur()
		m.setRange(timersPresetCustom, strings.TrimSpace(m.fromInput.Value()), strings.TrimSpace(m.toInput.Value()))
		return m, nil

	case msg.Type == tea.KeyTab, msg.Type == tea.KeyShiftTab:
		m.fromInput.Blur()
		m.toInput.Blur()
		if msg.Type == tea.KeyTab {
			m.filterIdx = (m.filterIdx + 1) % 2
		} else {
			m.filterIdx = (m.filterIdx - 1 + 2) % 2
		}
		if m.filterIdx == 0 {
			m.fromInput.Focus()
		} else {
			m.toInput.Focus()
		}
		return m, textinput.Blink
	}

	var cmd tea.Cmd
	if m.filterIdx == 0 {
		m.fromInput, cmd = m.fromInput.Update(msg)
	} else {
		m.toInput, cmd = m.toInput.Update(msg)
	}
	return m, cmd
}

// ── Commands ──────────────────────────────────────────────────────────────────

func (m TimersModel) stopCmd(id int64) tea.Cmd {
	return func() tea.Msg {
		if err := m.db.StopEntry(id); err != nil {
			return ErrMsg(err.Error())
		}
		return tea.BatchMsg{
			func() tea.Msg { return RunningChangedMsg{} },
			loadTimerEntriesCmd(m.db),
			func() tea.Msg { return StatusMsg("Timer stopped") },
		}
	}
}

func (m TimersModel) startCmd(projectID int64, task string) tea.Cmd {
	return func() tea.Msg {
		// AddEntry stops the running timer and starts this one in one write.
		e, err := m.db.AddEntry(projectID, task, "", m.clock.Now(), nil)
		if err != nil {
			return ErrMsg(err.Error())
		}
		return tea.BatchMsg{
			func() tea.Msg { return RunningChangedMsg{} },
			loadStartedCmd(m.db, e.ID),
			func() tea.Msg { return StatusMsg("Timer started") },
		}
	}
}

func (m TimersModel) deleteCmd(id int64) tea.Cmd {
	return func() tea.Msg {
		if err := m.db.DeleteEntry(id); err != nil {
			return ErrMsg(err.Error())
		}
		return tea.BatchMsg{
			func() tea.Msg { return RunningChangedMsg{} },
			loadTimerEntriesCmd(m.db),
			func() tea.Msg { return StatusMsg("Entry deleted") },
		}
	}
}

func (m TimersModel) toggleInvoiceCmd(e *model.Entry) tea.Cmd {
	return func() tea.Msg {
		newInvoiced := !e.Invoiced
		if !newInvoiced && e.Paid {
			// An entry can't be paid without being invoiced, so un-invoicing
			// a paid entry must also clear Paid — straight back to Pending
			// in one press, rather than leaving a hidden Paid=true,
			// Invoiced=false state that the UI would still badge as PAID.
			// Clear Paid first: SetEntryPaid only takes effect while
			// invoiced=1 still holds.
			if err := m.db.SetEntryPaid(e.ID, false); err != nil {
				return ErrMsg(err.Error())
			}
		}
		if err := m.db.SetEntryInvoiced(e.ID, newInvoiced); err != nil {
			return ErrMsg(err.Error())
		}
		return tea.BatchMsg{
			loadTimerEntriesCmd(m.db),
			func() tea.Msg { return StatusMsg("Invoice status updated") },
		}
	}
}

func (m TimersModel) togglePaidCmd(e *model.Entry) tea.Cmd {
	return func() tea.Msg {
		if err := m.db.SetEntryPaid(e.ID, !e.Paid); err != nil {
			return ErrMsg(err.Error())
		}
		return tea.BatchMsg{
			loadTimerEntriesCmd(m.db),
			func() tea.Msg { return StatusMsg("Payment status updated") },
		}
	}
}

// saveAndStart is the New timer form's save button.
const saveAndStart = "Save & start"

// submitForm saves the form at now. A new timer is written here, not in a
// command, so a start the running timer comes after can go back to the
// form as an error on Start: AddEntry stops the running timer and starts
// this one in one write, and with an End it records a finished entry and
// leaves the running timer alone, as `notch start --start --end` does.
func (m TimersModel) submitForm(now time.Time) (TimersModel, tea.Cmd) {
	v, errs := validateTimerForm(m.form, now)
	if len(errs) > 0 {
		m.form.errs = errs
		return m, nil
	}
	m.form.errs = nil

	if m.form.entryID != 0 {
		closeForm, cmd := m.form.submitEdit(m.db, v,
			loadTimerEntriesCmd(m.db),
			loadClientsCmd(m.db, m.clock),
		)
		if closeForm {
			m.mode = timersModeList
			m.err = ""
		}
		return m, cmd
	}

	// Checked before the client or project is created, as the CLI does;
	// AddEntry checks again in its own write.
	if v.end == nil {
		running, err := m.db.GetRunningEntry()
		if err != nil {
			return m, ErrCmd(err.Error())
		}
		if running != nil && running.StartTime.After(v.start) {
			m.form.errs = fieldErrors{fieldStart: errRunningLater}
			return m, nil
		}
	}
	projectID, err := m.db.ResolveOrCreateProject(v.clientID, v.clientName, v.projectID, v.projectName)
	if err == nil && projectID <= 0 {
		projectID, err = m.db.EnsureUncategorizedProject()
	}
	if err != nil {
		return m, ErrCmd(err.Error())
	}
	e, err := m.db.AddEntry(projectID, v.task, v.notes, v.start, v.end)
	if errors.Is(err, db.ErrRunningStartedLater) {
		m.form.errs = fieldErrors{fieldStart: errRunningLater}
		return m, nil
	}
	if err != nil {
		return m, ErrCmd(err.Error())
	}

	m.mode = timersModeList
	m.err = ""
	status := "Timer started"
	if v.end != nil {
		status = "Entry added"
	}
	return m, tea.Batch(
		RunningChangedCmd(),
		loadStartedCmd(m.db, e.ID),
		loadClientsCmd(m.db, m.clock),
		StatusCmd(status),
	)
}

// loadStartedCmd reloads the entries after a start, to select entry id;
// a failed load is an error, not an empty list.
func loadStartedCmd(database *db.DB, id int64) tea.Cmd {
	return func() tea.Msg {
		entries, err := database.ListEntries(0, "", "", true)
		if err != nil {
			return ErrMsg(fmt.Sprintf("load entries: %v", err))
		}
		return timerStartedMsg{entries: entries, id: id}
	}
}

// firstRun is whether to show the welcome screen: a load succeeded and
// there are no entries at all. Not before the first load, nor after a
// failed one.
func (m TimersModel) firstRun() bool {
	return m.loaded && len(m.entries) == 0 && m.mode != timersModeFilter
}

// errEntryGone is the status when an entry is deleted (by another process)
// before or while its Edit entry or delete confirm is open.
const errEntryGone = "That entry no longer exists"

// errEntryChanged is Edit entry's form error when the entry's times or
// running state changed elsewhere after the form opened.
const errEntryChanged = "This entry changed elsewhere — reopen it to edit"

// entryByID is the loaded entry id, or nil.
func (m TimersModel) entryByID(id int64) *model.Entry {
	for _, e := range m.entries {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func mustLoadEntries(database *db.DB) []*model.Entry {
	entries, _ := database.ListEntries(0, "", "", true)
	return entries
}

// ── Open the form ─────────────────────────────────────────────────────────────

// handleOpenForm opens New timer (entry 0) or Edit entry for msg.entryID.
// When that entry is gone it leaves the tab as it was; Update says so.
func (m TimersModel) handleOpenForm(msg openFormMsg) TimersModel {
	f := newTimerForm(msg.clients, msg.projects)
	mode := timersModeNew
	if msg.entryID != 0 {
		e := m.entryByID(msg.entryID)
		if e == nil {
			return m
		}
		f.fill(e)
		f.canDelete = true
		mode = timersModeEdit
	}
	m.mode = mode
	m.form = f
	m.err = ""
	return m
}

// ── View ──────────────────────────────────────────────────────────────────────

func (m TimersModel) View() string {
	return m.viewAt(m.clock.Now())
}

// viewAt draws the tab at now: the list, or a modal over it dimmed.
func (m TimersModel) viewAt(now time.Time) string {
	under := m
	under.mode = timersModeList
	switch m.mode {
	case timersModeNew:
		return modalOver(under.viewListAt(now), m.innerWidth(), m.innerHeight(), m.form.view(m.innerWidth(), m.innerHeight(), saveAndStart))
	case timersModeEdit:
		return modalOver(under.viewListAt(now), m.innerWidth(), m.innerHeight(), m.form.view(m.innerWidth(), m.innerHeight(), "Save"))
	case timersModeConfirmDelete:
		if box := m.deleteModal(now); box != nil {
			return modalOver(under.viewListAt(now), m.innerWidth(), m.innerHeight(), box)
		}
	}
	return m.viewListAt(now)
}

// deleteModal is the delete confirm for m.deleteID: the entry named with
// its day, times and length. It's nil when the entry has gone.
func (m TimersModel) deleteModal(now time.Time) []string {
	for _, e := range m.entries {
		if e.ID == m.deleteID {
			return confirmModal{
				title:         "Delete entry?",
				name:          e.Task,
				detail:        e.StartTime.Local().Format("Mon Jan 2") + " · " + entryTimes(e, "–") + " · " + model.FormatDuration(durationAt(e, now)),
				warning:       "This can’t be undone.",
				deleteFocused: m.deleteFocused,
			}.render(m.innerWidth(), m.innerHeight())
		}
	}
	return nil
}

// FieldErrors is how many fields of the open form need fixing, for the
// app's status line.
func (m TimersModel) FieldErrors() int {
	if m.mode == timersModeNew || m.mode == timersModeEdit {
		return len(m.form.errs)
	}
	return 0
}

// ── List view ─────────────────────────────────────────────────────────────────

// rangeLabel describes the currently active filter in friendly terms. For the
// four quick-filter presets it names the preset outright ("This Week", "All
// time") rather than deriving a label from dateFrom/dateTo — otherwise, once
// the filtered entries happen to fall on a single day (e.g. a fresh install
// with only today's entries so far), every preset would render identically
// as "Today" and switching filters would look like it did nothing. Only a
// custom range — where the specific dates ARE the point — is described by
// its actual from/to dates.
func (m TimersModel) rangeLabel() string {
	return m.rangeLabelAt(m.clock.Now())
}

// rangeLabelAt is rangeLabel with "today" taken from now, so tests don't
// race midnight.
func (m TimersModel) rangeLabelAt(now time.Time) string {
	switch m.preset {
	case timersPresetToday:
		return "Today"
	case timersPresetYesterday:
		return "Yesterday"
	case timersPresetWeek:
		return "This Week"
	case timersPresetMonth:
		return "This Month"
	case timersPresetAll:
		return "All time"
	}

	// Custom range. Unlike the in-table day-group headers (always within the
	// visible entries, so recent enough that "Today"/"Yesterday"/"Mon, Jan 2"
	// is unambiguous), a custom range can point anywhere, so non-today/
	// yesterday dates here include the year to stay unambiguous.
	label := func(s string) string {
		t, ok := parseLocalDate(s)
		if !ok {
			return "—"
		}
		friendly := friendlyDayAt(t, now)
		if friendly == "Today" || friendly == "Yesterday" {
			return friendly
		}
		return t.Format("Jan 2, 2006")
	}

	switch {
	case m.dateFrom == "" && m.dateTo == "":
		return "All time"
	case m.dateFrom == m.dateTo:
		return label(m.dateFrom)
	default:
		from, to := "—", "—"
		if m.dateFrom != "" {
			from = label(m.dateFrom)
		}
		if m.dateTo != "" {
			to = label(m.dateTo)
		}
		return from + "  →  " + to
	}
}

func (m TimersModel) renderFilterBar() string {
	return renderDateFilterBar(m.fromInput, m.toInput, m.filterIdx)
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// invoiceLabel renders an entry's billing status for the Reports tab's
// entry detail: PAID or INVOICED as a badge, otherwise "pending" and the
// keys that change it.
func invoiceLabel(e *model.Entry) string {
	switch {
	case e.Paid:
		return renderBadge("PAID", cGreen)
	case e.Invoiced:
		return renderBadge("INVOICED", cAccent)
	default:
		return StyleMuted.Render("pending  ") + StyleHelp.Render("i invoice · p paid")
	}
}

var _ = time.Second
