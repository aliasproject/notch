package views

// The Clients tab's master-detail (ALI-2617): the projects pane, its keys,
// and the project form and confirm opened from it. These replace the old
// Projects tab's list tests; the form's own tests are in projects_test.go.

import (
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// loadedClients is the tab at w×h on d's data.
func loadedClients(t *testing.T, d *db.DB, w, h int) ClientsModel {
	t.Helper()
	m := NewClients(d)
	m.SetSize(w, h)
	return feedClients(t, m, m.Init())
}

// feedClients runs cmd and gives the model every message it makes, as the app
// would, and the commands those make in turn.
func feedClients(t *testing.T, m ClientsModel, cmd tea.Cmd) ClientsModel {
	t.Helper()
	if cmd == nil {
		return m
	}
	for _, msg := range runCmd(t, cmd) {
		var next tea.Cmd
		m, next = m.Update(msg)
		m = feedClients(t, m, next)
	}
	return m
}

func press(m ClientsModel, keys ...tea.KeyMsg) (ClientsModel, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		m, cmd = m.Update(k)
	}
	return m, cmd
}

var (
	keyRight = tea.KeyMsg{Type: tea.KeyRight}
	keyLeft  = tea.KeyMsg{Type: tea.KeyLeft}
)

func typeText(m ClientsModel, s string) ClientsModel {
	for _, r := range s {
		m, _ = m.Update(runeKey(r))
	}
	return m
}

func clientsDB(t *testing.T) (*db.DB, *model.Client, *model.Client) {
	t.Helper()
	d := newTestDB(t)
	acme, _ := d.CreateClient("Acme", 100)
	beta, _ := d.CreateClient("Beta", 0)
	if _, err := d.CreateProject(acme.ID, "Website"); err != nil {
		t.Fatal(err)
	}
	return d, acme, beta
}

// a in the list, and enter on "+ Add project" in the pane, open New
// project for the selected client, filled in; saving puts it in the pane.
func TestClients_AddProjectFromThePane(t *testing.T) {
	d, acme, beta := clientsDB(t)
	m := loadedClients(t, d, 140, 40)

	m, _ = press(m, keyRight, keyDown) // past Website onto "+ Add project"
	if !m.inProjects || m.selectedProject() != nil {
		t.Fatalf("inProjects %v, cursor %d; want the pane's add row", m.inProjects, m.projCursor)
	}
	m, _ = press(m, keyEnter)
	if m.proj.mode != projectsModeNewProject || !m.IsBusy() {
		t.Fatalf("enter on + Add project: mode %v; want New project open and the tab busy", m.proj.mode)
	}
	if got := m.proj.inputs[projFieldClient].Value(); got != "Acme" || m.proj.clientID != acme.ID {
		t.Errorf("Client = %q (id %d), want Acme filled in", got, m.proj.clientID)
	}
	if m.proj.focusedInput != projFieldName {
		t.Errorf("focus on %d, want Name", m.proj.focusedInput)
	}
	m = typeText(m, "Booking app")
	m, cmd := press(m, keyEnter)
	m = feedClients(t, m, cmd)
	if m.IsBusy() {
		t.Fatalf("the form should close on save; errs %v", m.proj.errs)
	}
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Booking app") || !strings.Contains(view, "2 projects") {
		t.Errorf("want Booking app in Acme's pane and the count updated:\n%s", view)
	}

	// a from the list adds to the client under the cursor.
	m, _ = press(m, keyLeft, keyDown, runeKey('a'))
	if got := m.proj.inputs[projFieldClient].Value(); got != "Beta" || m.proj.clientID != beta.ID {
		t.Errorf("a on Beta: Client = %q, want Beta", got)
	}
	m = typeText(m, "Retainer")
	m, cmd = press(m, keyEnter)
	m = feedClients(t, m, cmd)
	if ps, _ := d.ListProjects(beta.ID); len(ps) != 1 || ps[0].Name != "Retainer" {
		t.Errorf("Beta's projects = %v, want Retainer", ps)
	}
}

// a with no clients says to add one first, and opens nothing.
func TestClients_AddProjectNeedsAClient(t *testing.T) {
	m := loadedClients(t, newTestDB(t), 140, 40)
	m, cmd := press(m, runeKey('a'))
	if m.IsBusy() || cmd == nil || cmd() != ErrMsg(errNoClientYet) {
		t.Errorf("busy %v; want %q and no form", m.IsBusy(), errNoClientYet)
	}
}

// e and d act on the client in the list and on the project in the pane.
func TestClients_EditAndDeleteFollowTheFocus(t *testing.T) {
	d, acme, _ := clientsDB(t)
	m := loadedClients(t, d, 140, 40)

	got, _ := press(m, runeKey('e'))
	if got.mode != clientModeForm || got.editingID != acme.ID {
		t.Errorf("e in the list: mode %v, editing %d; want Edit client for Acme", got.mode, got.editingID)
	}
	got, _ = press(m, runeKey('d'))
	if got.mode != clientModeConfirmDelete || got.deleteID != acme.ID {
		t.Errorf("d in the list: mode %v; want the client confirm", got.mode)
	}

	m, _ = press(m, keyRight)
	web := m.selectedProject()
	if web == nil || web.Name != "Website" {
		t.Fatalf("→ should put the cursor on Website, got %v", web)
	}
	got, _ = press(m, runeKey('e'))
	if got.proj.mode != projectsModeEditProject || got.proj.editingID != web.ID || got.proj.inputs[projFieldName].Value() != "Website" {
		t.Errorf("e in the pane: mode %v; want Edit project for Website", got.proj.mode)
	}
	got, _ = press(m, keyEnter)
	if got.proj.mode != projectsModeEditProject {
		t.Errorf("enter on a project: mode %v; want Edit project", got.proj.mode)
	}
	got, _ = press(m, runeKey('d'))
	if got.proj.mode != projectsModeConfirmDelete || got.proj.deleteID != web.ID {
		t.Fatalf("d in the pane: mode %v; want the project confirm", got.proj.mode)
	}
	if v := ansi.Strip(got.View()); !strings.Contains(v, "Delete project?") || !strings.Contains(v, "“Website”") {
		t.Errorf("the confirm should name Website:\n%s", v)
	}
	got, cmd := press(got, runeKey('y'))
	got = feedClients(t, got, cmd)
	if ps, _ := d.ListProjects(0); len(ps) != 0 {
		t.Errorf("projects = %v, want Website deleted", ps)
	}
	if cs, _ := d.ListClients(); len(cs) != 2 {
		t.Errorf("clients = %v, want both kept", cs)
	}
	if !got.inProjects || got.projCursor != 0 {
		t.Errorf("after the delete: inProjects %v, cursor %d; want the pane's add row", got.inProjects, got.projCursor)
	}

	// ← and esc go back to the list.
	for _, k := range []tea.KeyMsg{keyLeft, keyEsc} {
		if back, _ := press(m, k); back.inProjects {
			t.Errorf("%q should go back to the clients", k.String())
		}
	}
}

// Edit project's Client field moves a project to another client, as the
// Projects tab's form did.
func TestClients_EditProjectMovesItToAnotherClient(t *testing.T) {
	d, _, beta := clientsDB(t)
	m := loadedClients(t, d, 140, 40)
	m, _ = press(m, keyRight, runeKey('e'), tea.KeyMsg{Type: tea.KeyShiftTab})
	m.proj.inputs[projFieldClient].SetValue("")
	m = typeText(m, "Beta")
	m, cmd := press(m, keyEnter, keyEnter) // pick Beta, then save
	m = feedClients(t, m, cmd)
	if m.IsBusy() {
		t.Fatalf("want it saved; errs %v", m.proj.errs)
	}
	if ps, _ := d.ListProjects(beta.ID); len(ps) != 1 || ps[0].Name != "Website" {
		t.Errorf("Beta's projects = %v, want Website moved there", ps)
	}
}

// The pane's projects stay reachable however many there are: the cursor
// scrolls them, and the pane says how many are out of view.
func TestClients_PaneScrollsItsProjects(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 100)
	for _, n := range strings.Fields("a b c d e f g h i j k l m n o p q r s t u v w x y z") {
		if _, err := d.CreateProject(c.ID, "Project "+n); err != nil {
			t.Fatal(err)
		}
	}
	m := loadedClients(t, d, 140, 30)
	m, _ = press(m, keyRight)
	for range 26 {
		m, _ = press(m, keyDown)
	}
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Project z") || !strings.Contains(view, "▌ + Add project") || !strings.Contains(view, "↑ ") {
		t.Errorf("scrolled to the end, want Project z, the add row selected and a count above:\n%s", view)
	}
	if lines := strings.Split(m.View(), "\n"); len(lines) > m.innerHeight() {
		t.Errorf("view is %d rows, want at most %d", len(lines), m.innerHeight())
	}
}

// A reload keeps the selected client selected, and a new client is
// selected once it loads.
func TestClients_SelectionFollowsTheClient(t *testing.T) {
	d, acme, _ := clientsDB(t)
	m := loadedClients(t, d, 140, 40)
	if _, err := d.CreateClient("Aardvark", 0); err != nil {
		t.Fatal(err)
	}
	m = feedClients(t, m, m.Init())
	if c := m.selected(); c == nil || c.ID != acme.ID {
		t.Errorf("after a client sorted before it, selected %v; want Acme still", c)
	}

	m, _ = press(m, runeKey('n'))
	m = typeText(m, "Zed")
	m, cmd := press(m, keyEnter)
	m = feedClients(t, m, cmd)
	if c := m.selected(); c == nil || c.Name != "Zed" {
		t.Errorf("selected %v after creating Zed; want Zed", c)
	}
}

func TestClients_HelpByFocus(t *testing.T) {
	d, _, _ := clientsDB(t)
	m := loadedClients(t, d, 140, 40)
	keys := func(hs []Hotkey) string {
		var out []string
		for _, h := range hs {
			out = append(out, h.Key+" "+h.Label)
		}
		return strings.Join(out, ", ")
	}
	if got, want := keys(m.Help()), "n new client, a add project, e edit, → projects, d delete"; got != want {
		t.Errorf("list keys = %q, want %q", got, want)
	}
	m, _ = press(m, keyRight)
	if got, want := keys(m.Help()), "a add project, e edit, d delete, ← clients"; got != want {
		t.Errorf("pane keys = %q, want %q", got, want)
	}
	m, _ = press(m, runeKey('a'))
	if got := keys(m.Help()); !strings.HasPrefix(got, "tab next field") {
		t.Errorf("form keys = %q, want the form's", got)
	}
}

// Edit client: a rate that isn't a number is an error under Rate, in the
// narrow client modal.
func TestClients_EditClientRateError(t *testing.T) {
	d, acme, _ := clientsDB(t)
	m := loadedClients(t, d, 140, 40)
	m, _ = press(m, runeKey('e'), keyTab)
	m.inputs[clientFieldRate].SetValue("95/hr")
	m, cmd := press(m, keyEnter)
	if cmd != nil || m.mode != clientModeForm || m.FieldErrors() != 1 || m.errs[clientFieldRate] != errRate {
		t.Fatalf("mode %v, errs %v; want the form kept with a rate error", m.mode, m.errs)
	}
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	top, rate := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "╭─ Edit client ") {
			top = i
		}
		if strings.Contains(l, "Rate ($/h) ▌") {
			rate = i
		}
	}
	if top < 0 || rate < 0 || !strings.Contains(lines[rate+1], "✕ "+errRate) {
		t.Fatalf("want the error under Rate:\n%s", strings.Join(lines, "\n"))
	}
	box := []rune(lines[top])
	from := strings.Index(lines[top], "╭")
	from = len([]rune(lines[top][:from]))
	to := from
	for to < len(box) && box[to] != '╮' {
		to++
	}
	if w := to - from + 1; w != 60 {
		t.Errorf("the client modal is %d wide, want 60 (tui-modal-width-narrow)", w)
	}
	if c, _ := d.GetClient(acme.ID); c.HourlyRate != 100 {
		t.Errorf("rate saved as %v despite the error", c.HourlyRate)
	}
	// Typing in Rate clears its error.
	m, _ = press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.FieldErrors() != 0 {
		t.Error("changing the rate should clear its error")
	}
}

// The totals: this month's hours and earnings and every month's unbilled,
// leaving out the running timer; all-time time and unbilled entries.
func TestLoadClientsData_Totals(t *testing.T) {
	d := newTestDB(t)
	acme, _ := d.CreateClient("Acme", 100)
	free, _ := d.CreateClient("Free", 0)
	web, _ := d.CreateProject(acme.ID, "Website")
	app, _ := d.CreateProject(acme.ID, "App")
	pro, _ := d.CreateProject(free.ID, "Pro bono")
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)
	add := func(pid int64, start time.Time, h float64, invoiced bool) {
		end := start.Add(time.Duration(h * float64(time.Hour)))
		e, err := d.AddEntry(pid, "work", "", start, &end)
		if err != nil {
			t.Fatal(err)
		}
		if invoiced {
			if err := d.SetEntryInvoiced(e.ID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(web.ID, time.Date(2026, 6, 10, 9, 0, 0, 0, time.Local), 2, false)
	add(app.ID, time.Date(2026, 6, 11, 9, 0, 0, 0, time.Local), 1, true)
	add(web.ID, time.Date(2026, 5, 20, 9, 0, 0, 0, time.Local), 3, false)
	add(pro.ID, time.Date(2026, 6, 12, 9, 0, 0, 0, time.Local), 1.5, false)

	msg, ok := loadClientsData(d, now).(clientsDataMsg)
	if !ok {
		t.Fatalf("got %T, want clientsDataMsg", loadClientsData(d, now))
	}
	m := ClientsModel{clients: msg.clients, projects: msg.projects, stats: msg.stats}
	a := m.totalsFor(acme)
	if a.MonthSeconds != 3*3600 || a.MonthEarned != 300 || a.Unbilled != 500 {
		t.Errorf("Acme month %ds, earned %v, unbilled %v; want 3h, 300, 500", a.MonthSeconds, a.MonthEarned, a.Unbilled)
	}
	if a.allSeconds != 6*3600 || a.unbilledEntries != 2 || a.projects != 2 {
		t.Errorf("Acme all-time %ds, %d unbilled entries, %d projects; want 6h, 2, 2", a.allSeconds, a.unbilledEntries, a.projects)
	}
	if st := msg.stats[web.ID]; st == nil || st.MonthSeconds != 2*3600 || st.allSeconds != 5*3600 {
		t.Errorf("Website stats %+v, want 2h this month and 5h in all", st)
	}
	f := m.totalsFor(free)
	if f.MonthSeconds != 5400 || f.Unbilled != 0 || f.unbilledEntries != 1 {
		t.Errorf("Free %+v; want 1:30:00, no money, one unbilled entry", f)
	}

	// The pane: a client with no rate shows dashes for money, and its
	// unbilled entries without an amount.
	m.width, m.height = 140, 40
	m.cursor = 1
	pane := ansi.Strip(strings.Join(m.renderPane(66, 34), "\n"))
	for _, want := range []string{"Hourly rate    —", "All time       1:30:00 · —", "Unbilled       1 entry", "Pro bono", "1:30:00"} {
		if !strings.Contains(pane, want) {
			t.Errorf("Free's pane is missing %q:\n%s", want, pane)
		}
	}
	m.cursor = 0
	pane = ansi.Strip(strings.Join(m.renderPane(66, 34), "\n"))
	for _, want := range []string{"Hourly rate    $100.00", "All time       6:00:00 · $600.00", "Unbilled       $500.00 · 2 entries"} {
		if !strings.Contains(pane, want) {
			t.Errorf("Acme's pane is missing %q:\n%s", want, pane)
		}
	}
}

// A load that fails says so rather than showing an empty tab.
func TestLoadClientsData_Error(t *testing.T) {
	d := newTestDB(t)
	d.Close()
	if _, ok := loadClientsData(d, time.Now()).(ErrMsg); !ok {
		t.Error("want an ErrMsg from a closed database")
	}
}
