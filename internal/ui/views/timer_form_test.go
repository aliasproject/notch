package views

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Tests for the modal timer form (ALI-2616): keys, quick add, validation
// messages tied to their fields, saving through AddEntry, the delete
// confirm and the modal views.

var (
	keyTab      = tea.KeyMsg{Type: tea.KeyTab}
	keyShiftTab = tea.KeyMsg{Type: tea.KeyShiftTab}
	keyEnter    = tea.KeyMsg{Type: tea.KeyEnter}
	keyEsc      = tea.KeyMsg{Type: tea.KeyEsc}
	keyDown     = tea.KeyMsg{Type: tea.KeyDown}
	keyUp       = tea.KeyMsg{Type: tea.KeyUp}
	keySpace    = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
)

func typeInto(f *timerForm, s string) {
	for _, r := range s {
		updateTimerFormFields(f, runeKey(r))
	}
}

// editForm is an Edit entry form filled from e.
func editForm(e *model.Entry, clients []*model.Client, projects []*model.Project) timerForm {
	f := newTimerForm(clients, projects)
	f.fill(e)
	return f
}

// ── Keys ──────────────────────────────────────────────────────────────────────

func TestTimerForm_TabOrderFollowsTheBoards(t *testing.T) {
	walk := func(f timerForm) []int {
		var got []int
		for range f.order() {
			updateTimerFormFields(&f, keyTab)
			got = append(got, f.focusIdx)
		}
		return got
	}
	newWant := []int{fieldClient, fieldProject, fieldNotes, fieldStart, fieldEnd, fieldSave, fieldCancel, fieldTask}
	if got := walk(newTimerForm(nil, nil)); !equalInts(got, newWant) {
		t.Errorf("New timer tab order = %v, want %v", got, newWant)
	}

	p := mkProject(1, "Web", mkClient(1, "Acme", 0))
	f := editForm(mkEntry(7, p, "t", time.Now().Add(-2*time.Hour), 30), nil, nil)
	f.canDelete = true
	editWant := []int{fieldClient, fieldProject, fieldStart, fieldEnd, fieldNotes, fieldInvoiced, fieldPaid, fieldSave, fieldCancel, fieldDelete, fieldTask}
	if got := walk(f); !equalInts(got, editWant) {
		t.Errorf("Edit entry tab order = %v, want %v", got, editWant)
	}

	g := newTimerForm(nil, nil)
	updateTimerFormFields(&g, keyShiftTab)
	if g.focusIdx != fieldCancel {
		t.Errorf("shift+tab from Task = %d, want Cancel (%d)", g.focusIdx, fieldCancel)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTimerForm_EnterSavesFromAFieldAndPressesButtons(t *testing.T) {
	f := newTimerForm(nil, nil)
	typeInto(&f, "Pricing page")
	if a, _ := updateTimerFormFields(&f, keyEnter); a != formSubmit {
		t.Errorf("enter in Task = %q, want %q (the board's \"enter save & start\")", a, formSubmit)
	}
	f.focusField(fieldCancel)
	if a, _ := updateTimerFormFields(&f, keyEnter); a != formCancel {
		t.Errorf("enter on Cancel = %q, want %q", a, formCancel)
	}
	f.focusField(fieldSave)
	if a, _ := updateTimerFormFields(&f, keySpace); a != formSubmit {
		t.Errorf("space on Save = %q, want %q", a, formSubmit)
	}
	f.focusField(fieldDelete)
	if a, _ := updateTimerFormFields(&f, keyEnter); a != formDelete {
		t.Errorf("enter on Delete entry = %q, want %q", a, formDelete)
	}
	if a, _ := updateTimerFormFields(&f, keyEsc); a != formCancel {
		t.Errorf("esc = %q, want %q", a, formCancel)
	}
}

func TestTimerForm_SuggestionsOpenAsYouTypeAndEnterPicks(t *testing.T) {
	clients := []*model.Client{mkClient(1, "Harbor & Pine", 0), mkClient(2, "Harbinger", 0)}
	f := newTimerForm(clients, nil)
	f.focusField(fieldClient)
	if f.showClientDrop {
		t.Fatal("suggestions shouldn't open before anything is typed")
	}
	typeInto(&f, "Harb")
	if !f.showClientDrop {
		t.Fatal("typing should open the suggestions")
	}
	labels := []string{}
	for _, m := range f.clientMatches {
		labels = append(labels, m.label)
	}
	if want := "+ Create “Harb”"; labels[len(labels)-1] != want {
		t.Errorf("suggestions = %v, want them to end with %q", labels, want)
	}
	updateTimerFormFields(&f, keyDown)
	if f.clientSel != 1 {
		t.Errorf("clientSel after down = %d, want 1", f.clientSel)
	}
	updateTimerFormFields(&f, keyUp)
	updateTimerFormFields(&f, keyDown)
	if a, _ := updateTimerFormFields(&f, keyEnter); a != "" {
		t.Fatalf("enter with suggestions open = %q, want it to pick, not save", a)
	}
	if f.clientID != 2 || f.inputs[fieldClient].Value() != "Harbinger" || f.focusIdx != fieldProject {
		t.Errorf("after picking: clientID %d, Client %q, focus %d; want 2, Harbinger, Project", f.clientID, f.inputs[fieldClient].Value(), f.focusIdx)
	}
}

func TestTimerForm_ExactMatchIsSuggestedFirst(t *testing.T) {
	clients := []*model.Client{mkClient(1, "Harbor & Pine", 0), mkClient(2, "Harbor", 0)}
	f := newTimerForm(clients, nil)
	f.focusField(fieldClient)
	typeInto(&f, "harbor")
	updateTimerFormFields(&f, keyTab)
	if f.clientID != 2 {
		t.Errorf("tab after typing an exact name picked client %d, want 2 (Harbor)", f.clientID)
	}
}

func TestTimerForm_TabWithSuggestionsClosedKeepsTheTypedName(t *testing.T) {
	clients := []*model.Client{mkClient(1, "Acme", 0)}
	f := newTimerForm(clients, nil)
	f.focusField(fieldClient)
	// Leaving an untouched Client empty mustn't pick the first client.
	updateTimerFormFields(&f, keyTab)
	if f.clientID != 0 || f.inputs[fieldClient].Value() != "" {
		t.Errorf("tab through an empty Client set it to %q (id %d), want it left empty", f.inputs[fieldClient].Value(), f.clientID)
	}
}

func TestTimerForm_QuickAddFillsClientAndProjectOnLeavingTask(t *testing.T) {
	c := mkClient(4, "Fieldnote Studio", 95)
	p := mkProject(9, "Brand refresh", c)
	p.ClientID = c.ID
	f := newTimerForm([]*model.Client{c}, []*model.Project{p})
	typeInto(&f, "Logo explorations @fieldnote studio/brand refresh")
	updateTimerFormFields(&f, keyTab)

	if got := f.inputs[fieldTask].Value(); got != "Logo explorations" {
		t.Errorf("Task = %q, want %q", got, "Logo explorations")
	}
	if f.clientID != c.ID || f.inputs[fieldClient].Value() != "Fieldnote Studio" {
		t.Errorf("Client = %q (id %d), want the existing Fieldnote Studio", f.inputs[fieldClient].Value(), f.clientID)
	}
	if f.projectID != p.ID || f.inputs[fieldProject].Value() != "Brand refresh" {
		t.Errorf("Project = %q (id %d), want the existing Brand refresh", f.inputs[fieldProject].Value(), f.projectID)
	}
}

func TestTimerForm_QuickAddLeavesAFilledClientAlone(t *testing.T) {
	f := newTimerForm(nil, nil)
	f.inputs[fieldClient].SetValue("Acme")
	typeInto(&f, "Mail bob @home")
	updateTimerFormFields(&f, keyTab)
	if got := f.inputs[fieldTask].Value(); got != "Mail bob @home" {
		t.Errorf("Task = %q, want it kept as typed when Client is already filled", got)
	}
}

func TestTimerForm_BillingToggles(t *testing.T) {
	p := mkProject(1, "Web", mkClient(1, "Acme", 0))
	f := editForm(mkEntry(7, p, "t", time.Now().Add(-2*time.Hour), 30), nil, nil)
	f.focusField(fieldPaid)
	updateTimerFormFields(&f, keySpace)
	if !f.paid || !f.invoiced {
		t.Errorf("space on Paid: invoiced %v, paid %v; want both ticked (paid needs invoiced)", f.invoiced, f.paid)
	}
	f.focusField(fieldInvoiced)
	updateTimerFormFields(&f, keySpace)
	if f.paid || f.invoiced {
		t.Errorf("space on Invoiced: invoiced %v, paid %v; want both cleared", f.invoiced, f.paid)
	}
}

func TestTimerForm_TypingClearsOnlyThatFieldsError(t *testing.T) {
	f := newTimerForm(nil, nil)
	f.errs = fieldErrors{fieldTask: errTaskRequired, fieldEnd: errEndBeforeStart}
	typeInto(&f, "x")
	if _, ok := f.errs[fieldTask]; ok {
		t.Error("typing in Task should clear Task's error")
	}
	if f.errs[fieldEnd] != errEndBeforeStart {
		t.Error("typing in Task shouldn't clear End's error")
	}
	// An arrow key changes nothing, so it leaves the error.
	f.errs[fieldTask] = errTaskRequired
	updateTimerFormFields(&f, tea.KeyMsg{Type: tea.KeyLeft})
	if f.errs[fieldTask] != errTaskRequired {
		t.Error("a key that doesn't change the value shouldn't clear the error")
	}
}

// ── Validation ────────────────────────────────────────────────────────────────

func TestValidateTimerForm_Messages(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	p := mkProject(1, "Web", mkClient(1, "Acme", 0))
	stopped := mkEntry(7, p, "Logo", now.Add(-3*time.Hour), 60)
	running := mkRunningEntry(8, p, "Logo", now.Add(-time.Hour))

	cases := []struct {
		name  string
		form  func() timerForm
		field int
		want  string
	}{
		{"blank task", func() timerForm { return newTimerForm(nil, nil) }, fieldTask, errTaskRequired},
		{"start not a time", func() timerForm {
			f := newTimerForm(nil, nil)
			f.inputs[fieldTask].SetValue("x")
			f.inputs[fieldStart].SetValue("yesterdayish")
			return f
		}, fieldStart, errTimeFormat},
		{"start in the future", func() timerForm {
			f := newTimerForm(nil, nil)
			f.inputs[fieldTask].SetValue("x")
			f.inputs[fieldStart].SetValue("2026-12-03 1:00 PM")
			return f
		}, fieldStart, errStartFuture},
		{"end in the future", func() timerForm {
			f := newTimerForm(nil, nil)
			f.inputs[fieldTask].SetValue("x")
			f.inputs[fieldStart].SetValue("9:00")
			f.inputs[fieldEnd].SetValue("2026-12-03 13:00")
			return f
		}, fieldEnd, errEndFuture},
		{"end without a past start", func() timerForm {
			f := newTimerForm(nil, nil)
			f.inputs[fieldTask].SetValue("x")
			f.inputs[fieldEnd].SetValue("11:00")
			return f
		}, fieldEnd, errEndNeedsStart},
		{"end before start", func() timerForm {
			f := newTimerForm(nil, nil)
			f.inputs[fieldTask].SetValue("x")
			f.inputs[fieldStart].SetValue("11:00 AM")
			f.inputs[fieldEnd].SetValue("2026-12-03 10:30")
			return f
		}, fieldEnd, errEndBeforeStart},
		{"edit: start cleared", func() timerForm {
			f := editForm(stopped, nil, nil)
			f.inputs[fieldStart].SetValue("")
			return f
		}, fieldStart, errStartRequired},
		{"edit: end cleared on a stopped entry", func() timerForm {
			f := editForm(stopped, nil, nil)
			f.inputs[fieldEnd].SetValue("")
			return f
		}, fieldEnd, errEndRequired},
		{"edit: invoicing a running entry", func() timerForm {
			f := editForm(running, nil, nil)
			f.invoiced = true
			return f
		}, fieldInvoiced, errInvoiceRunning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errs := validateTimerForm(c.form(), now)
			if errs[c.field] != c.want {
				t.Errorf("errs = %v, want %q on field %d", errs, c.want, c.field)
			}
			if len(errs) != 1 {
				t.Errorf("errs = %v, want only that one", errs)
			}
		})
	}
}

func TestValidateTimerForm_CountsEveryFieldAtOnce(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	f := newTimerForm(nil, nil)
	f.inputs[fieldStart].SetValue("soon")
	_, errs := validateTimerForm(f, now)
	if len(errs) != 2 || errs[fieldTask] != errTaskRequired || errs[fieldStart] != errTimeFormat {
		t.Errorf("errs = %v, want Task and Start", errs)
	}
	if FixingText(len(errs)) != "2 fields need fixing" || FixingText(1) != "1 field needs fixing" {
		t.Errorf("FixingText = %q / %q", FixingText(len(errs)), FixingText(1))
	}
}

func TestValidateTimerForm_ValidValues(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	f := newTimerForm(nil, nil)
	f.inputs[fieldTask].SetValue("Logo @Fieldnote Studio/Brand refresh")
	f.inputs[fieldNotes].SetValue(" Three directions ")
	f.inputs[fieldStart].SetValue("9:05 am")
	v, errs := validateTimerForm(f, now)
	if len(errs) != 0 {
		t.Fatalf("errs = %v, want none", errs)
	}
	if want := time.Date(2026, 12, 3, 9, 5, 0, 0, time.Local); !v.start.Equal(want) || v.end != nil {
		t.Errorf("start %v, end %v; want %v and running", v.start, v.end, want)
	}
	if v.task != "Logo" || v.clientName != "Fieldnote Studio" || v.projectName != "Brand refresh" || v.notes != "Three directions" {
		t.Errorf("values = %+v, want the quick add read and notes trimmed", v)
	}

	blank := newTimerForm(nil, nil)
	blank.inputs[fieldTask].SetValue("x")
	if v, _ := validateTimerForm(blank, now); !v.start.Equal(now) {
		t.Errorf("a blank Start = %v, want now (%v)", v.start, now)
	}
}

func TestParseFormTime(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	for in, want := range map[string]time.Time{
		"now":                now,
		"2026-12-02 17:30":   time.Date(2026, 12, 2, 17, 30, 0, 0, time.Local),
		"2026-12-02 5:30 PM": time.Date(2026, 12, 2, 17, 30, 0, 0, time.Local),
		"9:05 AM":            time.Date(2026, 12, 3, 9, 5, 0, 0, time.Local),
		"9:05am":             time.Date(2026, 12, 3, 9, 5, 0, 0, time.Local),
		"17:30":              time.Date(2026, 12, 3, 17, 30, 0, 0, time.Local),
		"3 pm":               time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local),
	} {
		got, ok := parseFormTime(in, now, now)
		if !ok || !got.Equal(want) {
			t.Errorf("parseFormTime(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	if _, ok := parseFormTime("half nine", now, now); ok {
		t.Error("parseFormTime should refuse text that isn't a time")
	}
}

// ── Saving ────────────────────────────────────────────────────────────────────

// newTimersOn is a Timers tab on d with a New timer form open.
func newTimersOn(t *testing.T, d *db.DB) TimersModel {
	t.Helper()
	clients, _ := d.ListClients()
	projects, _ := d.ListProjects(0)
	m := NewTimers(d)
	m.SetSize(100, 30)
	return m.handleOpenForm(openFormMsg{clients: clients, projects: projects})
}

func runCmd(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("want a cmd")
	}
	var out []tea.Msg
	var walk func(tea.Msg)
	walk = func(msg tea.Msg) {
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					walk(c())
				}
			}
			return
		}
		out = append(out, msg)
	}
	walk(cmd())
	return out
}

// The new-timer form keeps the notes typed for a brand-new entry, driven
// the way a person does it: n, type the task (placing it on a new client
// and project), tab to Notes, type, enter (ALI-3024). Typing's own
// commands (the cursor blink) aren't run; the form's are.
func TestNewTimerForm_KeysSaveNotesOnABrandNewEntry(t *testing.T) {
	m := startRaceTimers(t)
	m, cmd := m.Update(runeKey('n'))
	m = feed(m, cmd)
	if m.mode != timersModeNew {
		t.Fatalf("after n, mode = %v, want the new-timer form", m.mode)
	}
	press := func(k tea.KeyMsg) { m, _ = m.Update(k) }
	typeKeys := func(s string) {
		for _, r := range s {
			if r == ' ' {
				press(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			} else {
				press(runeKey(r))
			}
		}
	}
	typeKeys("Brand new @Globex/Site")
	if got := m.form.inputs[fieldTask].Value(); got != "Brand new @Globex/Site" {
		t.Fatalf("task field = %q after typing", got)
	}
	for i := 0; i < 10 && m.form.focusIdx != fieldNotes; i++ {
		press(tea.KeyMsg{Type: tea.KeyTab})
	}
	if m.form.focusIdx != fieldNotes {
		t.Fatal("tab never reached Notes")
	}
	typeKeys("typed for a new entry")
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = feed(m, cmd)
	if m.mode != timersModeList {
		t.Fatalf("after enter, mode = %v with errors %v; want the form submitted", m.mode, m.form.errs)
	}

	e, err := m.db.GetRunningEntry()
	if err != nil || e == nil {
		t.Fatalf("running entry = %+v, %v; want the new timer", e, err)
	}
	if e.Task != "Brand new" || e.Notes != "typed for a new entry" {
		t.Errorf("running entry = %+v, want \"Brand new\" with its notes", e)
	}
	if e.Project == nil || e.Project.Name != "Site" || e.Project.Client == nil || e.Project.Client.Name != "Globex" {
		t.Errorf("entry placed in %+v, want the new Globex › Site", e.Project)
	}
}

func TestSubmitForm_NewTimerSavesNotesAndSelectsIt(t *testing.T) {
	d := newTestDB(t)
	m := newTimersOn(t, d)
	m.form.inputs[fieldTask].SetValue("Logo explorations @Fieldnote Studio/Brand refresh")
	m.form.inputs[fieldNotes].SetValue("Three directions, one to keep.")

	got, cmd := m.submitForm(time.Now())
	if got.mode != timersModeList || len(got.form.errs) != 0 {
		t.Fatalf("mode %v, errs %v; want the list and no errors", got.mode, got.form.errs)
	}
	var started *timerStartedMsg
	status := ""
	for _, msg := range runCmd(t, cmd) {
		switch msg := msg.(type) {
		case timerStartedMsg:
			started = &msg
		case StatusMsg:
			status = string(msg)
		}
	}
	e, _ := d.GetRunningEntry()
	if e == nil || e.Task != "Logo explorations" || e.Notes != "Three directions, one to keep." {
		t.Fatalf("running entry = %+v, want the task with its notes", e)
	}
	if e.Project == nil || e.Project.Name != "Brand refresh" || e.Project.Client == nil || e.Project.Client.Name != "Fieldnote Studio" {
		t.Errorf("entry placed in %+v, want Fieldnote Studio › Brand refresh", e.Project)
	}
	if started == nil || started.id != e.ID {
		t.Errorf("timerStartedMsg = %+v, want the new entry's ID %d", started, e.ID)
	}
	if status != "Timer started" {
		t.Errorf("status = %q, want %q", status, "Timer started")
	}
}

func TestSubmitForm_PastStartStopsTheRunningTimerThere(t *testing.T) {
	d := newTestDB(t)
	now := time.Now()
	old, err := d.AddEntry(mustUncategorized(t, d), "Earlier", "", now.Add(-2*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := newTimersOn(t, d)
	start := now.Add(-30 * time.Minute).Truncate(time.Minute)
	m.form.inputs[fieldTask].SetValue("Later")
	m.form.inputs[fieldStart].SetValue(start.Format("2006-01-02 15:04"))
	_, cmd := m.submitForm(now)
	runCmd(t, cmd)

	entries, _ := d.ListEntries(0, "", "", true)
	for _, e := range entries {
		if e.ID == old.ID && (e.EndTime == nil || !e.EndTime.Equal(start)) {
			t.Errorf("the running timer ended at %v, want the new start %v", e.EndTime, start)
		}
	}
	if r, _ := d.GetRunningEntry(); r == nil || r.Task != "Later" || !r.StartTime.Equal(start) {
		t.Errorf("running = %+v, want Later from %v", r, start)
	}
}

func mustUncategorized(t *testing.T, d *db.DB) int64 {
	t.Helper()
	id, err := d.EnsureUncategorizedProject()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSubmitForm_StartBeforeTheRunningTimerIsAStartError(t *testing.T) {
	d := newTestDB(t)
	now := time.Now()
	if _, err := d.AddEntry(mustUncategorized(t, d), "Running", "", now.Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	m := newTimersOn(t, d)
	m.form.inputs[fieldTask].SetValue("Too early @Brand New Co")
	m.form.inputs[fieldStart].SetValue(now.Add(-2 * time.Hour).Format("2006-01-02 15:04"))

	got, cmd := m.submitForm(now)
	if cmd != nil || got.mode != timersModeNew {
		t.Fatalf("mode %v, cmd %v; want the form kept open and nothing run", got.mode, cmd)
	}
	if got.form.errs[fieldStart] != errRunningLater || got.FieldErrors() != 1 {
		t.Errorf("errs = %v, want %q on Start", got.form.errs, errRunningLater)
	}
	clients, _ := d.ListClients()
	for _, c := range clients {
		if c.Name == "Brand New Co" {
			t.Error("a refused start created its client")
		}
	}
}

func TestSubmitForm_StartAndEndAddAFinishedEntry(t *testing.T) {
	d := newTestDB(t)
	now := time.Now()
	running, err := d.AddEntry(mustUncategorized(t, d), "Running", "", now.Add(-time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := newTimersOn(t, d)
	start, end := now.Add(-5*time.Hour).Truncate(time.Minute), now.Add(-4*time.Hour).Truncate(time.Minute)
	m.form.inputs[fieldTask].SetValue("Call")
	m.form.inputs[fieldStart].SetValue(start.Format("2006-01-02 15:04"))
	m.form.inputs[fieldEnd].SetValue(end.Format("2006-01-02 15:04"))
	_, cmd := m.submitForm(now)
	status := ""
	for _, msg := range runCmd(t, cmd) {
		if s, ok := msg.(StatusMsg); ok {
			status = string(s)
		}
	}
	if status != "Entry added" {
		t.Errorf("status = %q, want %q", status, "Entry added")
	}
	if r, _ := d.GetRunningEntry(); r == nil || r.ID != running.ID {
		t.Errorf("running = %+v, want the earlier timer left running", r)
	}
}

func TestSubmitForm_InvalidFormTouchesNothing(t *testing.T) {
	d := newTestDB(t)
	m := newTimersOn(t, d)
	got, cmd := m.submitForm(time.Now())
	if cmd != nil || got.mode != timersModeNew || got.form.errs[fieldTask] != errTaskRequired {
		t.Errorf("mode %v, cmd %v, errs %v; want the form open with Task's error", got.mode, cmd, got.form.errs)
	}
	if entries, _ := d.ListEntries(0, "", "", true); len(entries) != 0 {
		t.Errorf("entries = %v, want none", entries)
	}
}

func TestSubmitForm_DBErrorGoesToTheStatusLine(t *testing.T) {
	d := newTestDB(t)
	m := newTimersOn(t, d)
	m.form.inputs[fieldTask].SetValue("Do work")
	d.Close()
	got, cmd := m.submitForm(time.Now())
	if got.mode != timersModeNew {
		t.Errorf("mode = %v, want the form kept open", got.mode)
	}
	if msgs := runCmd(t, cmd); len(msgs) != 1 {
		t.Errorf("msgs = %v, want one ErrMsg", msgs)
	} else if _, ok := msgs[0].(ErrMsg); !ok {
		t.Errorf("msg = %T, want ErrMsg", msgs[0])
	}
}

func TestSubmitForm_EditSavesTimesAndBilling(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	p, _ := d.CreateProject(c.ID, "Web")
	now := time.Now()
	e, err := d.AddEntry(p.ID, "original", "", now.Add(-3*time.Hour), ptrTime(now.Add(-2*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	m := NewTimers(d)
	m.SetSize(100, 30)
	m = m.setEntries(mustLoadEntries(d), e.ID)
	m = m.handleOpenForm(openFormMsg{entryID: e.ID})
	if m.mode != timersModeEdit || !m.form.canDelete {
		t.Fatalf("mode %v, canDelete %v; want Edit entry with Delete entry", m.mode, m.form.canDelete)
	}
	start := now.Add(-4 * time.Hour).Truncate(time.Minute)
	m.form.inputs[fieldTask].SetValue("Updated task")
	m.form.inputs[fieldStart].SetValue(start.Format("2006-01-02 15:04"))
	m.form.invoiced, m.form.paid = true, true

	got, cmd := m.submitForm(now)
	if got.mode != timersModeList {
		t.Fatalf("mode = %v, errs = %v", got.mode, got.form.errs)
	}
	runCmd(t, cmd)
	entries, _ := d.ListEntries(0, "", "", true)
	if len(entries) != 1 || entries[0].Task != "Updated task" || !entries[0].StartTime.Equal(start) || !entries[0].Invoiced || !entries[0].Paid {
		t.Errorf("entry after edit = %+v, want the new task, start and billing", entries[0])
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// storedEntry is entry id as the database has it.
func storedEntry(t *testing.T, d *db.DB, id int64) *model.Entry {
	t.Helper()
	entries, _ := d.ListEntries(0, "", "", true)
	for _, e := range entries {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// editValues opens Edit entry on the stored entry id and reads it.
func editValues(t *testing.T, d *db.DB, id int64, change func(*timerForm)) (timerForm, timerFormValues) {
	t.Helper()
	f := editForm(storedEntry(t, d, id), nil, nil)
	if change != nil {
		change(&f)
	}
	v, errs := validateTimerForm(f, time.Now())
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	return f, v
}

func TestSaveEditEntry_WriteError(t *testing.T) {
	d := newTestDB(t)
	e, _ := d.AddEntry(mustUncategorized(t, d), "t", "", time.Now().Add(-time.Hour), nil)
	_, v := editValues(t, d, e.ID, nil)
	v.projectID = 99999 // the foreign key fails
	if err := saveEditEntry(d, e.ID, v); err == nil || errors.Is(err, errEditStale) || errors.Is(err, errEditGone) {
		t.Errorf("err = %v, want the write's error", err)
	}
}

func TestSaveEditEntry_GoneEntryCreatesNothing(t *testing.T) {
	d := newTestDB(t)
	e, _ := d.AddEntry(mustUncategorized(t, d), "t", "", time.Now().Add(-time.Hour), nil)
	_, v := editValues(t, d, e.ID, func(f *timerForm) { f.inputs[fieldClient].SetValue("Brand New Co") })
	if err := d.DeleteEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	if err := saveEditEntry(d, e.ID, v); !errors.Is(err, errEditGone) {
		t.Errorf("err = %v, want %v", err, errEditGone)
	}
	clients, _ := d.ListClients()
	for _, c := range clients {
		if c.Name == "Brand New Co" {
			t.Error("a save for a gone entry created its client")
		}
	}
}

// editOpen is the Timers tab with Edit entry open on e.
func editOpen(t *testing.T, d *db.DB, e *model.Entry) TimersModel {
	t.Helper()
	m := NewTimers(d)
	m.SetSize(100, 30)
	m = m.setEntries(mustLoadEntries(d), e.ID)
	return m.handleOpenForm(openFormMsg{entryID: e.ID})
}

// Changes made elsewhere while Edit entry is open (the bar stops the
// timer, the CLI marks it invoiced) stand: the save writes only what the
// user changed, so it can't restart the timer or clear the flag.
func TestSubmitForm_EditKeepsChangesMadeElsewhere(t *testing.T) {
	d := newTestDB(t)
	e, _ := d.AddEntry(mustUncategorized(t, d), "Running", "", time.Now().Add(-time.Hour), nil)
	m := editOpen(t, d, e)
	if err := d.StopEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	s := storedEntry(t, d, e.ID)
	s.Invoiced = true
	if err := d.UpdateEntry(s); err != nil {
		t.Fatal(err)
	}
	m.form.inputs[fieldTask].SetValue("Renamed")
	got, cmd := m.submitForm(time.Now())
	if got.mode != timersModeList || cmd == nil {
		t.Fatalf("mode %v, errs %v, formErr %q; want it saved", got.mode, got.form.errs, got.form.formErr)
	}
	if s := storedEntry(t, d, e.ID); s.Task != "Renamed" || s.IsRunning() || !s.Invoiced {
		t.Errorf("stored = %+v, want renamed, still stopped and still invoiced", s)
	}
}

// When a field the user changed was also changed elsewhere, the save
// refuses and the form says so.
func TestSubmitForm_EditRefusesAConflictingChange(t *testing.T) {
	d := newTestDB(t)
	start := time.Now().Add(-time.Hour)
	e, _ := d.AddEntry(mustUncategorized(t, d), "Running", "", start, nil)
	m := editOpen(t, d, e)
	if err := d.StopEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	m.form.inputs[fieldEnd].SetValue(start.Add(30 * time.Minute).Format("2006-01-02 15:04"))
	got, cmd := m.submitForm(time.Now())
	if got.mode != timersModeEdit || cmd != nil {
		t.Fatalf("mode %v, cmd %v; want the form kept open and nothing run", got.mode, cmd)
	}
	if !strings.Contains(plain(got.View()), "✕ This entry changed elsewhere — reopen it to edit") {
		t.Errorf("want the form error above the buttons:\n%s", plain(got.View()))
	}
	if s := storedEntry(t, d, e.ID); s.EndTime == nil || s.EndTime.Equal(start.Add(30*time.Minute).Truncate(time.Minute)) {
		t.Errorf("stored end = %v, want the bar's stop kept", s.EndTime)
	}
}

func TestEditEntry_ClosesWhenItsEntryIsGone(t *testing.T) {
	m, _, e := confirmTimers(t)
	m = m.handleOpenForm(openFormMsg{entryID: e.ID})
	var rest []*model.Entry
	for _, x := range m.entries {
		if x.ID != e.ID {
			rest = append(rest, x)
		}
	}
	got, cmd := m.Update(timerEntriesMsg(rest))
	if got.mode != timersModeList {
		t.Errorf("mode = %v, want Edit entry closed", got.mode)
	}
	if msgs := runCmd(t, cmd); len(msgs) != 1 || msgs[0] != ErrMsg(errEntryGone) {
		t.Errorf("msgs = %v, want %q", msgs, errEntryGone)
	}
}

func TestStartCmd_UsesOneWriteAndSelectsTheNewEntry(t *testing.T) {
	d := newTestDB(t)
	pid := mustUncategorized(t, d)
	old, _ := d.AddEntry(pid, "Old", "", time.Now().Add(-time.Hour), nil)
	m := NewTimers(d)
	var started *timerStartedMsg
	for _, msg := range runCmd(t, m.startCmd(pid, "Resumed")) {
		if s, ok := msg.(timerStartedMsg); ok {
			started = &s
		}
	}
	r, _ := d.GetRunningEntry()
	if r == nil || r.Task != "Resumed" || started == nil || started.id != r.ID {
		t.Fatalf("running %+v, started %+v; want Resumed running and selected", r, started)
	}
	entries, _ := d.ListEntries(0, "", "", true)
	for _, e := range entries {
		if e.ID == old.ID && (e.EndTime == nil || !e.EndTime.Equal(r.StartTime)) {
			t.Errorf("the old timer ended at %v, want the new start %v", e.EndTime, r.StartTime)
		}
	}
}

// ── Delete confirm ────────────────────────────────────────────────────────────

func confirmTimers(t *testing.T) (TimersModel, *db.DB, *model.Entry) {
	t.Helper()
	d := newTestDB(t)
	pid := mustUncategorized(t, d)
	now := time.Now()
	e, _ := d.AddEntry(pid, "Logo explorations", "", now.Add(-3*time.Hour), ptrTime(now.Add(-90*time.Minute)))
	if _, err := d.AddEntry(pid, "Other", "", now.Add(-5*time.Hour), ptrTime(now.Add(-4*time.Hour))); err != nil {
		t.Fatal(err)
	}
	m := NewTimers(d)
	m.SetSize(100, 30)
	m = m.setEntries(mustLoadEntries(d), e.ID)
	return m, d, e
}

func TestConfirm_KeepItHasTheFocusFirst(t *testing.T) {
	m, d, _ := confirmTimers(t)
	m, _ = m.updateList(runeKey('d'))
	if m.mode != timersModeConfirmDelete || m.deleteFocused {
		t.Fatalf("mode %v, deleteFocused %v; want the confirm with Keep it focused", m.mode, m.deleteFocused)
	}
	got, cmd := m.updateConfirm(keyEnter)
	if got.mode != timersModeList || cmd != nil {
		t.Errorf("enter on Keep it: mode %v, cmd %v; want the list and nothing deleted", got.mode, cmd)
	}
	if entries, _ := d.ListEntries(0, "", "", true); len(entries) != 2 {
		t.Errorf("entries = %d, want 2", len(entries))
	}
}

func TestConfirm_TabThenEnterDeletesTheNamedEntry(t *testing.T) {
	m, d, e := confirmTimers(t)
	m, _ = m.updateList(runeKey('d'))
	m.cursor = 1 // a reload moving the cursor mustn't change what's deleted
	m, _ = m.updateConfirm(keyTab)
	if !m.deleteFocused {
		t.Fatal("tab should focus Delete")
	}
	_, cmd := m.updateConfirm(keyEnter)
	runCmd(t, cmd)
	entries, _ := d.ListEntries(0, "", "", true)
	if len(entries) != 1 || entries[0].ID == e.ID {
		t.Errorf("entries = %+v, want only the other entry left", entries)
	}
}

func TestConfirm_YDeletesAndOtherKeysDoNothing(t *testing.T) {
	m, d, _ := confirmTimers(t)
	m, _ = m.updateList(runeKey('d'))
	if got, cmd := m.updateConfirm(runeKey('x')); got.mode != timersModeConfirmDelete || cmd != nil {
		t.Errorf("x: mode %v, cmd %v; want nothing to happen", got.mode, cmd)
	}
	_, cmd := m.updateConfirm(runeKey('y'))
	runCmd(t, cmd)
	if entries, _ := d.ListEntries(0, "", "", true); len(entries) != 1 {
		t.Errorf("entries = %d, want 1 after y", len(entries))
	}
}

func TestConfirm_FromTheEditFormKeepGoesBackToIt(t *testing.T) {
	m, _, e := confirmTimers(t)
	m = m.handleOpenForm(openFormMsg{entryID: e.ID})
	m.form.focusField(fieldDelete)
	m, _ = m.updateForm(keyEnter)
	if m.mode != timersModeConfirmDelete || m.deleteID != e.ID || !m.deleteFromForm {
		t.Fatalf("mode %v, deleteID %d; want the confirm for entry %d", m.mode, m.deleteID, e.ID)
	}
	m, _ = m.updateConfirm(keyEsc)
	if m.mode != timersModeEdit {
		t.Errorf("esc from the form's confirm: mode %v, want back to Edit entry", m.mode)
	}
}

// ── Views ─────────────────────────────────────────────────────────────────────

func TestView_NewTimerModalOverTheDimmedList(t *testing.T) {
	m := boardTimers(140, 36)
	m = m.handleOpenForm(openFormMsg{})
	forceTrueColor(t)
	out := m.viewAt(time.Now())
	text := plain(out)
	for _, want := range []string{"╭─ New timer ─", "Task", "Client", "Project", "Notes", "Start", "End", "Save & start", "Cancel", "tab next · esc close", "or a past time like 9:05 AM, with an End"} {
		if !strings.Contains(text, want) {
			t.Errorf("New timer modal is missing %q:\n%s", want, text)
		}
	}
	// The screen behind is plain text in backdrop.
	// (Within a step: the terminal profile rounds the colour.)
	if got := activeForegroundAt(out, "NOW TRACKING"); !nearRGB(got, rgb(cBackdrop)) {
		t.Errorf("text behind the modal is in %q, want backdrop %q", got, rgb(cBackdrop))
	}
	lines := strings.Split(out, "\n")
	if len(lines) != m.innerHeight() {
		t.Errorf("view is %d rows, want %d", len(lines), m.innerHeight())
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != m.innerWidth() {
			t.Errorf("line %d is %d cells, want %d", i, w, m.innerWidth())
		}
	}
}

func TestView_FocusedFieldHasTheCursorMark(t *testing.T) {
	m := boardTimers(140, 36).handleOpenForm(openFormMsg{})
	m.form.focusField(fieldClient)
	for _, l := range strings.Split(plain(m.View()), "\n") {
		if strings.Contains(l, "Task") && strings.Contains(l, theme.GlyphCursor) {
			t.Errorf("unfocused Task has the mark: %q", l)
		}
		if strings.Contains(l, "Client") && !strings.Contains(l, "Client     "+theme.GlyphCursor) {
			t.Errorf("focused Client should have the mark after its label: %q", l)
		}
	}
}

func TestView_EditEntryErrorSitsUnderItsField(t *testing.T) {
	m := boardTimers(140, 36)
	e := m.selectedEntry()
	m = m.handleOpenForm(openFormMsg{entryID: e.ID})
	m.form.inputs[fieldEnd].SetValue(e.StartTime.Add(-30 * time.Minute).Format("2006-01-02 15:04"))
	m, _ = m.submitForm(time.Now())
	if m.FieldErrors() != 1 {
		t.Fatalf("FieldErrors() = %d, want 1", m.FieldErrors())
	}
	lines := strings.Split(plain(m.View()), "\n")
	found := false
	for i, l := range lines[:len(lines)-1] {
		if strings.Contains(l, "│   End ") && strings.Contains(lines[i+1], "✕ "+errEndBeforeStart) {
			found = true
		}
	}
	if !found {
		t.Errorf("want %q under End:\n%s", "✕ "+errEndBeforeStart, strings.Join(lines, "\n"))
	}
	for _, want := range []string{"Edit entry", "Billing", "[ ] Invoiced", "[ ] Paid", "space toggles", "Delete entry"} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("Edit entry is missing %q", want)
		}
	}
}

func TestView_SuggestionsBox(t *testing.T) {
	clients := []*model.Client{mkClient(1, "Harbor & Pine", 120)}
	m := boardTimers(140, 36).handleOpenForm(openFormMsg{clients: clients})
	updateTimerFormFields(&m.form, keyTab)
	typeInto(&m.form, "Harb")
	text := plain(m.View())
	// The selected row has the cursor glyph, not only its colour.
	for _, want := range []string{"│" + theme.GlyphCursor + " Harbor & Pine", "│  + Create “Harb”", "↑↓ choose · enter pick"} {
		if !strings.Contains(text, want) {
			t.Errorf("suggestions are missing %q:\n%s", want, text)
		}
	}
}

func TestView_DeleteConfirmNamesTheEntryWithItsTime(t *testing.T) {
	m := boardTimers(140, 36)
	e := m.selectedEntry()
	m, _ = m.updateList(runeKey('d'))
	text := plain(m.View())
	detail := e.StartTime.Local().Format("Mon Jan 2") + " · " + entryTimes(e, "–")
	for _, want := range []string{"╭─ Delete entry? ─", "“" + e.Task + "”", detail, "This can’t be undone.", "Delete", "Keep it", "y / esc"} {
		if !strings.Contains(text, want) {
			t.Errorf("delete confirm is missing %q:\n%s", want, text)
		}
	}
}

// At the smallest terminal (64×22) the modal drops its spacing to fit, and still
// shows every field and the buttons.
func TestView_ModalFitsTheSmallestTerminal(t *testing.T) {
	m := boardTimers(64, 18) // a 64×22 terminal
	e := m.selectedEntry()
	m = m.handleOpenForm(openFormMsg{entryID: e.ID})
	m.form.inputs[fieldEnd].SetValue("not a time")
	m, _ = m.submitForm(time.Now())
	text := plain(m.View())
	lines := strings.Split(text, "\n")
	if len(lines) != m.innerHeight() {
		t.Errorf("view is %d rows, want %d", len(lines), m.innerHeight())
	}
	for _, want := range []string{"Edit entry", "Task", "Client", "Project", "Start", "End", "✕ Use a time like 9:05 AM or", "  09:05.", "Notes", "Billing", "Save", "Cancel", "╰"} {
		if !strings.Contains(text, want) {
			t.Errorf("64×22 modal is missing %q:\n%s", want, text)
		}
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != m.innerWidth() {
			t.Errorf("line %d is %d cells, want %d", i, w, m.innerWidth())
		}
	}
}

func TestView_ModalHasNoUnstyledCells(t *testing.T) {
	m := boardTimers(140, 36)
	e := m.selectedEntry()
	m = m.handleOpenForm(openFormMsg{entryID: e.ID})
	var got string
	if n := unstyledCellCount(t, func() string { got = m.View(); return got }); n > 0 {
		t.Errorf("the Edit entry modal has %d unstyled cell(s):\n%s", n, got)
	}
	m.form.errs = fieldErrors{fieldEnd: errEndBeforeStart}
	if n := unstyledCellCount(t, func() string { got = m.View(); return got }); n > 0 {
		t.Errorf("the modal with an error has %d unstyled cell(s):\n%s", n, got)
	}
}

// A form opened before a theme switch draws its fields in the new bg_alt:
// the input styles are set at every render, not when the form opened.
func TestStripInput_PicksUpLiveThemeChange(t *testing.T) {
	pal := theme.Default
	pal.BgAlt = "#010101"
	withTestPalette(t, pal)
	f := newTimerForm(nil, nil)
	f.focusField(fieldClient) // no cursor in Task's placeholder
	forceTrueColor(t)
	if got := activeBackgroundAt(stripInput(f.inputs[fieldTask], 40), "hat you're working on"); got != "1;1;1" {
		t.Fatalf("before: placeholder background = %q, want 1;1;1", got)
	}
	pal.BgAlt = "#020202"
	withTestPalette(t, pal)
	if got := activeBackgroundAt(stripInput(f.inputs[fieldTask], 40), "hat you're working on"); got != "2;2;2" {
		t.Errorf("after: placeholder background = %q, want 2;2;2", got)
	}
}

func TestView_FirstRunHelpAndModal(t *testing.T) {
	m := TimersModel{width: 140, height: 36, loaded: true}
	// The copy says clients are created as you type, so the key line
	// doesn't send you to the Clients tab first.
	if h := m.Help(); len(h) != 1 || h[0] != (Hotkey{"n", "new timer"}) {
		t.Errorf("first-run Help() = %v, want only n new timer", h)
	}
	m = m.handleOpenForm(openFormMsg{})
	if text := plain(m.View()); !strings.Contains(text, "New timer") || !strings.Contains(text, "Press") {
		t.Errorf("New timer on the first-run screen should sit over it:\n%s", text)
	}
}

var fgColorRE = regexp.MustCompile(`(?:^|;)38;2;(\d+;\d+;\d+)`)

// activeForegroundAt is activeBackgroundAt for the foreground.
func activeForegroundAt(s, needle string) string {
	fg := ""
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if loc := csiRE.FindStringSubmatchIndex(s[i:]); loc != nil && loc[0] == 0 {
				params, final := s[i+loc[2]:i+loc[3]], s[i+loc[4]:i+loc[5]]
				if final == "m" {
					if params == "" || params == "0" {
						fg = ""
					} else if m := fgColorRE.FindStringSubmatch(params); m != nil {
						fg = m[1]
					}
				}
				i += loc[1]
				continue
			}
		}
		if strings.HasPrefix(s[i:], needle) {
			return fg
		}
		i++
	}
	return ""
}

// nearRGB reports whether two "r;g;b" values are within one step.
func nearRGB(a, b string) bool {
	pa, pb := strings.Split(a, ";"), strings.Split(b, ";")
	if len(pa) != 3 || len(pb) != 3 {
		return false
	}
	for i := range pa {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x-y > 1 || y-x > 1 {
			return false
		}
	}
	return true
}

// rgb is a hex colour as "r;g;b".
func rgb(c lipgloss.Color) string {
	v, _ := strconv.ParseUint(strings.TrimPrefix(string(c), "#"), 16, 32)
	return fmt.Sprintf("%d;%d;%d", v>>16&0xff, v>>8&0xff, v&0xff)
}

// ── PR #15 review, round 1 ────────────────────────────────────────────────────

func TestOpenForm_GoneEntryLeavesTheListAndSaysSo(t *testing.T) {
	m, _, _ := confirmTimers(t)
	got, cmd := m.Update(openFormMsg{entryID: 999})
	if got.mode != timersModeList {
		t.Errorf("mode = %v, want the list kept", got.mode)
	}
	if msgs := runCmd(t, cmd); len(msgs) != 1 || msgs[0] != ErrMsg(errEntryGone) {
		t.Errorf("msgs = %v, want %q", msgs, errEntryGone)
	}
}

func TestConfirm_EntryGoneClosesIt(t *testing.T) {
	m, _, e := confirmTimers(t)
	m, _ = m.updateList(runeKey('d'))
	var rest []*model.Entry
	for _, x := range m.entries {
		if x.ID != e.ID {
			rest = append(rest, x)
		}
	}
	got, cmd := m.Update(timerEntriesMsg(rest))
	if got.mode != timersModeList {
		t.Errorf("mode = %v, want the list once the entry is gone", got.mode)
	}
	if msgs := runCmd(t, cmd); len(msgs) != 1 || msgs[0] != ErrMsg(errEntryGone) {
		t.Errorf("msgs = %v, want %q", msgs, errEntryGone)
	}
}

func manyClients() []*model.Client {
	var cs []*model.Client
	for i := 1; i <= 6; i++ {
		cs = append(cs, mkClient(int64(10+i), fmt.Sprintf("Harbor %d", i), 0))
	}
	return cs
}

// At 64×22, Edit entry with three errors and six client suggestions still
// shows its buttons and bottom border, and its top edge doesn't move as
// the suggestions open.
func TestView_SuggestionsKeepTheModalStillAndWhole(t *testing.T) {
	m := boardTimers(64, 18)
	e := m.selectedEntry()
	m = m.handleOpenForm(openFormMsg{entryID: e.ID, clients: manyClients()})
	m.form.inputs[fieldTask].SetValue("")
	m.form.inputs[fieldStart].SetValue("soon")
	m.form.inputs[fieldEnd].SetValue("later")
	m, _ = m.submitForm(time.Now())
	if m.FieldErrors() != 3 {
		t.Fatalf("FieldErrors() = %d, want 3", m.FieldErrors())
	}
	m.form.focusField(fieldClient)
	m.form.inputs[fieldClient].SetValue("")
	top := func(view string) int {
		for i, l := range strings.Split(view, "\n") {
			if strings.Contains(l, "╭─ Edit entry") {
				return i
			}
		}
		return -1
	}
	closed := plain(m.View())
	typeInto(&m.form, "Har")
	open := plain(m.View())
	if !strings.Contains(open, "Harbor 1") {
		t.Fatalf("want the suggestions open:\n%s", open)
	}
	if top(open) != top(closed) || top(open) < 0 {
		t.Errorf("the top edge moved from row %d to %d as suggestions opened:\n%s\n%s", top(closed), top(open), closed, open)
	}
	if lines := strings.Split(open, "\n"); len(lines) != m.innerHeight() {
		t.Errorf("view is %d rows, want %d", len(lines), m.innerHeight())
	}
	for _, want := range []string{"Save", "Cancel", "Delete entry", "╰────"} {
		if !strings.Contains(open, want) {
			t.Errorf("with suggestions open the modal lost %q:\n%s", want, open)
		}
	}
}

func TestTimerForm_TabKeepsAPartlyTypedNameAndArrowsChoose(t *testing.T) {
	c := mkClient(4, "Fieldnote Studio", 95)
	f := newTimerForm([]*model.Client{c, mkClient(5, "Fieldwork", 0)}, nil)
	f.focusField(fieldClient)
	typeInto(&f, "Fieldnote")
	updateTimerFormFields(&f, keyTab)
	if got := f.inputs[fieldClient].Value(); got != "Fieldnote" || f.clientID != 0 {
		t.Errorf("tab after typing Fieldnote: Client %q (id %d), want the typed name kept for a new client", got, f.clientID)
	}

	g := newTimerForm([]*model.Client{c, mkClient(5, "Fieldwork", 0)}, nil)
	g.focusField(fieldClient)
	typeInto(&g, "Field")
	updateTimerFormFields(&g, keyDown)
	if g.clientSel != 1 {
		t.Fatalf("clientSel after down = %d, want 1", g.clientSel)
	}
	typeInto(&g, "w")
	if g.clientSel != 0 {
		t.Errorf("clientSel after typing = %d, want it reset to 0", g.clientSel)
	}
	updateTimerFormFields(&g, keyDown)
	updateTimerFormFields(&g, keyUp)
	updateTimerFormFields(&g, keyTab)
	if g.clientID != 5 || g.inputs[fieldClient].Value() != "Fieldwork" {
		t.Errorf("tab after the arrows chose: Client %q (id %d), want Fieldwork", g.inputs[fieldClient].Value(), g.clientID)
	}
}

func TestSaveEditEntry_BlankClientAndProjectIsUncategorized(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	p, _ := d.CreateProject(c.ID, "Web")
	start := time.Now().Add(-2 * time.Hour)
	e, _ := d.AddEntry(p.ID, "t", "", start, ptrTime(start.Add(time.Hour)))
	_, v := editValues(t, d, e.ID, func(f *timerForm) {
		f.inputs[fieldClient].SetValue("")
		f.inputs[fieldProject].SetValue("")
		f.clientID, f.projectID = 0, 0
	})
	if err := saveEditEntry(d, e.ID, v); err != nil {
		t.Fatal(err)
	}
	if uncategorized := mustUncategorized(t, d); storedEntry(t, d, e.ID).ProjectID != uncategorized {
		t.Errorf("project = %d, want the uncategorized project %d", storedEntry(t, d, e.ID).ProjectID, uncategorized)
	}
}

func TestTimerForm_SameProjectNameUnderTwoClients(t *testing.T) {
	acme, beta := mkClient(1, "Acme", 0), mkClient(2, "Beta", 0)
	web1, web2, app := mkProject(1, "Website", acme), mkProject(2, "Website", beta), mkProject(3, "App", beta)
	web1.ClientID, web2.ClientID, app.ClientID = 1, 2, 2

	f := newTimerForm([]*model.Client{acme, beta}, []*model.Project{web1, web2, app})
	f.focusField(fieldProject)
	typeInto(&f, "website")
	updateTimerFormFields(&f, keyTab)
	if f.projectID != 0 || f.clientID != 0 || f.inputs[fieldProject].Value() != "website" {
		t.Errorf("tab with two Websites: project %d, client %d, Project %q; want the text left as typed", f.projectID, f.clientID, f.inputs[fieldProject].Value())
	}
	if text := ansi.Strip(strings.Join(f.view(140, 36, "Save & start"), "\n")); !strings.Contains(text, "2 clients have website — pick one") {
		t.Errorf("want the pick-one hint under Project:\n%s", text)
	}

	g := newTimerForm([]*model.Client{acme, beta}, []*model.Project{web1, web2, app})
	g.focusField(fieldProject)
	typeInto(&g, "app")
	updateTimerFormFields(&g, keyTab)
	if g.projectID != 3 || g.clientID != 2 {
		t.Errorf("tab with one App: project %d, client %d; want App under Beta", g.projectID, g.clientID)
	}
}

// A new timer from 23:30 to 00:15, typed as bare times at 00:20.
func TestValidateTimerForm_NewTimerAcrossMidnight(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 20, 0, 0, time.Local)
	f := newTimerForm(nil, nil)
	f.inputs[fieldTask].SetValue("Late fix")
	f.inputs[fieldStart].SetValue("23:30")
	f.inputs[fieldEnd].SetValue("00:15")
	v, errs := validateTimerForm(f, now)
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	if want := time.Date(2026, 12, 3, 23, 30, 0, 0, time.Local); !v.start.Equal(want) {
		t.Errorf("start = %v, want %v", v.start, want)
	}
	if want := time.Date(2026, 12, 4, 0, 15, 0, 0, time.Local); v.end == nil || !v.end.Equal(want) {
		t.Errorf("end = %v, want %v", v.end, want)
	}
	// The checks still apply: an End after now is still in the future.
	f.inputs[fieldEnd].SetValue("00:30")
	if _, errs := validateTimerForm(f, now); errs[fieldEnd] != errEndFuture {
		t.Errorf("End 00:30 at 00:20: errs = %v, want %q", errs, errEndFuture)
	}
}

func TestValidateTimerForm_TypedEndInAKeptStartsMinute(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	p := mkProject(1, "Web", mkClient(1, "Acme", 0))
	e := mkEntry(7, p, "Logo", time.Date(2026, 12, 3, 9, 5, 40, 0, time.Local), 60)
	f := editForm(e, nil, nil)
	f.inputs[fieldEnd].SetValue("09:05")
	v, errs := validateTimerForm(f, now)
	if len(errs) != 0 {
		t.Fatalf("errs = %v, want none for an End in the Start's minute", errs)
	}
	if v.end == nil || !v.end.Equal(v.start) || !v.start.Equal(e.StartTime) {
		t.Errorf("start %v, end %v; want a zero-length entry at %v", v.start, v.end, e.StartTime)
	}
	f.inputs[fieldEnd].SetValue("09:04")
	if _, errs := validateTimerForm(f, now); errs[fieldEnd] != errEndBeforeStart {
		t.Errorf("End a minute earlier: errs = %v, want %q", errs, errEndBeforeStart)
	}
}

func TestValidateTimerForm_EditTimes(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	p := mkProject(1, "Web", mkClient(1, "Acme", 0))
	old := mkEntry(7, p, "Logo", time.Date(2026, 11, 20, 10, 0, 37, 0, time.Local), 60)

	t.Run("a bare time is on the entry's own day", func(t *testing.T) {
		f := editForm(old, nil, nil)
		f.inputs[fieldStart].SetValue("9:30")
		f.inputs[fieldEnd].SetValue("11:15 AM")
		v, errs := validateTimerForm(f, now)
		if len(errs) != 0 {
			t.Fatalf("errs = %v", errs)
		}
		if want := time.Date(2026, 11, 20, 9, 30, 0, 0, time.Local); !v.start.Equal(want) {
			t.Errorf("start = %v, want %v", v.start, want)
		}
		if want := time.Date(2026, 11, 20, 11, 15, 0, 0, time.Local); v.end == nil || !v.end.Equal(want) {
			t.Errorf("end = %v, want %v", v.end, want)
		}
	})

	t.Run("untouched times keep their seconds", func(t *testing.T) {
		f := editForm(old, nil, nil)
		f.inputs[fieldTask].SetValue("Logo, round two")
		v, errs := validateTimerForm(f, now)
		if len(errs) != 0 {
			t.Fatalf("errs = %v", errs)
		}
		if !v.start.Equal(old.StartTime) || v.end == nil || !v.end.Equal(*old.EndTime) {
			t.Errorf("start %v, end %v; want the stored %v and %v", v.start, v.end, old.StartTime, *old.EndTime)
		}
	})

	t.Run("a stopped entry with End cleared is only an End error", func(t *testing.T) {
		f := editForm(old, nil, nil)
		f.invoiced = true
		f.inputs[fieldEnd].SetValue("")
		_, errs := validateTimerForm(f, now)
		if len(errs) != 1 || errs[fieldEnd] != errEndRequired {
			t.Errorf("errs = %v, want only %q on End", errs, errEndRequired)
		}
	})
}

// The welcome screen waits for a load that succeeded with no entries: not
// before the first load, and not after a failed one.
func TestFirstRun_OnlyAfterASuccessfulEmptyLoad(t *testing.T) {
	m := TimersModel{width: 140, height: 36}
	if strings.Contains(plain(m.View()), "Nothing tracked yet") {
		t.Error("the welcome screen showed before the first load")
	}
	m, _ = m.Update(ErrMsg("load entries: disk on fire"))
	if strings.Contains(plain(m.View()), "Nothing tracked yet") {
		t.Error("the welcome screen showed after a failed load")
	}
	m, _ = m.Update(timerEntriesMsg(nil))
	if !strings.Contains(plain(m.View()), "Nothing tracked yet") {
		t.Errorf("want the welcome screen after an empty load:\n%s", plain(m.View()))
	}
}

func TestReloads_AFailedLoadIsAnError(t *testing.T) {
	d := newTestDB(t)
	d.Close()
	for name, cmd := range map[string]tea.Cmd{"entries": loadTimerEntriesCmd(d), "started": loadStartedCmd(d, 1)} {
		if _, ok := cmd().(ErrMsg); !ok {
			t.Errorf("%s: a failed load should be an ErrMsg", name)
		}
	}
}

func twoWebsites() ([]*model.Client, []*model.Project) {
	acme, beta := mkClient(1, "Acme", 0), mkClient(2, "Beta", 0)
	web1, web2 := mkProject(1, "Website", acme), mkProject(2, "Website", beta)
	web1.ClientID, web2.ClientID = 1, 2
	return []*model.Client{acme, beta}, []*model.Project{web1, web2}
}

// With Client blank, a project name two clients have can't be saved: it
// would land under whichever came first.
func TestValidateTimerForm_AmbiguousProjectNeedsAClient(t *testing.T) {
	clients, projects := twoWebsites()
	f := newTimerForm(clients, projects)
	f.inputs[fieldTask].SetValue("Hero")
	f.focusField(fieldProject)
	typeInto(&f, "Website")
	_, errs := validateTimerForm(f, time.Now())
	if errs[fieldProject] != errPickProjectClient {
		t.Errorf("errs = %v, want %q on Project", errs, errPickProjectClient)
	}
	f.errs = errs
	if text := ansi.Strip(strings.Join(f.view(140, 36, "Save & start"), "\n")); strings.Contains(text, "pick one") {
		t.Errorf("the error replaces the hint:\n%s", text)
	}
	f.inputs[fieldClient].SetValue("Beta")
	f.rebuildProjectMatches()
	if _, errs := validateTimerForm(f, time.Now()); len(errs) != 0 {
		t.Errorf("with Client typed: errs = %v, want none", errs)
	}
}

// A project typed under a new client belongs to it, even when another
// client has a project with that name.
func TestTimerForm_ProjectUnderANewClientIsNotTakenFromAnother(t *testing.T) {
	acme := mkClient(1, "Acme", 0)
	web := mkProject(1, "Website", acme)
	web.ClientID = 1
	f := newTimerForm([]*model.Client{acme}, []*model.Project{web})
	f.focusField(fieldClient)
	typeInto(&f, "Zed")
	updateTimerFormFields(&f, keyTab)
	typeInto(&f, "website")
	updateTimerFormFields(&f, keyTab)
	if f.clientID != 0 || f.projectID != 0 || f.inputs[fieldClient].Value() != "Zed" || f.inputs[fieldProject].Value() != "website" {
		t.Errorf("Client %q (id %d), Project %q (id %d); want Zed and website, both new",
			f.inputs[fieldClient].Value(), f.clientID, f.inputs[fieldProject].Value(), f.projectID)
	}
	for _, m := range f.projectMatches {
		if m.id != 0 {
			t.Errorf("suggested %q, another client's project, under a new client", m.label)
		}
	}
}

// At 09:30 a bare "9:05 PM" with no End is a typo, not last night: it
// stays in the future. With an End it logs a block across midnight.
func TestValidateTimerForm_BareStartRollsBackOnlyWithAnEnd(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 30, 0, 0, time.Local)
	f := newTimerForm(nil, nil)
	f.inputs[fieldTask].SetValue("x")
	f.inputs[fieldStart].SetValue("9:05 PM")
	if _, errs := validateTimerForm(f, now); errs[fieldStart] != errStartFuture {
		t.Errorf("errs = %v, want %q", errs, errStartFuture)
	}
	f.inputs[fieldEnd].SetValue("11:00 PM")
	v, errs := validateTimerForm(f, now)
	if len(errs) != 0 || !v.start.Equal(time.Date(2026, 12, 3, 21, 5, 0, 0, time.Local)) {
		t.Errorf("with an End: start %v, errs %v; want last night at 21:05", v.start, errs)
	}
}

// Quick add is for new timers: Edit entry keeps a task's "@" as typed.
func TestEditEntry_NoQuickAdd(t *testing.T) {
	p := mkProject(1, "Web", mkClient(1, "Acme", 0))
	p.ClientID = 1
	f := editForm(mkEntry(7, p, "Logo", time.Now().Add(-3*time.Hour), 30), nil, nil)
	f.inputs[fieldTask].SetValue("Reply to @jane about Q4")
	f.inputs[fieldClient].SetValue("")
	f.inputs[fieldProject].SetValue("")
	v, _ := validateTimerForm(f, time.Now())
	updateTimerFormFields(&f, keyTab)
	if f.inputs[fieldTask].Value() != "Reply to @jane about Q4" || f.inputs[fieldClient].Value() != "" {
		t.Errorf("after tab: Task %q, Client %q; want the task kept and no client", f.inputs[fieldTask].Value(), f.inputs[fieldClient].Value())
	}
	if v.task != "Reply to @jane about Q4" || v.clientName != "" {
		t.Errorf("task %q, client %q; want the task kept and no client", v.task, v.clientName)
	}
}

// On a narrow terminal the strip is narrower than the input's starting
// width; the text by the cursor must still show as you type and move.
func TestStripInput_CursorStaysVisibleWhenNarrow(t *testing.T) {
	f := newTimerForm(nil, nil)
	long := "Draft the onboarding emails for the spring launch ENDMARK"
	typeInto(&f, long)
	view := func() string { return ansi.Strip(strings.Join(f.view(60, 18, "Save & start"), "\n")) }
	if v := view(); !strings.Contains(v, "ENDMARK") {
		t.Errorf("typing at the end of a long task hides it:\n%s", v)
	}
	updateTimerFormFields(&f, tea.KeyMsg{Type: tea.KeyHome})
	if v := view(); !strings.Contains(v, "Draft the") {
		t.Errorf("home should show the start:\n%s", v)
	}
	for range 30 {
		updateTimerFormFields(&f, tea.KeyMsg{Type: tea.KeyRight})
	}
	// The cursor is at "spring"; the window must hold the text by it.
	if v := view(); !strings.Contains(v, "for the s") {
		t.Errorf("the text by the cursor is hidden:\n%s", v)
	}
}

func billingEntry(t *testing.T, invoiced, paid bool) (*db.DB, *model.Entry) {
	t.Helper()
	d := newTestDB(t)
	start := time.Now().Add(-2 * time.Hour)
	e, _ := d.AddEntry(mustUncategorized(t, d), "t", "", start, ptrTime(start.Add(time.Hour)))
	s := storedEntry(t, d, e.ID)
	s.Invoiced, s.Paid = invoiced, paid
	if err := d.UpdateEntry(s); err != nil {
		t.Fatal(err)
	}
	return d, s
}

// Invoiced and paid are one unit in the merge: a change to either here and
// either elsewhere can't land as paid but not invoiced.
func TestSaveEditEntry_BillingIsOneUnit(t *testing.T) {
	t.Run("paid here, un-invoiced elsewhere", func(t *testing.T) {
		d, e := billingEntry(t, true, false)
		_, v := editValues(t, d, e.ID, func(f *timerForm) { f.paid = true })
		s := storedEntry(t, d, e.ID)
		s.Invoiced = false
		d.UpdateEntry(s)
		if err := saveEditEntry(d, e.ID, v); !errors.Is(err, errEditStale) {
			t.Errorf("err = %v, want %v", err, errEditStale)
		}
		if s := storedEntry(t, d, e.ID); s.Paid {
			t.Error("stored paid without invoiced")
		}
	})
	t.Run("un-invoiced here, paid elsewhere", func(t *testing.T) {
		d, e := billingEntry(t, true, false)
		_, v := editValues(t, d, e.ID, func(f *timerForm) { f.invoiced = false })
		s := storedEntry(t, d, e.ID)
		s.Paid = true
		d.UpdateEntry(s)
		if err := saveEditEntry(d, e.ID, v); !errors.Is(err, errEditStale) {
			t.Errorf("err = %v, want %v", err, errEditStale)
		}
		if s := storedEntry(t, d, e.ID); s.Paid && !s.Invoiced {
			t.Error("stored paid without invoiced")
		}
	})
	t.Run("the merged entry keeps the billing rules", func(t *testing.T) {
		d, e := billingEntry(t, false, false)
		_, v := editValues(t, d, e.ID, nil)
		v.paid = true // paid without invoiced, which the form never sends
		if err := saveEditEntry(d, e.ID, v); !errors.Is(err, errEditStale) {
			t.Errorf("err = %v, want %v", err, errEditStale)
		}
	})
}

// The form trims what it reads; stored text with stray spaces isn't a
// change, so a change elsewhere to it doesn't make the save stale.
func TestSaveEditEntry_WhitespaceIsNotAChange(t *testing.T) {
	d := newTestDB(t)
	start := time.Now().Add(-2 * time.Hour)
	e, _ := d.AddEntry(mustUncategorized(t, d), " Logo ", " notes ", start, ptrTime(start.Add(time.Hour)))
	_, v := editValues(t, d, e.ID, func(f *timerForm) { f.paid, f.invoiced = true, true })
	s := storedEntry(t, d, e.ID)
	s.Task, s.Notes = "Logo, renamed elsewhere", "notes, edited elsewhere"
	d.UpdateEntry(s)
	if err := saveEditEntry(d, e.ID, v); err != nil {
		t.Fatalf("err = %v, want the billing saved", err)
	}
	if s := storedEntry(t, d, e.ID); s.Task != "Logo, renamed elsewhere" || s.Notes != "notes, edited elsewhere" || !s.Paid {
		t.Errorf("stored = %+v, want the other edits kept and paid saved", s)
	}
}

// With the cursor left of the end on a narrow strip, the window starts a
// little before it, so the text being typed into has context on its left.
func TestStripInput_ContextLeftOfTheCursor(t *testing.T) {
	f := newTimerForm(nil, nil)
	typeInto(&f, "Draft the onboarding emails for the spring launch ENDMARK")
	updateTimerFormFields(&f, tea.KeyMsg{Type: tea.KeyHome})
	// Onto "onboarding", left of the window that ends at the text's end.
	for range 12 {
		updateTimerFormFields(&f, tea.KeyMsg{Type: tea.KeyRight})
	}
	v := ansi.Strip(strings.Join(f.view(60, 18, "Save & start"), "\n"))
	if !strings.Contains(v, "the onb") || !strings.Contains(v, "emails for the") {
		t.Errorf("want text on both sides of the cursor:\n%s", v)
	}
}

// "Acme" picks Acme over acme: the exact case first, then any case.
func TestTimerForm_ExactCaseWinsOverOtherCase(t *testing.T) {
	clients := []*model.Client{mkClient(1, "Acme", 0), mkClient(2, "acme", 0)}
	for typed, want := range map[string]int64{"Acme": 1, "acme": 2, "ACME": 1} {
		f := newTimerForm(clients, nil)
		f.focusField(fieldClient)
		typeInto(&f, typed)
		updateTimerFormFields(&f, keyTab)
		if f.clientID != want {
			t.Errorf("typed %q: client %d, want %d", typed, f.clientID, want)
		}
	}
}
