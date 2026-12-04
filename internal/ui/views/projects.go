package views

import (
	"errors"
	"strings"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type projectsMode int

const (
	projectsModeList projectsMode = iota
	projectsModeNewProject
	projectsModeEditProject
	projectsModeConfirmDelete
)

// Project form field indices
const (
	projFieldClient = iota
	projFieldName
	projFieldCount // the inputs
)

// The form's buttons, after its inputs in tab order.
const (
	projFieldSave = projFieldCount + iota
	projFieldCancel
	projFocusCount
)

// The project form's messages, shared with the tests.
const (
	errPickClient     = "Pick a client."
	errPickListClient = "Pick a client from the list."
	errProjectTaken   = "That client already has a project with that name."
)

// listColWidths returns the PROJECT and CLIENT column widths so the list
// spans the full available content width.
func (m ProjectsModel) listColWidths() (nameCol, clientCol int) {
	avail := usableWidth(m.width) - theme.Gutter
	clientCol = avail / 3
	if clientCol < 18 {
		clientCol = 18
	}
	if clientCol > 36 {
		clientCol = 36
	}
	nameCol = avail - clientCol
	if nameCol < 18 {
		nameCol = 18
	}
	return nameCol, clientCol
}

type ProjectsModel struct {
	db     *db.DB
	width  int
	height int
	mode   projectsMode

	clients  []*model.Client
	projects []*model.Project
	cursor   int

	// form fields
	inputs       []textinput.Model
	focusedInput int
	clientID     int64

	clientMatches  []dropdownItem
	clientSel      int
	showClientDrop bool

	// errs holds the form's field errors; err, a message for the list.
	errs fieldErrors
	err  string

	// deleteFocused: Delete has the focus in the delete confirm (Keep it
	// has it at first). deleteID is the project it's for, kept from when
	// it opened, so a reload under it can't change what's deleted.
	deleteFocused bool
	deleteID      int64

	// editingID is the project Edit project opened for: it saves to that
	// one, never to the row under the cursor at save time.
	editingID int64
}

func NewProjects(database *db.DB) ProjectsModel {
	return ProjectsModel{
		db:   database,
		mode: projectsModeList,
	}
}

// IsBusy returns true when the view is in a form or confirmation mode,
// meaning global key shortcuts should not fire.
func (m ProjectsModel) IsBusy() bool {
	return m.mode != projectsModeList
}

// Help returns the contextual hotkey string for the view's current mode, for
// display in the app-level hotkey bar (see app.go renderBottomBar).
func (m ProjectsModel) Help() []Hotkey {
	switch m.mode {
	case projectsModeNewProject, projectsModeEditProject:
		keys := []Hotkey{{"tab", "next field"}}
		if m.focusedInput == projFieldClient {
			keys = append(keys, Hotkey{"↑↓", "suggestions"})
		}
		return append(keys, Hotkey{"enter", "save"}, Hotkey{"esc", "cancel"})
	case projectsModeConfirmDelete:
		return []Hotkey{{"y", "delete"}, {"esc", "keep"}}
	default:
		return []Hotkey{{"n", "new"}, {"e", "edit"}, {"d", "delete"}}
	}
}

func (m ProjectsModel) Init() tea.Cmd {
	return loadProjectsData(m.db)
}

func (m *ProjectsModel) SetSize(w, h int) {
	m.width = w
	m.height = h
}

// -- messages -----------------------------------------------------------------

type projectsDataMsg struct {
	clients  []*model.Client
	projects []*model.Project
}

func loadProjectsData(database *db.DB) tea.Cmd {
	return func() tea.Msg {
		clients, err := database.ListClients()
		if err != nil {
			return ErrMsg(err.Error())
		}
		projects, err := database.ListProjects(0)
		if err != nil {
			return ErrMsg(err.Error())
		}
		return projectsDataMsg{clients: clients, projects: projects}
	}
}

// -- Update -------------------------------------------------------------------

func (m ProjectsModel) Update(msg tea.Msg) (ProjectsModel, tea.Cmd) {
	switch msg := msg.(type) {

	case projectsDataMsg:
		m.clients = msg.clients
		m.projects = msg.projects
		if m.cursor >= len(m.projects) && m.cursor > 0 {
			m.cursor = len(m.projects) - 1
		}
		m.err = ""
		if m.mode == projectsModeConfirmDelete && m.projectByID(m.deleteID) == nil {
			m.mode = projectsModeList
			return m, ErrCmd(errProjectGone)
		}
		return m, nil

	case tea.KeyMsg:
		if m.mode != projectsModeList {
			return m.updateForm(msg)
		}
		return m.updateList(msg)
	}
	return m, nil
}

func (m ProjectsModel) updateList(msg tea.KeyMsg) (ProjectsModel, tea.Cmd) {
	switch {
	case key.Matches(msg, projectsKeys.Up):
		if m.cursor > 0 {
			m.cursor--
		}

	case key.Matches(msg, projectsKeys.Down):
		if m.cursor < len(m.projects)-1 {
			m.cursor++
		}

	case key.Matches(msg, projectsKeys.New):
		if len(m.clients) == 0 {
			m.err = "Create a client first (press 3)"
			return m, nil
		}
		m.mode = projectsModeNewProject
		m.inputs = makeProjectInputs(nil, "")
		m.clientID = 0
		m.errs = nil
		m = m.focus(projFieldClient)
		m.rebuildClientMatches()
		m.err = ""

	case key.Matches(msg, projectsKeys.Edit):
		if p := m.selectedProject(); p != nil {
			clientName := ""
			if p.Client != nil {
				clientName = p.Client.Name
				m.clientID = p.Client.ID
			}
			m.mode = projectsModeEditProject
			m.editingID = p.ID
			m.inputs = makeProjectInputs(p, clientName)
			m.errs = nil
			m = m.focus(projFieldClient)
			m.rebuildClientMatches()
			m.err = ""
		}

	case key.Matches(msg, projectsKeys.Delete):
		if p := m.selectedProject(); p != nil {
			m.mode = projectsModeConfirmDelete
			m.deleteFocused = false
			m.deleteID = p.ID
		}
	}
	return m, nil
}

func (m ProjectsModel) updateForm(msg tea.KeyMsg) (ProjectsModel, tea.Cmd) {
	if m.mode == projectsModeConfirmDelete {
		return m.updateConfirm(msg)
	}

	switch {
	case key.Matches(msg, projectsKeys.Cancel):
		m.mode = projectsModeList
		m.errs = nil
		return m, nil

	case m.focusedInput == projFieldClient && (msg.Type == tea.KeyUp || msg.Type == tea.KeyDown):
		m.clientSel = moveSel(m.clientSel, len(m.clientMatches), msg.Type == tea.KeyUp, m.showClientDrop)
		m.showClientDrop = len(m.clientMatches) > 0
		return m, nil

	case key.Matches(msg, projectsKeys.Confirm):
		switch {
		case m.focusedInput == projFieldClient && m.showClientDrop:
			// enter picks the suggestion and moves on to Name.
			m.applyClientSelection()
			return m.focus(projFieldName), nil
		case m.focusedInput == projFieldCancel:
			m.mode = projectsModeList
			m.errs = nil
			return m, nil
		}
		m = m.leave()
		return m.saveForm()

	case msg.String() == " " && m.focusedInput >= projFieldCount:
		if m.focusedInput == projFieldCancel {
			m.mode = projectsModeList
			m.errs = nil
			return m, nil
		}
		return m.saveForm()

	case key.Matches(msg, projectsKeys.NextField):
		return m.leave().focus((m.focusedInput + 1) % projFocusCount), nil

	case key.Matches(msg, projectsKeys.PrevField):
		return m.leave().focus((m.focusedInput - 1 + projFocusCount) % projFocusCount), nil
	}
	if m.focusedInput >= projFieldCount {
		return m, nil
	}

	var cmd tea.Cmd
	before := m.inputs[m.focusedInput].Value()
	m.inputs[m.focusedInput], cmd = m.inputs[m.focusedInput].Update(msg)
	if m.inputs[m.focusedInput].Value() == before {
		return m, cmd
	}
	delete(m.errs, m.focusedInput)
	if m.focusedInput == projFieldClient {
		m.clientID, m.clientSel = 0, 0
		m.rebuildClientMatches()
		m.showClientDrop = strings.TrimSpace(m.inputs[projFieldClient].Value()) != "" && len(m.clientMatches) > 0
	}
	return m, cmd
}

// leave finishes the focused field before the focus moves or the form is
// saved: open suggestions in Client pick the highlighted client.
func (m ProjectsModel) leave() ProjectsModel {
	if m.focusedInput == projFieldClient && m.showClientDrop {
		m.applyClientSelection()
	}
	m.showClientDrop = false
	return m
}

// focus moves the form's focus to idx: an input or a button.
func (m ProjectsModel) focus(idx int) ProjectsModel {
	for i := range m.inputs {
		m.inputs[i].Blur()
	}
	m.focusedInput = idx
	if idx < projFieldCount {
		m.inputs[idx].Focus()
	}
	m.showClientDrop = false
	return m
}

// updateConfirm handles the delete confirm: y deletes and esc keeps; tab
// and the arrows move the focus between Delete and Keep it, and enter or
// space presses the focused one.
func (m ProjectsModel) updateConfirm(msg tea.KeyMsg) (ProjectsModel, tea.Cmd) {
	switch {
	case msg.String() == "y", msg.String() == "Y":
		return m.doDelete()
	case msg.Type == tea.KeyTab, msg.Type == tea.KeyShiftTab, msg.Type == tea.KeyLeft, msg.Type == tea.KeyRight:
		m.deleteFocused = !m.deleteFocused
	case msg.Type == tea.KeyEnter, msg.String() == " ":
		if m.deleteFocused {
			return m.doDelete()
		}
		m.mode = projectsModeList
	case key.Matches(msg, projectsKeys.Cancel), msg.String() == "n", msg.String() == "N":
		m.mode = projectsModeList
	}
	return m, nil
}

// saveForm saves the project, or puts what needs fixing under its field.
func (m ProjectsModel) saveForm() (ProjectsModel, tea.Cmd) {
	m.errs = fieldErrors{}
	name := strings.TrimSpace(m.inputs[projFieldName].Value())
	if name == "" {
		m.errs[projFieldName] = errNameRequired
	}
	if err := m.resolveClientID(); err != nil {
		m.errs[projFieldClient] = err.Error()
	}
	if len(m.errs) > 0 {
		return m, nil
	}

	var err error
	status := "Project created"
	switch m.mode {
	case projectsModeNewProject:
		_, err = m.db.CreateProject(m.clientID, name)
	case projectsModeEditProject:
		// Saved to the project the form opened for. A fresh copy, so a
		// refused rename doesn't show in the list; deleted elsewhere
		// meanwhile, the form closes.
		p, gerr := m.db.GetProject(m.editingID)
		if errors.Is(gerr, db.ErrNotFound) {
			m.mode = projectsModeList
			m.errs = nil
			return m, tea.Batch(loadProjectsData(m.db), ErrCmd(errProjectGone))
		}
		if gerr != nil {
			return m, ErrCmd(gerr.Error())
		}
		edited := *p
		edited.ClientID = m.clientID
		edited.Name = name
		err = m.db.UpdateProject(&edited)
		status = "Project updated"
	default:
		return m, nil
	}
	if errors.Is(err, db.ErrProjectNameTaken) {
		m.errs[projFieldName] = errProjectTaken
		return m, nil
	}
	if err != nil {
		return m, ErrCmd(err.Error())
	}
	m.mode = projectsModeList
	m.errs = nil
	return m, tea.Batch(loadProjectsData(m.db), StatusCmd(status))
}

// FieldErrors is how many fields of the open form need fixing, for the
// app's status line.
func (m ProjectsModel) FieldErrors() int {
	if m.mode == projectsModeNewProject || m.mode == projectsModeEditProject {
		return len(m.errs)
	}
	return 0
}

func (m ProjectsModel) doDelete() (ProjectsModel, tea.Cmd) {
	m.mode = projectsModeList
	// Checked in the database, not the loaded list: it may be gone
	// already, and deleting nothing would still say "deleted".
	if _, err := m.db.GetProject(m.deleteID); errors.Is(err, db.ErrNotFound) {
		return m, tea.Batch(loadProjectsData(m.db), ErrCmd(errProjectGone))
	} else if err != nil {
		return m, ErrCmd(err.Error())
	}
	if err := m.db.DeleteProject(m.deleteID); err != nil {
		return m, ErrCmd(err.Error())
	}
	if m.cursor > 0 {
		m.cursor--
	}
	return m, tea.Batch(loadProjectsData(m.db), StatusCmd("Project deleted"))
}

// errProjectGone is the status when the project a delete confirm is for
// was deleted elsewhere while it was open.
const errProjectGone = "That project no longer exists"

// projectByID is the loaded project id, or nil.
func (m ProjectsModel) projectByID(id int64) *model.Project {
	for _, p := range m.projects {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// resolveClientID resolves the client from the dropdown selection or the typed text.
// It must match an existing client exactly.
func (m *ProjectsModel) resolveClientID() error {
	if m.clientID != 0 {
		return nil
	}
	text := strings.TrimSpace(m.inputs[projFieldClient].Value())
	if text == "" {
		return errors.New(errPickClient)
	}
	for _, c := range m.clients {
		if strings.EqualFold(c.Name, text) {
			m.clientID = c.ID
			return nil
		}
	}
	return errors.New(errPickListClient)
}

// rebuildClientMatches filters clients by the current client input text.
func (m *ProjectsModel) rebuildClientMatches() {
	typed := strings.TrimSpace(m.inputs[projFieldClient].Value())
	query := strings.ToLower(typed)
	// An exact name goes first, so it's what tab and enter take: "Acme"
	// stays Acme, not "ACME Corp", which sorts before it, nor "acme".
	var exacts, rest []dropdownItem
	var names []string
	for _, c := range m.clients {
		switch {
		case typed != "" && strings.EqualFold(c.Name, typed):
			exacts, names = append(exacts, dropdownItem{id: c.ID, label: c.Name}), append(names, c.Name)
		case query == "" || strings.Contains(strings.ToLower(c.Name), query):
			rest = append(rest, dropdownItem{id: c.ID, label: c.Name})
		}
	}
	m.clientMatches = exactFirst(exacts, names, typed, rest)
	if m.clientSel >= len(m.clientMatches) {
		m.clientSel = 0
	}
}

// applyClientSelection commits the highlighted dropdown item to the client field.
func (m *ProjectsModel) applyClientSelection() {
	if len(m.clientMatches) == 0 {
		return
	}
	item := m.clientMatches[m.clientSel]
	m.clientID = item.id
	for _, c := range m.clients {
		if c.ID == item.id {
			m.inputs[projFieldClient].SetValue(c.Name)
			break
		}
	}
	m.showClientDrop = false
}

// -- View ---------------------------------------------------------------------

func (m ProjectsModel) View() string {
	if m.mode == projectsModeList {
		return m.viewList()
	}
	w, h := usableWidth(m.width), max(1, m.height-2)
	if m.mode == projectsModeConfirmDelete {
		if box := m.viewConfirm(w, h); box != nil {
			return modalOver(m.viewList(), w, h, box)
		}
		return m.viewList()
	}
	return modalOver(m.viewList(), w, h, m.viewForm(w, h))
}

func (m ProjectsModel) viewList() string {

	var b strings.Builder

	b.WriteString(StyleTitle.Render("Projects") + "\n\n")

	if len(m.projects) == 0 {
		if len(m.clients) == 0 {
			b.WriteString(StyleMuted.Render("No clients yet.  Create one on the Clients tab (press 3)."))
		} else {
			b.WriteString(StyleMuted.Render("No projects yet.  Press n to add one."))
		}
	} else {
		nameCol, clientCol := m.listColWidths()
		b.WriteString(RowPrefix(false) +
			StyleTableHeader.Width(nameCol).Render("Project") +
			StyleTableHeader.Width(clientCol).Render("Client") + "\n")
		b.WriteString(StyleTableDiv.Render(strings.Repeat("─", usableWidth(m.width))) + "\n")

		for i, p := range m.projects {
			sel := i == m.cursor
			name := truncate(p.Name, nameCol-3)
			client := ""
			if p.Client != nil {
				client = truncate(p.Client.Name, clientCol-3)
			}

			row := RowPrefix(sel)
			if sel {
				row += StyleTableRowSel.Width(nameCol).Render(name)
				// The client column keeps its own dim foreground even when
				// selected (it's always secondary to the project name), but
				// its background still needs to follow the row's cBgAlt
				// tint — otherwise it'd leave a plain-cBg gap at the row's
				// right edge.
				row += StyleTableRowDim.Background(cBgAlt).Width(clientCol).Render(client)
			} else {
				row += StyleTableRow.Width(nameCol).Render(name)
				row += StyleTableRowDim.Width(clientCol).Render(client)
			}
			b.WriteString(row + "\n")
		}
	}

	if m.err != "" {
		b.WriteString("\n\n" + StyleDanger.Render("✖  "+m.err))
	}

	return b.String()
}

// viewForm is the New project or Edit project modal.
func (m ProjectsModel) viewForm(w, h int) []string {
	sw := stripWidth(modalInner(theme.ModalWidth, w))
	field := func(label string, idx int) modalField {
		return modalField{
			label:   label,
			focused: m.focusedInput == idx,
			mark:    m.focusedInput == idx,
			strip:   true,
			value:   stripInput(m.inputs[idx], sw),
			err:     m.errs[idx],
		}
	}
	client := field("Client", projFieldClient)
	client.suggests = true
	if m.focusedInput == projFieldClient && m.showClientDrop && len(m.clientMatches) > 0 {
		client.suggest = func(n int) []string { return suggestions(m.clientMatches, m.clientSel, sw, n) }
	}
	title := "New project"
	if m.mode == projectsModeEditProject {
		title = "Edit project"
	}
	return formModal{
		title:  title,
		fields: []modalField{client, field("Name", projFieldName)},
		left: []modalButton{
			{label: "Save", kind: buttonPrimary, focused: m.focusedInput == projFieldSave},
			{label: "Cancel", kind: buttonSecondary, focused: m.focusedInput == projFieldCancel},
		},
		hint: "tab next · esc close",
	}.render(w, h)
}

// viewConfirm is the delete confirm for the selected project.
func (m ProjectsModel) viewConfirm(w, h int) []string {
	p := m.projectByID(m.deleteID)
	if p == nil {
		return nil
	}
	detail := ""
	if p.Client != nil {
		detail = p.Client.Name
	}
	return confirmModal{
		title:         "Delete project?",
		name:          p.Name,
		detail:        detail,
		warning:       "Its time entries go too. This can’t be undone.",
		deleteFocused: m.deleteFocused,
	}.render(w, h)
}

// -- helpers ------------------------------------------------------------------

func (m ProjectsModel) selectedProject() *model.Project {
	if len(m.projects) == 0 || m.cursor >= len(m.projects) {
		return nil
	}
	return m.projects[m.cursor]
}

func makeProjectInputs(p *model.Project, clientName string) []textinput.Model {
	client := makeTextInput("type to find a client", 64, theme.FieldWidth)
	if clientName != "" {
		client.SetValue(clientName)
	}

	name := makeTextInput("Website rebuild", 64, theme.FieldWidth)
	if p != nil {
		name.SetValue(p.Name)
	}

	return []textinput.Model{client, name}
}

// -- key map ------------------------------------------------------------------

type projectsKeyMap struct {
	Up        key.Binding
	Down      key.Binding
	New       key.Binding
	Edit      key.Binding
	Delete    key.Binding
	Confirm   key.Binding
	Cancel    key.Binding
	NextField key.Binding
	PrevField key.Binding
}

var projectsKeys = projectsKeyMap{
	Up:        key.NewBinding(key.WithKeys("up", "k")),
	Down:      key.NewBinding(key.WithKeys("down", "j")),
	New:       key.NewBinding(key.WithKeys("n")),
	Edit:      key.NewBinding(key.WithKeys("e")),
	Delete:    key.NewBinding(key.WithKeys("d")),
	Confirm:   key.NewBinding(key.WithKeys("enter")),
	Cancel:    key.NewBinding(key.WithKeys("esc")),
	NextField: key.NewBinding(key.WithKeys("tab")),
	PrevField: key.NewBinding(key.WithKeys("shift+tab")),
}
