package views

// The timer form (ALI-2616): New timer on the Timers tab, and Edit entry
// on the Timers and Reports tabs, drawn as a modal (see modal.go).
//
// New timer: Task, Client, Project, Notes, Start and End. Start is blank
// for now or takes a past time; with an End too, it records a finished
// entry instead of starting a timer. Task takes quick add: "Logo
// @Fieldnote Studio/Brand refresh" fills Client and Project when the field
// is left (tab, or enter to save), the same text `notch start --task`
// reads (internal/quickadd).
//
// Edit entry adds the Invoiced and Paid toggles and, on the Timers tab,
// Delete entry.
//
// Times follow the CLI's rules: none in the future, and the end not before
// the start. Errors sit under their field.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/quickadd"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// ── Fields ────────────────────────────────────────────────────────────────────

// The form's text inputs, in timerForm.inputs.
const (
	fieldTask = iota
	fieldClient
	fieldProject
	fieldStart
	fieldEnd
	fieldNotes
	fieldInputs
)

// Its toggles and buttons, after the inputs.
const (
	fieldInvoiced = fieldInputs + iota
	fieldPaid
	fieldSave
	fieldCancel
	fieldDelete
	fieldCount
)

// The form's results from updateTimerFormFields.
const (
	formCancel = "cancel"
	formSubmit = "submit"
	formDelete = "delete"
)

// Suggestion navigation. Deliberately arrow-only: the list keymaps alias
// j/k to up/down, and those letters have to type into the field.
var (
	dropdownUp   = key.NewBinding(key.WithKeys("up"), key.WithHelp("↑", "up"))
	dropdownDown = key.NewBinding(key.WithKeys("down"), key.WithHelp("↓", "down"))
)

// The form's messages, shared with the tests.
const (
	errTaskRequired      = "Enter what you're working on."
	errTimeFormat        = "Use a time like 9:05 AM or 2026-12-03 09:05."
	errStartFuture       = "The start can't be in the future."
	errEndFuture         = "The end can't be in the future."
	errStartRequired     = "Enter a start time."
	errEndRequired       = "Enter an end time."
	errEndNeedsStart     = "An End needs a past Start."
	errEndBeforeStart    = "The end is before the start."
	errRunningLater      = "The running timer started after this. Stop it or pick a later start."
	errPickProjectClient = "Pick the client, or choose the project from the list."
	errInvoiceRunning    = "Stop the timer before invoicing it."
)

type dropdownItem struct {
	id    int64 // 0 = "+ Create"
	label string
}

// timerForm holds the state of a New timer or Edit entry form. Client and
// Project suggest matches as you type and create what doesn't exist yet.
type timerForm struct {
	entryID   int64 // 0 = new
	running   bool  // editing a running entry: End can stay blank
	canDelete bool  // offer Delete entry (the Timers tab)

	// orig is the entry as the form found it, and filledStart/filledEnd
	// the text Start and End were filled with: a field left as filled
	// keeps its stored time, seconds and all, a bare time of day is read
	// on the entry's own day, and the save writes only what changed.
	orig                   entrySnapshot
	filledStart, filledEnd string

	inputs   [fieldInputs]textinput.Model
	focusIdx int

	allClients    []*model.Client
	clientMatches []dropdownItem
	clientSel     int
	clientID      int64 // 0 = create from the typed name

	allProjects    []*model.Project
	projectMatches []dropdownItem
	projectSel     int
	projectID      int64 // 0 = create from the typed name

	showClientDrop  bool
	showProjectDrop bool

	// chose* is set when the arrows moved a suggestion selection, and
	// *Exact when a suggestion's name is the typed text (ignoring case):
	// only then does tab take a suggestion. Otherwise the typed name
	// stands, to be created.
	choseClient, choseProject bool
	clientExact, projectExact bool
	// projectClash counts the projects named exactly as typed when there
	// are several (under different clients, Client left blank): tab then
	// leaves the name as typed, and Project asks for a pick.
	projectClash int

	// formErr is a problem with the whole form, shown above its buttons:
	// the entry changed elsewhere since it opened.
	formErr string

	invoiced, paid bool

	errs fieldErrors
}

func newTimerForm(clients []*model.Client, projects []*model.Project) timerForm {
	var inputs [fieldInputs]textinput.Model
	inputs[fieldTask] = makeTextInput("what you're working on", 200, theme.FieldWidth)
	inputs[fieldClient] = makeTextInput("type to find or create", 64, theme.FieldWidth)
	inputs[fieldProject] = makeTextInput("type to find or create", 64, theme.FieldWidth)
	inputs[fieldStart] = makeTextInput("now", 20, theme.FieldWidth)
	inputs[fieldEnd] = makeTextInput("blank keeps it running", 20, theme.FieldWidth)
	inputs[fieldNotes] = makeTextInput("optional", 500, theme.FieldWidth)
	inputs[fieldTask].Focus()

	f := timerForm{
		inputs:      inputs,
		focusIdx:    fieldTask,
		allClients:  clients,
		allProjects: projects,
	}
	f.rebuildClientMatches()
	f.rebuildProjectMatches()
	return f
}

// fill loads e into an Edit entry form.
func (f *timerForm) fill(e *model.Entry) {
	f.entryID = e.ID
	f.running = e.IsRunning()
	f.invoiced, f.paid = e.Invoiced, e.Paid
	f.inputs[fieldTask].SetValue(e.Task)
	f.inputs[fieldNotes].SetValue(e.Notes)
	f.orig = snapshotOf(e)
	f.filledStart = e.StartTime.Local().Format("2006-01-02 15:04")
	f.inputs[fieldStart].SetValue(f.filledStart)
	f.inputs[fieldStart].Placeholder = "2026-12-03 09:05"
	if e.EndTime != nil {
		f.filledEnd = e.EndTime.Local().Format("2006-01-02 15:04")
		f.inputs[fieldEnd].SetValue(f.filledEnd)
		f.inputs[fieldEnd].Placeholder = "2026-12-03 17:30"
	} else {
		f.inputs[fieldEnd].Placeholder = "running"
	}
	if e.Project != nil {
		f.projectID = e.Project.ID
		f.inputs[fieldProject].SetValue(e.Project.Name)
		if e.Project.Client != nil {
			f.clientID = e.Project.Client.ID
			f.inputs[fieldClient].SetValue(e.Project.Client.Name)
		}
	}
	f.projectID = e.ProjectID
	f.rebuildClientMatches()
	f.rebuildProjectMatches()
}

// entrySnapshot is every field Edit entry writes, as stored.
type entrySnapshot struct {
	task, notes    string
	projectID      int64
	start          time.Time
	end            *time.Time
	invoiced, paid bool
}

func snapshotOf(e *model.Entry) entrySnapshot {
	return entrySnapshot{
		task: e.Task, notes: e.Notes, projectID: e.ProjectID,
		start: e.StartTime, end: e.EndTime,
		invoiced: e.Invoiced, paid: e.Paid,
	}
}

func sameTime(a, b *time.Time) bool {
	return (a == nil) == (b == nil) && (a == nil || a.Equal(*b))
}

// ── Suggestions ───────────────────────────────────────────────────────────────

// rebuildClientMatches lists the clients whose names hold the typed text,
// an exact match first, then "+ Create" when none matches exactly.
func (f *timerForm) rebuildClientMatches() {
	typed := strings.TrimSpace(f.inputs[fieldClient].Value())
	query := strings.ToLower(typed)
	var exacts, rest []dropdownItem
	var names []string
	for _, c := range f.allClients {
		switch {
		case typed != "" && strings.EqualFold(c.Name, typed):
			exacts, names = append(exacts, dropdownItem{id: c.ID, label: c.Name}), append(names, c.Name)
		case query == "" || strings.Contains(strings.ToLower(c.Name), query):
			rest = append(rest, dropdownItem{id: c.ID, label: c.Name})
		}
	}
	exact := len(exacts) > 0
	f.clientMatches = exactFirst(exacts, names, typed, rest)
	if typed != "" && !exact {
		f.clientMatches = append(f.clientMatches, dropdownItem{id: 0, label: fmt.Sprintf("+ Create “%s”", typed)})
	}
	f.clientExact = exact
	if f.clientSel >= len(f.clientMatches) {
		f.clientSel = 0
	}
}

// exactFirst lists the suggestions for typed: exacts (the items whose
// names, in names, equal typed ignoring case) first, the one in typed's
// own case before the rest of them, so "Acme" picks Acme over acme; then
// rest, the other matches.
func exactFirst(exacts []dropdownItem, names []string, typed string, rest []dropdownItem) []dropdownItem {
	out := make([]dropdownItem, 0, len(exacts)+len(rest))
	for i, n := range names {
		if n == typed {
			out = append(out, exacts[i])
		}
	}
	for i, n := range names {
		if n != typed {
			out = append(out, exacts[i])
		}
	}
	return append(out, rest...)
}

// rebuildProjectMatches lists the projects whose names hold the typed
// text, only the chosen client's when there is one, an exact match first,
// then "+ Create" when none matches exactly.
func (f *timerForm) rebuildProjectMatches() {
	typed := strings.TrimSpace(f.inputs[fieldProject].Value())
	query := strings.ToLower(typed)
	f.projectMatches = nil
	exact, exactN := false, 0
	// The client the projects belong to: the one picked, or the one whose
	// name is typed. A typed name that isn't a client yet is a new client,
	// with no projects to suggest: the project is created under it.
	clientID := f.clientID
	clientText := strings.TrimSpace(f.inputs[fieldClient].Value())
	newClient := false
	if clientID == 0 && clientText != "" {
		for _, c := range f.allClients {
			if strings.EqualFold(c.Name, clientText) {
				clientID = c.ID
				break
			}
		}
		newClient = clientID == 0
	}
	var exacts, rest []dropdownItem
	var names []string
	for _, p := range f.allProjects {
		if newClient || (clientID != 0 && p.ClientID != clientID) {
			continue
		}
		label := p.Name
		if clientID == 0 && p.Client != nil {
			label = p.Client.Name + " › " + p.Name
		}
		switch {
		case typed != "" && strings.EqualFold(p.Name, typed):
			exact = true
			exactN++
			exacts, names = append(exacts, dropdownItem{id: p.ID, label: label}), append(names, p.Name)
		case query == "" || strings.Contains(strings.ToLower(p.Name), query):
			rest = append(rest, dropdownItem{id: p.ID, label: label})
		}
	}
	f.projectMatches = exactFirst(exacts, names, typed, rest)
	if typed != "" && !exact {
		f.projectMatches = append(f.projectMatches, dropdownItem{id: 0, label: fmt.Sprintf("+ Create “%s”", typed)})
	}
	f.projectExact = exactN == 1
	f.projectClash = 0
	if exactN > 1 {
		f.projectClash = exactN
	}
	if f.projectSel >= len(f.projectMatches) {
		f.projectSel = 0
	}
}

// applyClientSelection puts the highlighted suggestion in the Client field.
// A different client clears Project.
func (f *timerForm) applyClientSelection() {
	if len(f.clientMatches) == 0 {
		return
	}
	item := f.clientMatches[f.clientSel]
	if item.id == 0 {
		f.clientID = 0
		f.clearProject()
	} else if item.id != f.clientID {
		f.clearProject()
		f.clientID = item.id
		for _, c := range f.allClients {
			if c.ID == item.id {
				f.inputs[fieldClient].SetValue(c.Name)
				break
			}
		}
	}
	f.showClientDrop = false
	f.rebuildProjectMatches()
}

// clearProject empties Project, so a project of the old client isn't kept.
func (f *timerForm) clearProject() {
	f.inputs[fieldProject].SetValue("")
	f.projectID = 0
	f.projectSel = 0
}

// applyProjectSelection puts the highlighted suggestion in the Project
// field, and its client in an empty Client field.
func (f *timerForm) applyProjectSelection() {
	if len(f.projectMatches) == 0 {
		return
	}
	item := f.projectMatches[f.projectSel]
	f.projectID = item.id
	for _, p := range f.allProjects {
		if p.ID == item.id && item.id != 0 {
			f.inputs[fieldProject].SetValue(p.Name)
			if f.clientID == 0 && p.Client != nil {
				f.clientID = p.Client.ID
				f.inputs[fieldClient].SetValue(p.Client.Name)
				delete(f.errs, fieldClient)
			}
			break
		}
	}
	f.showProjectDrop = false
}

// applyQuickAdd moves an "@client/project" ending from Task into Client and
// Project, when both are empty, matching existing names without regard to
// case.
func (f *timerForm) applyQuickAdd() {
	if f.entryID != 0 {
		return // Edit entry keeps a task's "@" as typed
	}
	if strings.TrimSpace(f.inputs[fieldClient].Value()) != "" || strings.TrimSpace(f.inputs[fieldProject].Value()) != "" {
		return
	}
	q := quickadd.Parse(f.inputs[fieldTask].Value())
	if !q.Placed() {
		return
	}
	f.inputs[fieldTask].SetValue(q.Task)
	f.clientID, f.projectID = 0, 0
	f.inputs[fieldClient].SetValue(q.Client)
	for _, c := range f.allClients {
		if strings.EqualFold(c.Name, q.Client) {
			f.clientID = c.ID
			f.inputs[fieldClient].SetValue(c.Name)
			break
		}
	}
	f.inputs[fieldProject].SetValue(q.Project)
	for _, p := range f.allProjects {
		if f.clientID != 0 && p.ClientID == f.clientID && strings.EqualFold(p.Name, q.Project) {
			f.projectID = p.ID
			f.inputs[fieldProject].SetValue(p.Name)
			break
		}
	}
	f.rebuildClientMatches()
	f.rebuildProjectMatches()
}

// ── Focus ─────────────────────────────────────────────────────────────────────

// order is the tab order: the boards' order of the fields, then the buttons.
func (f *timerForm) order() []int {
	if f.entryID == 0 {
		return []int{fieldTask, fieldClient, fieldProject, fieldNotes, fieldStart, fieldEnd, fieldSave, fieldCancel}
	}
	o := []int{fieldTask, fieldClient, fieldProject, fieldStart, fieldEnd, fieldNotes, fieldInvoiced, fieldPaid, fieldSave, fieldCancel}
	if f.canDelete {
		o = append(o, fieldDelete)
	}
	return o
}

// step returns the field d places from the focused one in tab order.
func (f *timerForm) step(d int) int {
	o := f.order()
	at := 0
	for i, idx := range o {
		if idx == f.focusIdx {
			at = i
		}
	}
	return o[((at+d)%len(o)+len(o))%len(o)]
}

// focusField moves the focus to idx, with the suggestions closed.
func (f *timerForm) focusField(idx int) {
	f.choseClient, f.choseProject = false, false
	for i := range f.inputs {
		f.inputs[i].Blur()
	}
	f.focusIdx = idx
	if idx < fieldInputs {
		f.inputs[idx].Focus()
	}
	f.showClientDrop, f.showProjectDrop = false, false
}

// leave finishes the focused field before the focus moves or the form is
// saved: Task's quick add, or the suggestion picked in Client or Project.
func (f *timerForm) leave() {
	switch f.focusIdx {
	case fieldTask:
		f.applyQuickAdd()
	case fieldClient:
		switch {
		case f.showClientDrop && f.choseClient:
			f.applyClientSelection()
		case f.clientExact && f.clientID == 0:
			f.clientSel = 0
			f.applyClientSelection()
		}
	case fieldProject:
		switch {
		case f.showProjectDrop && f.choseProject:
			f.applyProjectSelection()
		case f.projectExact && f.projectID == 0:
			f.projectSel = 0
			f.applyProjectSelection()
		}
	}
	f.showClientDrop, f.showProjectDrop = false, false
}

// toggleBilling flips Invoiced or Paid. Paid needs Invoiced: ticking Paid
// ticks Invoiced, and clearing Invoiced clears Paid.
func (f *timerForm) toggleBilling(idx int) {
	switch idx {
	case fieldInvoiced:
		f.invoiced = !f.invoiced
		if !f.invoiced {
			f.paid = false
		}
	case fieldPaid:
		f.paid = !f.paid
		if f.paid {
			f.invoiced = true
		}
	}
	delete(f.errs, fieldInvoiced)
}

// ── Keys ──────────────────────────────────────────────────────────────────────

// updateTimerFormFields handles a key in a timer form: tab and shift+tab
// move, the arrows choose a suggestion, space toggles and presses buttons,
// and enter picks a suggestion when they're open and otherwise saves (or
// presses Cancel or Delete entry when one has focus). It returns
// formCancel, formSubmit or formDelete for the caller to act on, or "".
//
// It's a function of the form alone, not of TimersModel, because Reports
// edits entries with the same form: the app sends every message but keys
// to all tabs, so form state kept in TimersModel would react to both.
func updateTimerFormFields(f *timerForm, msg tea.KeyMsg) (action string, cmd tea.Cmd) {
	switch {
	case key.Matches(msg, timersKeys.Cancel):
		return formCancel, nil

	case msg.Type == tea.KeyTab:
		f.leave()
		f.focusField(f.step(1))
		return "", nil

	case msg.Type == tea.KeyShiftTab:
		f.leave()
		f.focusField(f.step(-1))
		return "", nil

	case msg.Type == tea.KeyEnter:
		switch {
		case f.focusIdx == fieldClient && f.showClientDrop:
			f.applyClientSelection()
			f.focusField(f.step(1))
			return "", nil
		case f.focusIdx == fieldProject && f.showProjectDrop:
			f.applyProjectSelection()
			f.focusField(f.step(1))
			return "", nil
		case f.focusIdx == fieldCancel:
			return formCancel, nil
		case f.focusIdx == fieldDelete:
			return formDelete, nil
		}
		f.leave()
		return formSubmit, nil

	case key.Matches(msg, dropdownUp), key.Matches(msg, dropdownDown):
		up := key.Matches(msg, dropdownUp)
		switch f.focusIdx {
		case fieldClient:
			f.choseClient = f.choseClient || f.showClientDrop
			f.clientSel = moveSel(f.clientSel, len(f.clientMatches), up, f.showClientDrop)
			f.showClientDrop = len(f.clientMatches) > 0
		case fieldProject:
			f.choseProject = f.choseProject || f.showProjectDrop
			f.projectSel = moveSel(f.projectSel, len(f.projectMatches), up, f.showProjectDrop)
			f.showProjectDrop = len(f.projectMatches) > 0
		}
		return "", nil
	}

	if msg.String() == " " {
		switch f.focusIdx {
		case fieldInvoiced, fieldPaid:
			f.toggleBilling(f.focusIdx)
			return "", nil
		case fieldSave:
			return formSubmit, nil
		case fieldCancel:
			return formCancel, nil
		case fieldDelete:
			return formDelete, nil
		}
	}

	idx := f.focusIdx
	if idx >= fieldInputs {
		return "", nil
	}
	before := f.inputs[idx].Value()
	f.inputs[idx], cmd = f.inputs[idx].Update(msg)
	if f.inputs[idx].Value() == before {
		return "", cmd
	}
	delete(f.errs, idx)
	switch idx {
	case fieldClient:
		f.clientID = 0
		f.clientSel, f.choseClient = 0, false
		f.clearProject()
		f.rebuildClientMatches()
		f.rebuildProjectMatches()
		f.showClientDrop = strings.TrimSpace(f.inputs[fieldClient].Value()) != "" && len(f.clientMatches) > 0
	case fieldProject:
		f.projectID = 0
		f.projectSel, f.choseProject = 0, false
		f.rebuildProjectMatches()
		f.showProjectDrop = strings.TrimSpace(f.inputs[fieldProject].Value()) != "" && len(f.projectMatches) > 0
	}
	return "", cmd
}

// moveSel moves a suggestion selection up or down. The first press only
// opens the suggestions.
func moveSel(sel, n int, up, open bool) int {
	switch {
	case !open || n == 0:
		return min(sel, max(0, n-1))
	case up:
		return max(0, sel-1)
	default:
		return min(n-1, sel+1)
	}
}

// ── Values ────────────────────────────────────────────────────────────────────

// timerFormValues is a timer form's fields, read and checked.
type timerFormValues struct {
	task, clientName, projectName, notes string
	clientID, projectID                  int64
	// start is when the entry began (now when a new timer's Start is
	// blank); end is when it ended, nil while it runs.
	start time.Time
	end   *time.Time
	// Billing, for Edit entry.
	invoiced, paid bool
	// For Edit entry, the entry as the form found it: the save refuses
	// if it has changed since.
	orig entrySnapshot
}

// validateTimerForm reads f's fields at now. errs maps each field that
// needs fixing to why; v is only complete when errs is empty.
func validateTimerForm(f timerForm, now time.Time) (v timerFormValues, errs fieldErrors) {
	errs = fieldErrors{}
	task := f.inputs[fieldTask].Value()
	v.clientName = strings.TrimSpace(f.inputs[fieldClient].Value())
	v.projectName = strings.TrimSpace(f.inputs[fieldProject].Value())
	v.clientID, v.projectID = f.clientID, f.projectID
	if f.entryID == 0 && v.clientName == "" && v.projectName == "" {
		if q := quickadd.Parse(task); q.Placed() {
			task, v.clientName, v.projectName = q.Task, q.Client, q.Project
			v.clientID, v.projectID = 0, 0
		}
	}
	v.task = strings.TrimSpace(task)
	if v.task == "" {
		errs[fieldTask] = errTaskRequired
	}
	if f.projectClash > 1 && v.projectID == 0 && v.clientName == "" {
		errs[fieldProject] = errPickProjectClient
	}
	v.notes = strings.TrimSpace(f.inputs[fieldNotes].Value())
	v.invoiced, v.paid = f.invoiced, f.paid
	v.orig = f.orig

	startText := strings.TrimSpace(f.inputs[fieldStart].Value())
	startNow := startText == "" || strings.EqualFold(startText, "now")
	startOK := false
	switch {
	case startText == "" && f.entryID != 0:
		errs[fieldStart] = errStartRequired
	case startNow:
		v.start, startOK = now, true
	default:
		day := now
		if f.entryID != 0 {
			day = f.orig.start
		}
		t, ok := parseFormTime(startText, now, day)
		if f.entryID != 0 && startText == f.filledStart {
			t, ok = f.orig.start, true
		}
		// A new timer's bare Start later than now, logged with an End, is
		// last night's: a block across midnight. Alone it would start a
		// timer hours ago, so it stays an error.
		endGiven := strings.TrimSpace(f.inputs[fieldEnd].Value()) != ""
		if _, bare := parseBareTime(startText, day); ok && bare && f.entryID == 0 && endGiven && t.After(now) {
			t = t.AddDate(0, 0, -1)
		}
		switch {
		case !ok:
			errs[fieldStart] = errTimeFormat
		case t.After(now):
			errs[fieldStart] = errStartFuture
		default:
			v.start, startOK = t, true
		}
	}

	endText := strings.TrimSpace(f.inputs[fieldEnd].Value())
	switch {
	case endText == "":
		if f.entryID != 0 && !f.running {
			errs[fieldEnd] = errEndRequired
		}
	case f.entryID == 0 && startNow:
		errs[fieldEnd] = errEndNeedsStart
	default:
		day := now
		switch {
		case f.orig.end != nil:
			day = *f.orig.end
		case startOK:
			day = v.start
		}
		t, ok := parseFormTime(endText, now, day)
		endKept := f.orig.end != nil && endText == f.filledEnd
		if endKept {
			t, ok = *f.orig.end, true
		}
		// A new timer's bare End before its Start is past midnight.
		if _, bare := parseBareTime(endText, day); ok && bare && f.entryID == 0 && startOK && t.Before(v.start) {
			t = t.AddDate(0, 0, 1)
		}
		// The fields hold minutes while a kept time has seconds: an End
		// typed in a kept Start's minute (or a Start typed in a kept End's)
		// is the same moment, a zero-length entry.
		if ok && startOK && t.Before(v.start) && t.Truncate(time.Minute).Equal(v.start.Truncate(time.Minute)) {
			if endKept {
				v.start = t
			} else {
				t = v.start
			}
		}
		switch {
		case !ok:
			errs[fieldEnd] = errTimeFormat
		case t.After(now):
			errs[fieldEnd] = errEndFuture
		case startOK && t.Before(v.start):
			errs[fieldEnd] = errEndBeforeStart
		default:
			v.end = &t
		}
	}

	if f.running && v.invoiced && endText == "" {
		errs[fieldInvoiced] = errInvoiceRunning
	}
	return v, errs
}

// parseFormTime reads a typed time: "now", the CLI's formats (RFC3339 or
// local "2006-01-02 15:04"), a date with a 12-hour time, or a time alone
// ("9:05 AM", "17:30"), which is on day's date: today for a new timer, the
// entry's own day when editing.
func parseFormTime(s string, now, day time.Time) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if strings.EqualFold(s, "now") {
		return now, true
	}
	if t, err := model.ParseEditTime(s); err == nil {
		return t, true
	}
	up := strings.ToUpper(s)
	for _, layout := range []string{"2006-01-02 3:04 PM", "2006-01-02 3:04PM"} {
		if t, err := time.ParseInLocation(layout, up, time.Local); err == nil {
			return t, true
		}
	}
	return parseBareTime(s, day)
}

// parseBareTime reads a time of day alone ("9:05 AM", "17:30") on day's
// date. ok is false for anything else, dates included.
func parseBareTime(s string, day time.Time) (time.Time, bool) {
	up := strings.ToUpper(strings.TrimSpace(s))
	for _, layout := range []string{"15:04", "3:04 PM", "3:04PM", "3 PM", "3PM"} {
		if t, err := time.ParseInLocation(layout, up, time.Local); err == nil {
			d := day.Local()
			return time.Date(d.Year(), d.Month(), d.Day(), t.Hour(), t.Minute(), 0, 0, time.Local), true
		}
	}
	return time.Time{}, false
}

var (
	errEditGone  = errors.New(errEntryGone)
	errEditStale = errors.New(errEntryChanged)
)

// saveEditEntry writes the fields the user changed in Edit entry to the
// entry entryID, and leaves the rest as they are now, so a change made
// elsewhere while the form was open (the CLI's --invoiced, the bar
// stopping the timer) stands. It refuses with errEditStale when a field
// the user changed was also changed elsewhere, or the two together would
// end before they start; with errEditGone when the entry is deleted. Both
// are checked before any client or project is created. A changed Client
// or Project is found or created; both blank means the uncategorized
// project, as for `notch start` and a new timer.
func saveEditEntry(database *db.DB, entryID int64, v timerFormValues) error {
	target, err := database.GetEntry(entryID)
	if err != nil {
		return err
	}
	if target == nil {
		return errEditGone
	}
	o, now := v.orig, snapshotOf(target)
	// The form trims what it reads, so the stored text is trimmed to
	// compare: whitespace alone isn't a change.
	taskCh := v.task != strings.TrimSpace(o.task)
	notesCh := v.notes != strings.TrimSpace(o.notes)
	projectCh := v.projectID != o.projectID
	startCh, endCh := !v.start.Equal(o.start), !sameTime(v.end, o.end)
	// Invoiced and paid are one unit: paid needs invoiced, so a change to
	// either here and either elsewhere could merge into paid but not
	// invoiced.
	billingCh := v.invoiced != o.invoiced || v.paid != o.paid
	billingElsewhere := now.invoiced != o.invoiced || now.paid != o.paid
	if (taskCh && now.task != o.task) || (notesCh && now.notes != o.notes) ||
		(projectCh && now.projectID != o.projectID) ||
		(startCh && !now.start.Equal(o.start)) || (endCh && !sameTime(now.end, o.end)) ||
		(billingCh && billingElsewhere) {
		return errEditStale
	}
	if taskCh {
		target.Task = v.task
	}
	if notesCh {
		target.Notes = v.notes
	}
	if startCh {
		target.StartTime = v.start
	}
	if endCh {
		target.EndTime = v.end
	}
	if target.EndTime != nil && target.EndTime.Before(target.StartTime) {
		return errEditStale
	}
	// The merged entry, times first, must keep the billing rules (paid
	// needs invoiced; a running timer can't be billed).
	if billingCh {
		if err := model.ApplyBilling(target, &v.invoiced, &v.paid); err != nil {
			return errEditStale
		}
	}
	if projectCh {
		projectID, err := database.ResolveOrCreateProject(v.clientID, v.clientName, v.projectID, v.projectName)
		if err == nil && projectID <= 0 {
			projectID, err = database.EnsureUncategorizedProject()
		}
		if err != nil {
			return err
		}
		target.ProjectID = projectID
	}
	return database.UpdateEntry(target)
}

// submitEdit saves an Edit entry form, for Timers and Reports alike.
// closeForm is false only when the form should stay open: a stale entry
// (its form error is set) or a failed write. reload are the caller's
// reloads, run after a save or when the entry turns out to be gone.
func (f *timerForm) submitEdit(database *db.DB, v timerFormValues, reload ...tea.Cmd) (closeForm bool, cmd tea.Cmd) {
	err := saveEditEntry(database, f.entryID, v)
	switch {
	case errors.Is(err, errEditStale):
		f.formErr = errEntryChanged
		return false, nil
	case errors.Is(err, errEditGone):
		return true, tea.Batch(append(reload, ErrCmd(errEntryGone))...)
	case err != nil:
		return false, ErrCmd(err.Error())
	}
	return true, tea.Batch(append(append([]tea.Cmd{RunningChangedCmd()}, reload...), StatusCmd("Entry updated"))...)
}

// ── View ──────────────────────────────────────────────────────────────────────

// view draws the form as a modal for a body w×h. saveLabel is "Save &
// start" for a new timer and "Save" for an edit.
func (f timerForm) view(w, h int, saveLabel string) []string {
	sw := stripWidth(modalInner(theme.ModalWidth, w))
	field := func(label string, idx int) modalField {
		return modalField{
			label:   label,
			focused: f.focusIdx == idx,
			mark:    f.focusIdx == idx,
			strip:   true,
			value:   stripInput(f.inputs[idx], sw),
			err:     f.errs[idx],
		}
	}
	task := field("Task", fieldTask)
	client := field("Client", fieldClient)
	client.suggests = true
	if f.focusIdx == fieldClient && f.showClientDrop && len(f.clientMatches) > 0 {
		client.suggest = func(n int) []string { return suggestions(f.clientMatches, f.clientSel, sw, n) }
	}
	project := field("Project", fieldProject)
	project.suggests = true
	if f.projectClash > 1 && f.projectID == 0 && f.errs[fieldProject] == "" {
		project.hint = fmt.Sprintf("%d clients have %s — pick one", f.projectClash, strings.TrimSpace(f.inputs[fieldProject].Value()))
	}
	if f.focusIdx == fieldProject && f.showProjectDrop && len(f.projectMatches) > 0 {
		project.suggest = func(n int) []string { return suggestions(f.projectMatches, f.projectSel, sw, n) }
	}
	start, end, notes := field("Start", fieldStart), field("End", fieldEnd), field("Notes", fieldNotes)
	save := modalButton{label: saveLabel, kind: buttonPrimary, focused: f.focusIdx == fieldSave}
	cancel := modalButton{label: "Cancel", kind: buttonSecondary, focused: f.focusIdx == fieldCancel}

	fm := formModal{left: []modalButton{save, cancel}, hint: "tab next · esc close", err: f.formErr}
	if f.entryID == 0 {
		fm.title = "New timer"
		task.hint = "end it with @client/project to fill both"
		start.hint = "or a past time like 9:05 AM, with an End"
		fm.fields = []modalField{task, client, project, notes, start, end}
		return fm.render(w, h)
	}
	fm.title = "Edit entry"
	billing := modalField{
		label:   "Billing",
		focused: f.focusIdx == fieldInvoiced || f.focusIdx == fieldPaid,
		value:   toggle("Invoiced", f.invoiced, f.focusIdx == fieldInvoiced) + blankLine(3) + toggle("Paid", f.paid, f.focusIdx == fieldPaid),
		err:     f.errs[fieldInvoiced],
		hint:    "space toggles",
	}
	fm.fields = []modalField{task, client, project, start, end, notes, billing}
	if f.canDelete {
		fm.right = []modalButton{{label: "Delete entry", kind: buttonDanger, focused: f.focusIdx == fieldDelete}}
		fm.hint = ""
	}
	return fm.render(w, h)
}

// formHelp is the key line for a timer form.
func (f timerForm) help(saveLabel string) []Hotkey {
	keys := []Hotkey{{"tab", "next field"}}
	switch f.focusIdx {
	case fieldClient, fieldProject:
		keys = append(keys, Hotkey{"↑↓", "suggestions"})
	case fieldInvoiced, fieldPaid:
		keys = append(keys, Hotkey{"space", "toggle"})
	}
	return append(keys, Hotkey{"enter", strings.ToLower(saveLabel)}, Hotkey{"esc", "cancel"})
}
