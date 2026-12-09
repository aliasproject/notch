package views

// The Reports tab (ALI-2618), drawn from the design canvas's "Redesign ·
// TUI · Reports" board (140×40) and the 90-column board's rules: range
// chips and the date range, four stat cards, hours by day as block bars,
// and a table of clients with their projects nested under them. Every
// number comes from internal/report, the same code behind "notch report",
// so the tab and the CLI agree for the same range. e exports the range's
// entries as CSV through report.WriteCSV; enter opens the entries behind
// the selected row, where e edits one.
//
// The drawing lives in reports_view.go and the export in
// reports_export.go.

import (
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/report"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type reportsMode int

const (
	reportsModeView reportsMode = iota
	reportsModeCustom
	reportsModeEntries
	reportsModeEditEntry
)

// reportsPreset is the range chip that's on: one of report.Presets, or a
// custom range.
type reportsPreset string

const (
	reportsPresetToday  reportsPreset = "today"
	reportsPresetWeek   reportsPreset = "week"
	reportsPresetMonth  reportsPreset = "month"
	reportsPresetYear   reportsPreset = "year"
	reportsPresetAll    reportsPreset = "all"
	reportsPresetCustom reportsPreset = "custom"
)

// The custom range modal's focus order: the two dates, then its buttons.
const (
	customFieldFrom = iota
	customFieldTo
	customFieldApply
	customFieldCancel
	customFocusCount
	customFieldCount = customFieldApply
)

// rowKey names a table row across reloads: a client, or one of its
// projects.
type rowKey struct {
	client    bool
	clientID  int64
	projectID int64 // 0 on a client's row
}

// reportLine is one row of the table: a client, or one of its projects
// under it.
type reportLine struct {
	rowKey
	name       string
	clientName string
	report.Counts
}

type ReportsModel struct {
	db     *db.DB
	width  int
	height int
	mode   reportsMode

	preset reportsPreset
	rng    report.Range

	// all is every entry, the running one included, as last loaded; rep is
	// report.Build's report of it for rng, and lines its table rows.
	all    []*model.Entry
	rep    report.Report
	lines  []reportLine
	loaded bool

	cursor int // index into lines; rebuild keeps it on the same row
	offset int // first visible line; see clampOffset

	// open is the row whose entries reportsModeEntries lists, found again
	// by its IDs after every reload, so the list never slides onto another
	// row's entries.
	open rowKey

	entriesCursor int // index into the selected row's entries, in reportsModeEntries; see clampEntriesOffset
	entriesOffset int // scroll offset within entries; see clampEntriesOffset

	// editForm backs reportsModeEditEntry: the Edit entry form, filled
	// from reportsOpenEditMsg and shared with the Timers tab (see
	// updateTimerFormFields in timer_form.go). Its field errors live in
	// editForm.errs.
	editForm timerForm

	// The custom range modal: its two date inputs, the focused field or
	// button, and each field's error.
	fromInput textinput.Model
	toInput   textinput.Model
	focusIdx  int
	errs      fieldErrors

	// now is the clock the presets and the today bar read; nil means
	// clock.Now. Tests set it.
	now Clock
}

func NewReports(database *db.DB) ReportsModel {
	return NewReportsAt(database, nil)
}

// NewReportsAt is NewReports reading the time from clock (nil: clock.Now).
func NewReportsAt(database *db.DB, clock Clock) ReportsModel {
	m := ReportsModel{
		db:        database,
		now:       clock,
		fromInput: makeTextInput("YYYY-MM-DD", 10, theme.FieldWidth),
		toInput:   makeTextInput("YYYY-MM-DD", 10, theme.FieldWidth),
	}
	// The tab opens on this month, like "notch report" with no range.
	m.setPreset(reportsPresetMonth)
	return m
}

func (m ReportsModel) clock() time.Time {
	return m.now.Now()
}

func (m ReportsModel) Init() tea.Cmd {
	return m.loadCmd()
}

// IsBusy reports whether the view captures every key: in the custom range
// modal (so q and the tab numbers type), the entries list and the edit
// form.
func (m ReportsModel) IsBusy() bool {
	return m.mode != reportsModeView
}

// Help returns the contextual hotkeys for the view's current mode, for the
// app's hotkey line (see app.go renderBottomBar).
func (m ReportsModel) Help() []Hotkey {
	switch m.mode {
	case reportsModeCustom:
		return []Hotkey{{"tab", "next"}, {"enter", "apply"}, {"esc", "cancel"}}
	case reportsModeEntries:
		return []Hotkey{{"↑ / ↓", "navigate"}, {"e", "edit"}, {"esc", "back"}}
	case reportsModeEditEntry:
		return m.editForm.help("Save")
	default:
		return []Hotkey{
			{"t", "today"},
			{"w", "week"},
			{"m", "month"},
			{"f", "custom"},
			{"e", "export CSV"},
			{"↵", "entries"},
		}
	}
}

func (m *ReportsModel) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.clampOffset()
}

// FieldErrors is how many fields of the open form need fixing, for the
// app's status line.
func (m ReportsModel) FieldErrors() int {
	switch m.mode {
	case reportsModeEditEntry:
		return len(m.editForm.errs)
	case reportsModeCustom:
		return len(m.errs)
	}
	return 0
}

// ── Data ──────────────────────────────────────────────────────────────────────

// reportEntriesMsg carries every entry, the running one included, for the
// report to build from.
type reportEntriesMsg []*model.Entry

// loadCmd loads every entry. report.Build keeps only the finished ones in
// the range, as "notch report" does with the same list.
func (m ReportsModel) loadCmd() tea.Cmd {
	database := m.db
	return func() tea.Msg {
		all, err := database.ListEntries(0, "", "", true)
		if err != nil {
			return ErrMsg(err.Error())
		}
		return reportEntriesMsg(all)
	}
}

// rebuild makes the report for the range from the loaded entries, and its
// table rows: each client, then its projects. The cursor stays on the row
// it was on, found by its IDs, when that row is still there.
func (m *ReportsModel) rebuild() {
	var prev *rowKey
	if l := m.selectedLine(); l != nil {
		k := l.rowKey
		prev = &k
	}
	m.rep = report.Build(m.all, m.rng)
	// A new slice, not lines[:0]: older copies of the model share the old
	// one.
	lines := make([]reportLine, 0, len(m.lines))
	for _, c := range m.rep.Clients {
		lines = append(lines, reportLine{rowKey: rowKey{client: true, clientID: c.ID}, name: c.Name, clientName: c.Name, Counts: c.Counts})
		for _, p := range c.Projects {
			lines = append(lines, reportLine{rowKey: rowKey{clientID: c.ID, projectID: p.ID}, name: p.Name, clientName: c.Name, Counts: p.Counts})
		}
	}
	m.lines = lines
	if i := m.lineIndex(prev); i >= 0 {
		m.cursor = i
	} else if m.cursor >= len(m.lines) {
		m.cursor = max(0, len(m.lines)-1)
	}
	m.clampOffset()
}

// lineIndex is the index of the row k names, or -1.
func (m ReportsModel) lineIndex(k *rowKey) int {
	if k == nil {
		return -1
	}
	for i, l := range m.lines {
		if l.rowKey == *k {
			return i
		}
	}
	return -1
}

// presetRange is the range a preset names as of the clock, or false for a
// custom range.
func (m ReportsModel) presetRange() (report.Range, bool) {
	if m.preset == reportsPresetCustom {
		return report.Range{}, false
	}
	r, err := report.Preset(string(m.preset), m.clock())
	return r, err == nil
}

// setPreset switches to a preset range as of now.
func (m *ReportsModel) setPreset(p reportsPreset) {
	r, err := report.Preset(string(p), m.clock())
	if err != nil {
		return
	}
	m.setRange(p, r)
}

func (m *ReportsModel) setRange(p reportsPreset, r report.Range) {
	m.preset, m.rng = p, r
	m.rebuild()
}

// running is the running entry, if it started in the range: the report
// leaves it out until it stops, and the view says so.
func (m ReportsModel) running() *model.Entry {
	for _, e := range m.all {
		if e.EndTime == nil && m.rng.Contains(e.StartTime.Local().Format("2006-01-02")) {
			return e
		}
	}
	return nil
}

// selectedLine is the table row under the cursor, or nil.
func (m ReportsModel) selectedLine() *reportLine {
	if m.cursor < 0 || m.cursor >= len(m.lines) {
		return nil
	}
	return &m.lines[m.cursor]
}

// lineEntries is the entries behind a row, newest first: the client's or
// the project's finished entries in the range, the same ones the row
// counts.
func (m ReportsModel) lineEntries(l *reportLine) []*model.Entry {
	if l == nil {
		return nil
	}
	in := report.Entries(m.all, m.rng)
	var out []*model.Entry
	for i := len(in) - 1; i >= 0; i-- {
		e := in[i]
		if l.client {
			var cid int64
			if e.Project != nil {
				cid = e.Project.ClientID
			}
			if cid == l.clientID {
				out = append(out, e)
			}
		} else if e.ProjectID == l.projectID {
			out = append(out, e)
		}
	}
	return out
}

// openLine is the row whose entries the entries list shows, or nil when
// it's gone from the report.
func (m ReportsModel) openLine() *reportLine {
	if i := m.lineIndex(&m.open); i >= 0 {
		return &m.lines[i]
	}
	return nil
}

// selectedEntries is the entries behind the open row.
func (m ReportsModel) selectedEntries() []*model.Entry {
	return m.lineEntries(m.openLine())
}

// selectedEntry is the entry under entriesCursor in the entries list, or
// nil.
func (m ReportsModel) selectedEntry() *model.Entry {
	es := m.selectedEntries()
	if m.entriesCursor < 0 || m.entriesCursor >= len(es) {
		return nil
	}
	return es[m.entriesCursor]
}

// entryByID finds a loaded entry. Handling reportsOpenEditMsg uses it: the
// cursor may have moved during the load, so the form opens on the entry
// asked for, not on whatever is selected now.
func (m ReportsModel) entryByID(id int64) *model.Entry {
	for _, e := range m.all {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// ── Update ────────────────────────────────────────────────────────────────────

type reportsKeyMap struct {
	Up     key.Binding
	Down   key.Binding
	Custom key.Binding
	Enter  key.Binding
	Edit   key.Binding
	Export key.Binding
	Cancel key.Binding
	Today  key.Binding
	Week   key.Binding
	Month  key.Binding
	Year   key.Binding
	All    key.Binding
}

var reportsKeys = reportsKeyMap{
	Up:     key.NewBinding(key.WithKeys("up", "k")),
	Down:   key.NewBinding(key.WithKeys("down", "j")),
	Custom: key.NewBinding(key.WithKeys("f")),
	Enter:  key.NewBinding(key.WithKeys("enter")),
	Edit:   key.NewBinding(key.WithKeys("e")),
	Export: key.NewBinding(key.WithKeys("e")),
	Cancel: key.NewBinding(key.WithKeys("esc")),
	Today:  key.NewBinding(key.WithKeys("t")),
	Week:   key.NewBinding(key.WithKeys("w")),
	Month:  key.NewBinding(key.WithKeys("m")),
	Year:   key.NewBinding(key.WithKeys("y")),
	All:    key.NewBinding(key.WithKeys("a")),
}

func (m ReportsModel) Update(msg tea.Msg) (ReportsModel, tea.Cmd) {
	switch msg := msg.(type) {
	case reportEntriesMsg:
		var prevEntry int64
		if e := m.selectedEntry(); e != nil {
			prevEntry = e.ID
		}
		m.all, m.loaded = []*model.Entry(msg), true
		// A preset is as of now, so a tab left open past midnight or into
		// a new month moves on with the clock.
		if r, ok := m.presetRange(); ok {
			m.rng = r
		}
		m.rebuild()
		return m.followEntries(prevEntry)

	case reportsOpenEditMsg:
		return m.handleOpenEditEntry(msg)

	case tea.KeyMsg:
		switch m.mode {
		case reportsModeCustom:
			return m.updateCustom(msg)
		case reportsModeEntries:
			return m.updateEntries(msg)
		case reportsModeEditEntry:
			return m.updateEditEntry(msg)
		default:
			return m.updateView(msg)
		}
	}
	return m, nil
}

func (m ReportsModel) updateView(msg tea.KeyMsg) (ReportsModel, tea.Cmd) {
	presets := []struct {
		k key.Binding
		p reportsPreset
	}{
		{reportsKeys.Today, reportsPresetToday},
		{reportsKeys.Week, reportsPresetWeek},
		{reportsKeys.Month, reportsPresetMonth},
		{reportsKeys.Year, reportsPresetYear},
		{reportsKeys.All, reportsPresetAll},
	}
	for _, p := range presets {
		if key.Matches(msg, p.k) {
			m.setPreset(p.p)
			// Draw from what's loaded now, and reload in case another
			// process has logged time since.
			return m, m.loadCmd()
		}
	}
	switch {
	case key.Matches(msg, reportsKeys.Up):
		if m.cursor > 0 {
			m.cursor--
			m.clampOffset()
		}
	case key.Matches(msg, reportsKeys.Down):
		if m.cursor < len(m.lines)-1 {
			m.cursor++
			m.clampOffset()
		}
	case key.Matches(msg, reportsKeys.Enter):
		// The entries behind the row get their own screen, with the
		// selected entry's details under them; e edits one from there.
		if l := m.selectedLine(); l != nil {
			m.mode = reportsModeEntries
			m.open = l.rowKey
			m.entriesCursor, m.entriesOffset = 0, 0
		}
	case key.Matches(msg, reportsKeys.Custom):
		return m.openCustom(), textinput.Blink
	case key.Matches(msg, reportsKeys.Export):
		return m, m.exportCmd()
	}
	return m, nil
}

// ── Custom range modal ────────────────────────────────────────────────────────

// openCustom opens the custom range modal on the current range's dates.
func (m ReportsModel) openCustom() ReportsModel {
	m.mode = reportsModeCustom
	m.errs = nil
	m.fromInput.SetValue(m.rng.From)
	m.toInput.SetValue(m.rng.To)
	m.fromInput.CursorEnd()
	m.toInput.CursorEnd()
	return m.focusCustom(customFieldFrom)
}

func (m ReportsModel) focusCustom(idx int) ReportsModel {
	m.fromInput.Blur()
	m.toInput.Blur()
	m.focusIdx = idx
	switch idx {
	case customFieldFrom:
		m.fromInput.Focus()
	case customFieldTo:
		m.toInput.Focus()
	}
	return m
}

func (m ReportsModel) updateCustom(msg tea.KeyMsg) (ReportsModel, tea.Cmd) {
	switch {
	case key.Matches(msg, formKeys.Cancel):
		m.mode, m.errs = reportsModeView, nil
		m = m.focusCustom(customFieldFrom)
		m.fromInput.Blur()
		return m, nil
	case key.Matches(msg, formKeys.NextField):
		return m.focusCustom((m.focusIdx + 1) % customFocusCount), textinput.Blink
	case key.Matches(msg, formKeys.PrevField):
		return m.focusCustom((m.focusIdx - 1 + customFocusCount) % customFocusCount), textinput.Blink
	case key.Matches(msg, formKeys.Submit), msg.String() == " " && m.focusIdx >= customFieldCount:
		if m.focusIdx == customFieldCancel {
			m.mode, m.errs = reportsModeView, nil
			m.fromInput.Blur()
			m.toInput.Blur()
			return m, nil
		}
		return m.applyCustom()
	}
	if m.focusIdx >= customFieldCount {
		return m, nil
	}
	// Typing goes to the focused date, and changing it clears its error.
	in := &m.fromInput
	if m.focusIdx == customFieldTo {
		in = &m.toInput
	}
	before := in.Value()
	var cmd tea.Cmd
	*in, cmd = in.Update(msg)
	if in.Value() != before {
		delete(m.errs, m.focusIdx)
	}
	return m, cmd
}

// Custom range errors, under their fields.
const (
	errCustomDate  = "Use a date like 2026-12-03, or leave it blank"
	errCustomOrder = "The last day can’t be before the first"
)

// applyCustom checks the two dates and, if they're good, switches to
// their range. Either can be blank, which leaves that side open.
func (m ReportsModel) applyCustom() (ReportsModel, tea.Cmd) {
	from := strings.TrimSpace(m.fromInput.Value())
	to := strings.TrimSpace(m.toInput.Value())
	m.errs = fieldErrors{}
	for idx, v := range map[int]string{customFieldFrom: from, customFieldTo: to} {
		if _, err := report.ParseRange(v, ""); v != "" && err != nil {
			m.errs[idx] = errCustomDate
		}
	}
	if len(m.errs) == 0 {
		r, err := report.ParseRange(from, to)
		if err != nil {
			m.errs[customFieldTo] = errCustomOrder
		} else {
			m.errs = nil
			m.mode = reportsModeView
			m.fromInput.Blur()
			m.toInput.Blur()
			m.setRange(reportsPresetCustom, r)
			return m, m.loadCmd()
		}
	}
	// Focus the first field that needs fixing.
	for _, idx := range []int{customFieldFrom, customFieldTo} {
		if _, bad := m.errs[idx]; bad {
			return m.focusCustom(idx), textinput.Blink
		}
	}
	return m, nil
}

// ── Entries list ──────────────────────────────────────────────────────────────

// updateEntries handles keys in the entries behind a row: ↑/↓ moves the
// selection, e edits the selected entry, esc goes back to the report.
func (m ReportsModel) updateEntries(msg tea.KeyMsg) (ReportsModel, tea.Cmd) {
	switch {
	case key.Matches(msg, reportsKeys.Cancel):
		m.mode = reportsModeView
	case key.Matches(msg, reportsKeys.Up):
		if m.entriesCursor > 0 {
			m.entriesCursor--
			m.clampEntriesOffset()
		}
	case key.Matches(msg, reportsKeys.Down):
		if m.entriesCursor < len(m.selectedEntries())-1 {
			m.entriesCursor++
			m.clampEntriesOffset()
		}
	case key.Matches(msg, reportsKeys.Edit):
		if e := m.selectedEntry(); e != nil {
			return m, m.openEditEntryCmd(e.ID)
		}
	}
	return m, nil
}

// errRowGone is the status line's note when the entries list's row has
// left the report.
const errRowGone = "That row has no entries in this range any more"

// followEntries keeps the entries list on its row and entry after a
// reload: the cursor stays on the entry with ID prevEntry if it's still
// there. When the row itself has gone (its last entry moved to another
// project, say), the list closes and the status line says so. An open edit
// form stays, since it saves by the entry's ID, and closes to the report.
func (m ReportsModel) followEntries(prevEntry int64) (ReportsModel, tea.Cmd) {
	if m.mode != reportsModeEntries && m.mode != reportsModeEditEntry {
		return m, nil
	}
	if m.openLine() == nil {
		if m.mode == reportsModeEntries {
			m.mode = reportsModeView
		}
		return m, ErrCmd(errRowGone)
	}
	es := m.selectedEntries()
	m.entriesCursor = min(m.entriesCursor, max(0, len(es)-1))
	for i, e := range es {
		if e.ID == prevEntry {
			m.entriesCursor = i
		}
	}
	m.clampEntriesOffset()
	return m, nil
}

// closeEditEntry leaves the edit form for the entries list, or for the
// report when the list's row has gone.
func (m ReportsModel) closeEditEntry() ReportsModel {
	m.mode = reportsModeEntries
	if m.openLine() == nil {
		m.mode = reportsModeView
	}
	return m
}

// updateEditEntry handles keys in the Edit entry form. Field navigation,
// dropdowns and typing go to updateTimerFormFields, the same logic as the
// Timers tab's form, so only cancel and save are handled here.
func (m ReportsModel) updateEditEntry(msg tea.KeyMsg) (ReportsModel, tea.Cmd) {
	action, cmd := updateTimerFormFields(&m.editForm, msg)
	switch action {
	case formCancel:
		return m.closeEditEntry(), nil
	case formSubmit:
		return m.submitEditEntry(m.clock())
	}
	return m, cmd
}

// submitEditEntry validates the edit form and, if it's good, saves the
// change and reloads the report, so the table and the entries list show it.
func (m ReportsModel) submitEditEntry(now time.Time) (ReportsModel, tea.Cmd) {
	v, errs := validateTimerForm(m.editForm, now)
	if len(errs) > 0 {
		m.editForm.errs = errs
		return m, nil
	}
	m.editForm.errs = nil
	closeForm, cmd := m.editForm.submitEdit(m.db, v, m.loadCmd())
	if closeForm {
		m = m.closeEditEntry()
	}
	return m, cmd
}

// reportsOpenEditMsg carries what the Edit entry form needs for one entry.
// It's its own type, not Timers' openFormMsg: app.go sends every message
// that isn't a key to every tab, so an openFormMsg would also open the
// Timers tab's form behind this one.
type reportsOpenEditMsg struct {
	entryID  int64
	clients  []*model.Client
	projects []*model.Project
}

// openEditEntryCmd loads the clients and projects the edit form offers.
func (m ReportsModel) openEditEntryCmd(entryID int64) tea.Cmd {
	return func() tea.Msg {
		clients, err := m.db.ListClients()
		if err != nil {
			return ErrMsg(err.Error())
		}
		projects, err := m.db.ListProjects(0)
		if err != nil {
			return ErrMsg(err.Error())
		}
		return reportsOpenEditMsg{entryID: entryID, clients: clients, projects: projects}
	}
}

// handleOpenEditEntry fills the edit form from the entry msg names and
// opens it.
func (m ReportsModel) handleOpenEditEntry(msg reportsOpenEditMsg) (ReportsModel, tea.Cmd) {
	e := m.entryByID(msg.entryID)
	if e == nil {
		return m, ErrCmd("That entry is gone; it may have been deleted")
	}
	f := newTimerForm(msg.clients, msg.projects)
	f.fill(e)
	m.editForm = f
	m.mode = reportsModeEditEntry
	return m, nil
}
