package views

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/status"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ClientsModel is the Clients tab (ALI-2617), drawn from the design
// canvas's "Redesign · TUI · Clients" board: the clients, each with its
// rate and this month's hours, earned and unbilled, beside the selected
// client's projects and totals. Projects live here: there's no Projects
// tab. Below theme.WideMin columns the list takes the whole width, and →
// opens the projects pane in its place.
type ClientsModel struct {
	db      *db.DB
	width   int
	height  int
	clients []*model.Client
	cursor  int
	mode    clientMode

	// projects is every project, by client name then project name; stats
	// their totals by project ID.
	projects []*model.Project
	stats    map[int64]*projectStats

	// selID is the selected client, so a reload keeps it selected when the
	// list reorders. offset is the first client the list shows.
	selID  int64
	offset int

	// inProjects: the keys go to the projects pane, whose cursor is
	// projCursor (len of the client's projects is the "+ Add project"
	// row) and whose first row shown is projOffset.
	inProjects bool
	projCursor int
	projOffset int

	// proj is the project form and the project delete confirm.
	proj projectsPane

	// form fields
	inputs    []textinput.Model
	focusIdx  int   // an input, clientFieldSave or clientFieldCancel
	editingID int64 // 0 = new
	errs      fieldErrors

	// deleteFocused: Delete has the focus in the delete confirm (Keep it
	// has it at first). deleteID is the client it's for, kept from when it
	// opened, so a reload under it can't change what's deleted.
	deleteFocused bool
	deleteID      int64
}

type clientMode int

const (
	clientModeList clientMode = iota
	clientModeForm
	clientModeConfirmDelete
)

const (
	clientFieldName = iota
	clientFieldRate
	clientFieldCount // the inputs
)

// The form's buttons, after its inputs in tab order.
const (
	clientFieldSave = clientFieldCount + iota
	clientFieldCancel
	clientFocusCount
)

// The client form's messages, shared with the tests.
const (
	errNameRequired = "Enter a name."
	errRate         = "Enter a number, like 95 or 95.50."
	errClientTaken  = "A client with that name already exists."
	errNoClientYet  = "Add a client first: press n."
)

func NewClients(database *db.DB) ClientsModel {
	return ClientsModel{
		db:   database,
		mode: clientModeList,
		proj: projectsPane{db: database},
	}
}

func (m ClientsModel) Init() tea.Cmd {
	return loadClientsCmd(m.db)
}

// IsBusy returns true when a form or a confirm is open, and should receive
// all keystrokes before the root app handles them.
func (m ClientsModel) IsBusy() bool {
	return m.mode != clientModeList || m.proj.IsBusy()
}

// Help returns the contextual hotkey string for the view's current mode, for
// display in the app-level hotkey bar (see app.go renderBottomBar).
func (m ClientsModel) Help() []Hotkey {
	if m.proj.IsBusy() {
		return m.proj.Help()
	}
	switch m.mode {
	case clientModeForm:
		return []Hotkey{{"tab", "next field"}, {"enter", "save"}, {"esc", "cancel"}}
	case clientModeConfirmDelete:
		return []Hotkey{{"y", "delete"}, {"esc", "keep"}}
	}
	switch {
	case len(m.clients) == 0:
		return []Hotkey{{"n", "new client"}}
	case m.inProjects:
		return []Hotkey{{"n", "new client"}, {"a", "add project"}, {"e", "edit"}, {"d", "delete"}, {"←", "clients"}}
	}
	return []Hotkey{{"n", "new client"}, {"a", "add project"}, {"e", "edit"}, {"→", "projects"}, {"d", "delete"}}
}

func (m *ClientsModel) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.clampOffsets()
}

// -- Data --------------------------------------------------------------------

// clientsDataMsg is everything the tab shows, loaded together.
type clientsDataMsg struct {
	clients  []*model.Client
	projects []*model.Project
	stats    map[int64]*projectStats
}

// projectStats is one project's totals: this month's time and earnings and
// its unbilled amount, as the "clients" and "projects" listings count them
// (status.TotalsByProject), and its all-time time and unbilled entries.
// Running timers count in none of them.
type projectStats struct {
	status.Totals
	allSeconds      int64
	unbilledEntries int
}

func loadClientsCmd(database *db.DB) tea.Cmd {
	return func() tea.Msg { return loadClientsData(database, time.Now()) }
}

// loadClientsData loads the clients, the projects and their totals as of
// now.
func loadClientsData(database *db.DB, now time.Time) tea.Msg {
	clients, err := database.ListClients()
	if err != nil {
		return ErrMsg(fmt.Sprintf("load clients: %v", err))
	}
	projects, err := database.ListProjects(0)
	if err != nil {
		return ErrMsg(fmt.Sprintf("load projects: %v", err))
	}
	month, err := database.ListFinishedEntriesOverlapping(status.StartOfMonth(now), now)
	if err != nil {
		return ErrMsg(fmt.Sprintf("load entries: %v", err))
	}
	all, err := database.ListEntries(0, "", "", false)
	if err != nil {
		return ErrMsg(fmt.Sprintf("load entries: %v", err))
	}
	stats := map[int64]*projectStats{}
	for id, t := range status.TotalsByProject(month, all, now) {
		stats[id] = &projectStats{Totals: *t}
	}
	for _, e := range all {
		if e.EndTime == nil {
			continue
		}
		st := stats[e.ProjectID]
		if st == nil {
			st = &projectStats{}
			stats[e.ProjectID] = st
		}
		st.allSeconds += int64(e.EndTime.Sub(e.StartTime) / time.Second)
		if !e.Invoiced && !e.Paid {
			st.unbilledEntries++
		}
	}
	return clientsDataMsg{clients: clients, projects: projects, stats: stats}
}

// clientTotals is one client's totals: its projects' added up.
type clientTotals struct {
	status.Totals
	allSeconds      int64
	unbilledEntries int
	projects        int
}

func (m ClientsModel) totalsFor(c *model.Client) clientTotals {
	var t clientTotals
	for _, p := range m.projects {
		if p.ClientID != c.ID {
			continue
		}
		t.projects++
		if st := m.stats[p.ID]; st != nil {
			t.Add(st.Totals)
			t.allSeconds += st.allSeconds
			t.unbilledEntries += st.unbilledEntries
		}
	}
	return t
}

// selected is the client under the cursor, or nil.
func (m ClientsModel) selected() *model.Client {
	if m.cursor < 0 || m.cursor >= len(m.clients) {
		return nil
	}
	return m.clients[m.cursor]
}

// clientProjects is the selected client's projects, in name order.
func (m ClientsModel) clientProjects() []*model.Project {
	c := m.selected()
	if c == nil {
		return nil
	}
	var out []*model.Project
	for _, p := range m.projects {
		if p.ClientID == c.ID {
			out = append(out, p)
		}
	}
	return out
}

// selectedProject is the project under the pane's cursor, or nil on the
// "+ Add project" row or outside the pane.
func (m ClientsModel) selectedProject() *model.Project {
	ps := m.clientProjects()
	if !m.inProjects || m.projCursor < 0 || m.projCursor >= len(ps) {
		return nil
	}
	return ps[m.projCursor]
}

// pane is the project form and confirm, given the loaded data.
func (m ClientsModel) pane() projectsPane {
	p := m.proj
	p.db, p.clients, p.projects = m.db, m.clients, m.projects
	return p
}

// -- Update ------------------------------------------------------------------

func (m ClientsModel) Update(msg tea.Msg) (ClientsModel, tea.Cmd) {
	switch msg := msg.(type) {

	case clientsDataMsg:
		m.clients, m.projects, m.stats = msg.clients, msg.projects, msg.stats
		m.cursor = max(0, min(m.cursor, len(m.clients)-1))
		found := false
		for i, c := range m.clients {
			if c.ID == m.selID {
				m.cursor, found = i, true
			}
		}
		var cmds []tea.Cmd
		// The pane's client is gone: the cursor's neighbour isn't the one
		// it showed, so it closes rather than let e or d act on another
		// client's projects.
		if m.inProjects && !found {
			m.inProjects = false
			m.projCursor, m.projOffset = 0, 0
			cmds = append(cmds, ErrCmd(errClientGone))
		}
		m.selectCursor()
		m.projCursor = max(0, min(m.projCursor, len(m.clientProjects())))
		m.clampOffsets()
		if m.mode == clientModeConfirmDelete && m.clientByID(m.deleteID) == nil {
			m.mode = clientModeList
			if len(cmds) == 0 {
				cmds = append(cmds, ErrCmd(errClientGone))
			}
		}
		var cmd tea.Cmd
		m.proj, cmd = m.pane().setData(m.clients, m.projects)
		return m, tea.Batch(append(cmds, cmd)...)

	case tea.KeyMsg:
		if m.proj.IsBusy() {
			var cmd tea.Cmd
			m.proj, cmd = m.pane().updateForm(msg)
			return m, cmd
		}
		switch m.mode {
		case clientModeList:
			m, cmd := m.updateList(msg)
			m.clampOffsets()
			return m, cmd
		case clientModeForm:
			return m.updateForm(msg)
		case clientModeConfirmDelete:
			return m.updateConfirm(msg)
		}
	}
	return m, nil
}

// selectCursor keeps selID on the client under the cursor.
func (m *ClientsModel) selectCursor() {
	m.selID = 0
	if c := m.selected(); c != nil {
		m.selID = c.ID
	}
}

func (m ClientsModel) updateList(msg tea.KeyMsg) (ClientsModel, tea.Cmd) {
	if m.inProjects {
		return m.updateProjects(msg)
	}
	switch {
	case key.Matches(msg, listKeys.Up):
		if m.cursor > 0 {
			m.cursor--
			m.projCursor, m.projOffset = 0, 0
		}
	case key.Matches(msg, listKeys.Down):
		if m.cursor < len(m.clients)-1 {
			m.cursor++
			m.projCursor, m.projOffset = 0, 0
		}
	case key.Matches(msg, listKeys.New):
		m = m.openForm(nil)
	case key.Matches(msg, clientKeys.AddProject):
		return m.addProject()
	case key.Matches(msg, listKeys.Edit):
		if c := m.selected(); c != nil {
			m = m.openForm(c)
		}
	case key.Matches(msg, listKeys.Delete):
		if c := m.selected(); c != nil {
			m.mode = clientModeConfirmDelete
			m.deleteFocused = false
			m.deleteID = c.ID
		}
	case key.Matches(msg, clientKeys.Into):
		if m.selected() != nil {
			m.inProjects = true
			m.projCursor = 0
		}
	}
	m.selectCursor()
	return m, nil
}

// updateProjects handles a key in the projects pane: the arrows move
// through the projects and "+ Add project", e and d edit and delete the
// project under the cursor, enter edits it or adds one, and ← or esc go
// back to the clients.
func (m ClientsModel) updateProjects(msg tea.KeyMsg) (ClientsModel, tea.Cmd) {
	n := len(m.clientProjects())
	switch {
	case key.Matches(msg, listKeys.Up):
		m.projCursor = max(0, m.projCursor-1)
	case key.Matches(msg, listKeys.Down):
		m.projCursor = min(n, m.projCursor+1)
	case key.Matches(msg, clientKeys.Back):
		m.inProjects = false
	case key.Matches(msg, listKeys.New):
		m = m.openForm(nil)
	case key.Matches(msg, clientKeys.AddProject):
		return m.addProject()
	case key.Matches(msg, listKeys.Edit), key.Matches(msg, clientKeys.Open):
		if p := m.selectedProject(); p != nil {
			m.proj = m.pane().openEdit(p)
		} else if msg.Type == tea.KeyEnter {
			return m.addProject()
		}
	case key.Matches(msg, listKeys.Delete):
		if p := m.selectedProject(); p != nil {
			m.proj = m.pane().openDelete(p)
		}
	}
	return m, nil
}

// addProject opens New project for the selected client.
func (m ClientsModel) addProject() (ClientsModel, tea.Cmd) {
	c := m.selected()
	if c == nil {
		return m, ErrCmd(errNoClientYet)
	}
	m.proj = m.pane().openNew(c)
	return m, nil
}

// clientKeyMap is the Clients tab's own keys, besides listKeys.
type clientKeyMap struct {
	AddProject key.Binding
	Into       key.Binding
	Back       key.Binding
	Open       key.Binding
}

var clientKeys = clientKeyMap{
	AddProject: key.NewBinding(key.WithKeys("a")),
	Into:       key.NewBinding(key.WithKeys("right", "l", "enter")),
	Back:       key.NewBinding(key.WithKeys("left", "h", "esc")),
	Open:       key.NewBinding(key.WithKeys("enter")),
}

func (m ClientsModel) updateForm(msg tea.KeyMsg) (ClientsModel, tea.Cmd) {
	switch {
	case key.Matches(msg, formKeys.Cancel):
		m.mode = clientModeList
		m.errs = nil
		return m, nil

	case key.Matches(msg, formKeys.NextField):
		return m.focus((m.focusIdx + 1) % clientFocusCount), textinput.Blink

	case key.Matches(msg, formKeys.PrevField):
		return m.focus((m.focusIdx - 1 + clientFocusCount) % clientFocusCount), textinput.Blink

	case key.Matches(msg, formKeys.Submit), msg.String() == " " && m.focusIdx >= clientFieldCount:
		if m.focusIdx == clientFieldCancel {
			m.mode = clientModeList
			m.errs = nil
			return m, nil
		}
		return m.submitForm()
	}
	if m.focusIdx >= clientFieldCount {
		return m, nil
	}

	// Typing goes to the focused input, and changing it clears its error.
	var cmd tea.Cmd
	before := m.inputs[m.focusIdx].Value()
	m.inputs[m.focusIdx], cmd = m.inputs[m.focusIdx].Update(msg)
	if m.inputs[m.focusIdx].Value() != before {
		delete(m.errs, m.focusIdx)
	}
	return m, cmd
}

// focus moves the form's focus to idx: an input or a button.
func (m ClientsModel) focus(idx int) ClientsModel {
	for i := range m.inputs {
		m.inputs[i].Blur()
	}
	m.focusIdx = idx
	if idx < clientFieldCount {
		m.inputs[idx].Focus()
	}
	return m
}

// updateConfirm handles the delete confirm: y deletes and esc keeps; tab
// and the arrows move the focus between Delete and Keep it, and enter or
// space presses the focused one.
func (m ClientsModel) updateConfirm(msg tea.KeyMsg) (ClientsModel, tea.Cmd) {
	del := false
	switch {
	case msg.String() == "y", msg.String() == "Y":
		del = true
	case msg.Type == tea.KeyTab, msg.Type == tea.KeyShiftTab, msg.Type == tea.KeyLeft, msg.Type == tea.KeyRight:
		m.deleteFocused = !m.deleteFocused
		return m, nil
	case msg.Type == tea.KeyEnter, msg.String() == " ":
		del = m.deleteFocused
	case key.Matches(msg, formKeys.Cancel), msg.String() == "n", msg.String() == "N":
		// esc and n keep it, in every tab's confirm.
	default:
		return m, nil
	}
	m.mode = clientModeList
	if !del {
		return m, nil
	}
	// Checked in the database, not the loaded list: it may be gone
	// already, and deleting nothing would still say "deleted".
	if _, err := m.db.GetClient(m.deleteID); errors.Is(err, db.ErrNotFound) {
		return m, tea.Batch(loadClientsCmd(m.db), ErrCmd(errClientGone))
	} else if err != nil {
		return m, ErrCmd(fmt.Sprintf("delete client: %v", err))
	}
	if err := m.db.DeleteClient(m.deleteID); err != nil {
		return m, ErrCmd(fmt.Sprintf("delete client: %v", err))
	}
	m.inProjects = false
	return m, tea.Batch(loadClientsCmd(m.db), StatusCmd("Client deleted."))
}

// errClientGone is the status when the client a delete confirm is for was
// deleted elsewhere while it was open.
const errClientGone = "That client no longer exists"

// clientByID is the loaded client id, or nil.
func (m ClientsModel) clientByID(id int64) *model.Client {
	for _, c := range m.clients {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// -- Form helpers ------------------------------------------------------------

func (m ClientsModel) openForm(c *model.Client) ClientsModel {
	inputs := make([]textinput.Model, clientFieldCount)

	name := makeTextInput("Harbor & Pine", 120, theme.FieldWidth)
	rate := makeTextInput("0, or a rate like 95", 12, theme.FieldWidth)

	if c != nil {
		name.SetValue(c.Name)
		rate.SetValue(fmt.Sprintf("%.2f", c.HourlyRate))
		m.editingID = c.ID
	} else {
		m.editingID = 0
	}

	inputs[clientFieldName] = name
	inputs[clientFieldRate] = rate

	m.inputs = inputs
	m.mode = clientModeForm
	m.errs = nil
	return m.focus(clientFieldName)
}

// submitForm saves the client, or puts what needs fixing under its field.
func (m ClientsModel) submitForm() (ClientsModel, tea.Cmd) {
	name := strings.TrimSpace(m.inputs[clientFieldName].Value())
	rateStr := strings.TrimSpace(m.inputs[clientFieldRate].Value())
	if rateStr == "" {
		rateStr = "0"
	}

	m.errs = fieldErrors{}
	if name == "" {
		m.errs[clientFieldName] = errNameRequired
	}
	rate, err := model.ParseRate(rateStr)
	if err != nil {
		m.errs[clientFieldRate] = errRate
	}
	if len(m.errs) > 0 {
		return m, nil
	}

	if m.editingID == 0 {
		var c *model.Client
		if c, err = m.db.CreateClient(name, rate); err == nil {
			m.selID = c.ID // the new client is selected once it loads
			m.inProjects = false
		}
	} else {
		// Saved to the client the form opened for; deleted elsewhere
		// meanwhile, the form closes rather than write to nothing.
		if _, gerr := m.db.GetClient(m.editingID); errors.Is(gerr, db.ErrNotFound) {
			m.mode = clientModeList
			m.errs = nil
			return m, tea.Batch(loadClientsCmd(m.db), ErrCmd(errClientGone))
		}
		err = m.db.UpdateClient(&model.Client{ID: m.editingID, Name: name, HourlyRate: rate})
	}
	if errors.Is(err, db.ErrClientNameTaken) {
		m.errs[clientFieldName] = errClientTaken
		return m, nil
	}
	if err != nil {
		return m, ErrCmd(fmt.Sprintf("Save failed: %v", err))
	}

	m.mode = clientModeList
	m.errs = nil
	action := "created"
	if m.editingID != 0 {
		action = "updated"
	}
	return m, tea.Batch(loadClientsCmd(m.db), StatusCmd(fmt.Sprintf("Client %s.", action)))
}

// FieldErrors is how many fields of the open form need fixing, for the
// app's status line.
func (m ClientsModel) FieldErrors() int {
	if m.proj.IsBusy() {
		return m.proj.FieldErrors()
	}
	if m.mode == clientModeForm {
		return len(m.errs)
	}
	return 0
}

// -- View --------------------------------------------------------------------

func (m ClientsModel) View() string {
	w, h := usableWidth(m.width), max(1, m.height-2)
	switch {
	case m.proj.mode == projectsModeConfirmDelete:
		if box := m.pane().viewConfirm(w, h); box != nil {
			return modalOver(m.viewList(), w, h, box)
		}
	case m.proj.IsBusy():
		return modalOver(m.viewList(), w, h, m.pane().viewForm(w, h))
	case m.mode == clientModeForm:
		return modalOver(m.viewList(), w, h, m.viewForm(w, h))
	case m.mode == clientModeConfirmDelete:
		if box := m.viewConfirm(w, h); box != nil {
			return modalOver(m.viewList(), w, h, box)
		}
	}
	return m.viewList()
}

// wide reports whether the projects pane sits beside the list. Narrower,
// the list takes the whole width and the pane opens in its place.
func (m ClientsModel) wide() bool { return m.width >= theme.WideMin }

// innerHeight is the rows inside the content column's padding.
func (m ClientsModel) innerHeight() int { return max(1, m.height-2) }

// Fixed list columns (design/tokens.json): the cursor gutter and a space,
// then RATE, HOURS, EARNED and UNBILLED, each with the gap before it.
const (
	cLead     = theme.Gutter + 1
	cFixedCol = theme.ClientColRate + theme.ClientColHours + theme.ClientColEarned + theme.ClientColUnbilled
)

// split is the list's and the projects pane's widths. Wide, they share the
// width, the pane giving way first so CLIENT keeps theme.ClientNameMin;
// narrow, each takes all of it.
func (m ClientsModel) split() (list, pane int) {
	w := usableWidth(m.width)
	if !m.wide() {
		return w, w
	}
	half := (w - theme.ClientPaneGap) / 2
	pane = max(0, min(half, w-theme.ClientPaneGap-(cLead+theme.ClientNameMin+cFixedCol)))
	return w - theme.ClientPaneGap - pane, pane
}

// listRows is how many clients the list shows at once: each takes two rows
// (its figures, then its project count) under the title, a blank, the
// column titles and a rule.
func (m ClientsModel) listRows() int { return max(1, (m.innerHeight()-4)/2) }

// paneFixedRows is the projects pane's rows besides its project rows (or
// the "No projects yet." row in their place), counted from the box it
// draws, borders included.
func (m ClientsModel) paneFixedRows() int {
	c := m.selected()
	if c == nil {
		return 0
	}
	box, slots := m.paneBox(c, 10, 0, 0)
	return len(box) + 2 - slots
}

// paneRows is how many projects the pane shows at once.
func (m ClientsModel) paneRows() int { return max(1, m.innerHeight()-m.paneFixedRows()) }

// clampOffsets scrolls the list and the pane just enough to show their
// cursors.
func (m *ClientsModel) clampOffsets() {
	clamp := func(offset, cursor, n, rows int) int {
		offset = min(offset, cursor)
		if cursor >= offset+rows {
			offset = cursor - rows + 1
		}
		return max(0, min(offset, n-rows))
	}
	m.offset = clamp(m.offset, m.cursor, len(m.clients), m.listRows())
	// The "+ Add project" row is always shown: the cursor on it keeps the
	// last project in view.
	n := len(m.clientProjects())
	m.projOffset = clamp(m.projOffset, min(m.projCursor, max(0, n-1)), n, m.paneRows())
}

func (m ClientsModel) viewList() string {
	w := usableWidth(m.width)
	if len(m.clients) == 0 {
		return StyleTitle.Render("Clients") + "\n\n" +
			StyleMuted.Render("No clients yet.") + "\n" +
			StyleHelp.Render("Press n to add one, then a to add its projects.")
	}
	listW, paneW := m.split()
	if !m.wide() {
		if m.inProjects {
			return strings.Join(m.renderPane(w, m.innerHeight()), "\n")
		}
		return strings.Join(m.renderList(w), "\n")
	}
	list := m.renderList(listW)
	pane := m.renderPane(paneW, m.innerHeight())
	out := make([]string, max(len(list), len(pane)))
	for i := range out {
		l, p := blankLine(listW), blankLine(paneW)
		if i < len(list) {
			l = padTo(list[i], listW)
		}
		if i < len(pane) {
			p = pane[i]
		}
		out[i] = l + blankLine(theme.ClientPaneGap) + p
	}
	return strings.Join(out, "\n")
}

// moneyOrDash is x as money in at most w cells (0: any width; see
// fitMoney), or "—" for a client with no rate.
func moneyOrDash(x, rate float64, w int) string {
	if rate == 0 {
		return "—"
	}
	if w <= 0 {
		return formatMoney(x)
	}
	return fitMoney(x, w)
}

// fitMoney is x as money in at most w cells, never cut: "$123,456.78",
// then without the cents, "$123,457", then compact, "$123k" or "$1.2M".
func fitMoney(x float64, w int) string {
	for _, s := range []string{formatMoney(x), wholeMoney(x)} {
		if lipgloss.Width(s) <= w {
			return s
		}
	}
	return compactMoney(x)
}

// fitRate is an hourly rate in at most w cells, shortened like fitMoney.
func fitRate(r float64, w int) string {
	for _, s := range []string{formatRate(r), wholeMoney(r) + "/h"} {
		if lipgloss.Width(s) <= w {
			return s
		}
	}
	return compactMoney(r) + "/h"
}

// wholeMoney is x rounded to whole dollars: "$123,457".
func wholeMoney(x float64) string {
	return strings.TrimSuffix(formatMoney(math.Round(x)), ".00")
}

// compactMoney is x in thousands or millions: "$950", "$124k", "$1.2M".
func compactMoney(x float64) string {
	sign := ""
	if x < 0 {
		sign, x = "-", -x
	}
	switch {
	case math.Round(x) < 1000:
		return sign + fmt.Sprintf("$%.0f", x)
	case math.Round(x/1000) < 1000:
		return sign + fmt.Sprintf("$%.0fk", x/1000)
	case x < 9.95e6:
		return sign + strings.Replace(fmt.Sprintf("$%.1fM", x/1e6), ".0M", "M", 1)
	default:
		return sign + fmt.Sprintf("$%.0fM", x/1e6)
	}
}

func hoursText(seconds int64) string {
	return model.FormatDuration(time.Duration(seconds) * time.Second)
}

// renderList is the title, the column titles and the window of clients,
// each with its project count under it.
func (m ClientsModel) renderList(lw int) []string {
	nameW := max(1, lw-cLead-cFixedCol)
	n := len(m.clients)
	out := []string{
		spread(lw, cBg, []seg{{s: "Clients", bold: true}, {s: "  " + fmt.Sprintf("%d %s · this month", n, plural(n, "client", "clients")), fg: cSubtle}}, nil),
		blankLine(lw),
		spread(lw, cBg, []seg{
			{s: strings.Repeat(" ", cLead)},
			{s: fit("CLIENT", nameW), fg: cSubtle, bold: true},
			{s: fitRight("RATE", theme.ClientColRate), fg: cSubtle, bold: true},
			{s: fitRight("HOURS", theme.ClientColHours), fg: cSubtle, bold: true},
			{s: fitRight("EARNED", theme.ClientColEarned), fg: cSubtle, bold: true},
			{s: fitRight("UNBILLED", theme.ClientColUnbilled), fg: cSubtle, bold: true},
		}, nil),
	}
	end := min(n, m.offset+m.listRows())
	out = append(out, rule(lw, m.offset > 0, end < n))
	for i := m.offset; i < end; i++ {
		c := m.clients[i]
		t := m.totalsFor(c)
		rate := model.UsableRate(c.HourlyRate)
		sel := i == m.cursor
		bg, lead := cBg, seg{s: strings.Repeat(" ", cLead)}
		if sel {
			// The pane's own cursor shows where the keys go; this one dims.
			markFg := cPrimary
			if m.inProjects {
				markFg = cSubtle
			}
			bg = cBgAlt
			lead = seg{s: theme.GlyphCursor + strings.Repeat(" ", cLead-lipgloss.Width(theme.GlyphCursor)), fg: markFg}
		}
		rateText := "—"
		if rate != 0 {
			rateText = fitRate(rate, theme.ClientColRate-1)
		}
		unbilled := seg{s: fitRight("—", theme.ClientColUnbilled), fg: cSubtle}
		if status.Cents(t.Unbilled) > 0 {
			unbilled = seg{s: fitRight(fitMoney(t.Unbilled, theme.ClientColUnbilled-1), theme.ClientColUnbilled), fg: cAmber}
		}
		out = append(out,
			spread(lw, bg, []seg{
				lead,
				{s: fit(c.Name, nameW), bold: sel},
				{s: fitRight(rateText, theme.ClientColRate), fg: cDim},
				{s: fitRight(hoursText(t.MonthSeconds), theme.ClientColHours)},
				{s: fitRight(moneyOrDash(t.MonthEarned, rate, theme.ClientColEarned-1), theme.ClientColEarned), fg: cDim},
				unbilled,
			}, nil),
			spread(lw, cBg, []seg{{s: strings.Repeat(" ", cLead)}, {s: projectCount(t.projects), fg: cSubtle}}, nil),
		)
	}
	return out
}

func projectCount(n int) string {
	if n == 0 {
		return "No projects"
	}
	return fmt.Sprintf("%d %s", n, plural(n, "project", "projects"))
}

// renderPane is the selected client's box: its projects with this month's
// hours and earned, "+ Add project", and its rate, start date, all-time
// totals and unbilled. Its border is primary while it has the keys. It's
// pw wide and at most rows tall.
func (m ClientsModel) renderPane(pw, rows int) []string {
	c := m.selected()
	if c == nil || pw < 4 {
		return nil
	}
	start := m.projOffset
	end := min(len(m.clientProjects()), start+m.paneRows())
	box, _ := m.paneBox(c, pw-2, start, end)
	edge := cBorder
	if m.inProjects {
		edge = cPrimary
	}
	return modalFrame(c.Name+" · projects", cText, edge, pw-2, fitRows(box, max(0, rows-2)))
}

// paneBox is the pane's rows inside its border, inner wide, with projects
// start to end, and how many of them are project rows (or the empty
// pane's "No projects yet.").
func (m ClientsModel) paneBox(c *model.Client, inner, start, end int) ([]boxRow, int) {
	pad := strings.Repeat(" ", theme.Gutter)
	nameW := max(1, inner-2*theme.Gutter-theme.ClientColHours-theme.ClientPaneEarned)
	line := func(bg lipgloss.Color, lead seg, segs ...seg) string {
		return spread(inner, bg, append([]seg{lead}, segs...), []seg{{s: pad}})
	}
	plain := func(segs ...seg) string { return line(cBg, seg{s: pad}, segs...) }
	cursor := func(on bool) (lipgloss.Color, seg) {
		if !on {
			return cBg, seg{s: pad}
		}
		return cBgAlt, seg{s: theme.GlyphCursor + strings.Repeat(" ", theme.Gutter-lipgloss.Width(theme.GlyphCursor)), fg: cPrimary}
	}
	rate := model.UsableRate(c.HourlyRate)
	ps := m.clientProjects()

	box := []boxRow{
		{blankLine(inner), dropSpacing},
		{plain(
			seg{s: fit("PROJECT", nameW), fg: cSubtle, bold: true},
			seg{s: fitRight("HOURS", theme.ClientColHours), fg: cSubtle, bold: true},
			seg{s: fitRight("EARNED", theme.ClientPaneEarned), fg: cSubtle, bold: true},
		), dropCore},
	}
	more := func(n int, arrow string) boxRow {
		if n == 0 {
			return boxRow{blankLine(inner), dropSpacing}
		}
		return boxRow{plain(seg{s: fmt.Sprintf("%s %d more", arrow, n), fg: cSubtle}), dropCore}
	}
	box = append(box, more(start, "↑"))
	slots := end - start
	if len(ps) == 0 {
		box = append(box, boxRow{plain(seg{s: "No projects yet.", fg: cSubtle}), dropCore})
		slots = 1
	}
	for i := start; i < end; i++ {
		p := ps[i]
		var st projectStats
		if s := m.stats[p.ID]; s != nil {
			st = *s
		}
		sel := m.inProjects && i == m.projCursor
		bg, lead := cursor(sel)
		box = append(box, boxRow{line(bg, lead,
			seg{s: fit(p.Name, nameW), bold: sel},
			seg{s: fitRight(hoursText(st.MonthSeconds), theme.ClientColHours)},
			seg{s: fitRight(moneyOrDash(st.MonthEarned, rate, theme.ClientPaneEarned-1), theme.ClientPaneEarned), fg: cDim},
		), 0})
	}
	box = append(box, more(len(ps)-end, "↓"))
	addBg, addLead := cursor(m.inProjects && m.projCursor >= len(ps))
	box = append(box,
		boxRow{line(addBg, addLead, seg{s: "+ Add project", fg: cPrimary, bold: true}, seg{s: "  a", fg: cSubtle}), 0},
		boxRow{blankLine(inner), dropSpacing},
		boxRow{renderSegs(cBg, seg{s: " " + strings.Repeat("─", max(0, inner-2)) + " ", fg: cBorder}), dropRule},
	)

	t := m.totalsFor(c)
	fact := func(label string, value seg, drop int) boxRow {
		value.s = truncate(value.s, max(1, inner-2*theme.Gutter-theme.ClientPaneLabel))
		return boxRow{plain(seg{s: fit(label, theme.ClientPaneLabel), fg: cSubtle}, value), drop}
	}
	rateText := "—"
	if rate != 0 {
		rateText = formatMoney(rate)
	}
	since := "—"
	if !c.CreatedAt.IsZero() {
		since = c.CreatedAt.Local().Format("Jan 2, 2006")
	}
	unbilled := seg{s: "Nothing unbilled", fg: cSubtle}
	if t.unbilledEntries > 0 {
		entries := fmt.Sprintf("%d %s", t.unbilledEntries, plural(t.unbilledEntries, "entry", "entries"))
		unbilled = seg{s: entries, fg: cDim}
		if rate != 0 {
			unbilled = seg{s: formatMoney(t.Unbilled) + " · " + entries, fg: cAmber}
		}
	}
	box = append(box,
		fact("Hourly rate", seg{s: rateText, bold: true}, dropRate),
		fact("Since", seg{s: since, fg: cDim}, dropDate),
		fact("All time", seg{s: hoursText(t.allSeconds) + " · " + moneyOrDash(float64(t.allSeconds)/3600*rate, rate, 0), fg: cDim}, dropMoney),
		fact("Unbilled", unbilled, dropMoney),
		boxRow{blankLine(inner), dropSpacing},
	)
	return box, slots
}

// viewForm is the New client or Edit client modal.
func (m ClientsModel) viewForm(w, h int) []string {
	sw := stripWidth(modalInner(theme.ModalWidthNarrow, w))
	field := func(label string, idx int) modalField {
		return modalField{
			label:   label,
			focused: m.focusIdx == idx,
			mark:    m.focusIdx == idx,
			strip:   true,
			value:   stripInput(m.inputs[idx], sw),
			err:     m.errs[idx],
		}
	}
	title := "New client"
	if m.editingID != 0 {
		title = "Edit client"
	}
	return formModal{
		title:  title,
		width:  theme.ModalWidthNarrow,
		fields: []modalField{field("Name", clientFieldName), field("Rate ($/h)", clientFieldRate)},
		left: []modalButton{
			{label: "Save", kind: buttonPrimary, focused: m.focusIdx == clientFieldSave},
			{label: "Cancel", kind: buttonSecondary, focused: m.focusIdx == clientFieldCancel},
		},
		hint: "tab next · esc close",
	}.render(w, h)
}

// viewConfirm is the delete confirm for the selected client.
func (m ClientsModel) viewConfirm(w, h int) []string {
	c := m.clientByID(m.deleteID)
	if c == nil {
		return nil
	}
	return confirmModal{
		title:         "Delete client?",
		name:          c.Name,
		detail:        formatRate(c.HourlyRate),
		warning:       "Its projects and time entries go too. This can’t be undone.",
		deleteFocused: m.deleteFocused,
	}.render(w, h)
}

// padRight pads s with spaces to the given width (rune-aware).
func padRight(s string, width int) string {
	r := []rune(s)
	if len(r) >= width {
		return string(r[:width])
	}
	return s + strings.Repeat(" ", width-len(r))
}
