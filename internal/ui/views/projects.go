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

// projectsPane is the project form (New project, Edit project) and the
// project delete confirm. They open from the projects pane of the Clients
// tab (ALI-2617), which keeps the list and the cursor; this keeps the
// form's state and the loaded clients and projects it checks against.
type projectsPane struct {
	db    *db.DB
	clock Clock
	mode  projectsMode

	clients  []*model.Client
	projects []*model.Project

	// form fields
	inputs       []textinput.Model
	focusedInput int
	clientID     int64

	clientMatches  []dropdownItem
	clientSel      int
	showClientDrop bool

	// errs holds the form's field errors.
	errs fieldErrors

	// deleteFocused: Delete has the focus in the delete confirm (Keep it
	// has it at first). deleteID is the project it's for, kept from when
	// it opened, so a reload under it can't change what's deleted.
	deleteFocused bool
	deleteID      int64

	// editingID is the project Edit project opened for: it saves to that
	// one, never to the row under the cursor at save time.
	editingID int64
}

// IsBusy is true while the form or the confirm is open: they take every
// key, q included.
func (m projectsPane) IsBusy() bool {
	return m.mode != projectsModeList
}

// Help is the form's or the confirm's keys.
func (m projectsPane) Help() []Hotkey {
	switch m.mode {
	case projectsModeNewProject, projectsModeEditProject:
		keys := []Hotkey{{"tab", "next field"}}
		if m.focusedInput == projFieldClient {
			keys = append(keys, Hotkey{"↑↓", "suggestions"})
		}
		return append(keys, Hotkey{"enter", "save"}, Hotkey{"esc", "cancel"})
	case projectsModeConfirmDelete:
		return []Hotkey{{"y", "delete"}, {"esc", "keep"}}
	}
	return nil
}

// openNew opens New project for client c, its Client field filled in and
// the focus on Name.
func (m projectsPane) openNew(c *model.Client) projectsPane {
	name := ""
	m.clientID = 0
	if c != nil {
		name, m.clientID = c.Name, c.ID
	}
	m.mode = projectsModeNewProject
	m.editingID = 0
	m.inputs = makeProjectInputs(nil, name)
	m.errs = nil
	m.clientSel = 0
	m.rebuildClientMatches()
	return m.focus(projFieldName)
}

// openEdit opens Edit project for p, focus on Name. Its Client field moves
// the project to another client.
func (m projectsPane) openEdit(p *model.Project) projectsPane {
	clientName := ""
	m.clientID = 0
	if p.Client != nil {
		clientName = p.Client.Name
		m.clientID = p.Client.ID
	}
	m.mode = projectsModeEditProject
	m.editingID = p.ID
	m.inputs = makeProjectInputs(p, clientName)
	m.errs = nil
	m.clientSel = 0
	m.rebuildClientMatches()
	return m.focus(projFieldName)
}

// openDelete opens the delete confirm for p.
func (m projectsPane) openDelete(p *model.Project) projectsPane {
	m.mode = projectsModeConfirmDelete
	m.deleteFocused = false
	m.deleteID = p.ID
	return m
}

// -- Update -------------------------------------------------------------------

// setData takes a reload of the clients and projects. A confirm whose
// project has gone closes and says so.
func (m projectsPane) setData(clients []*model.Client, projects []*model.Project) (projectsPane, tea.Cmd) {
	m.clients, m.projects = clients, projects
	if m.mode == projectsModeConfirmDelete && m.projectByID(m.deleteID) == nil {
		m.mode = projectsModeList
		return m, ErrCmd(errProjectGone)
	}
	return m, nil
}

func (m projectsPane) updateForm(msg tea.KeyMsg) (projectsPane, tea.Cmd) {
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
func (m projectsPane) leave() projectsPane {
	if m.focusedInput == projFieldClient && m.showClientDrop {
		m.applyClientSelection()
	}
	m.showClientDrop = false
	return m
}

// focus moves the form's focus to idx: an input or a button.
func (m projectsPane) focus(idx int) projectsPane {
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
func (m projectsPane) updateConfirm(msg tea.KeyMsg) (projectsPane, tea.Cmd) {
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
func (m projectsPane) saveForm() (projectsPane, tea.Cmd) {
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
	status := "Project created."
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
			return m, tea.Batch(loadClientsCmd(m.db, m.clock), ErrCmd(errProjectGone))
		}
		if gerr != nil {
			return m, ErrCmd(gerr.Error())
		}
		edited := *p
		edited.ClientID = m.clientID
		edited.Name = name
		err = m.db.UpdateProject(&edited)
		status = "Project updated."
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
	return m, tea.Batch(loadClientsCmd(m.db, m.clock), StatusCmd(status))
}

// FieldErrors is how many fields of the open form need fixing, for the
// app's status line.
func (m projectsPane) FieldErrors() int {
	if m.mode == projectsModeNewProject || m.mode == projectsModeEditProject {
		return len(m.errs)
	}
	return 0
}

func (m projectsPane) doDelete() (projectsPane, tea.Cmd) {
	m.mode = projectsModeList
	// Checked in the database, not the loaded list: it may be gone
	// already, and deleting nothing would still say "deleted".
	if _, err := m.db.GetProject(m.deleteID); errors.Is(err, db.ErrNotFound) {
		return m, tea.Batch(loadClientsCmd(m.db, m.clock), ErrCmd(errProjectGone))
	} else if err != nil {
		return m, ErrCmd(err.Error())
	}
	if err := m.db.DeleteProject(m.deleteID); err != nil {
		return m, ErrCmd(err.Error())
	}
	return m, tea.Batch(loadClientsCmd(m.db, m.clock), StatusCmd("Project deleted."))
}

// errProjectGone is the status when the project a delete confirm is for
// was deleted elsewhere while it was open.
const errProjectGone = "That project no longer exists"

// projectByID is the loaded project id, or nil.
func (m projectsPane) projectByID(id int64) *model.Project {
	for _, p := range m.projects {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// resolveClientID resolves the client from the dropdown selection or the typed text.
// It must match an existing client exactly.
func (m *projectsPane) resolveClientID() error {
	if m.clientID != 0 {
		return nil
	}
	text := strings.TrimSpace(m.inputs[projFieldClient].Value())
	if text == "" {
		return errors.New(errPickClient)
	}
	// The exact name first, so "acme" is acme, not Acme listed before it.
	for _, c := range m.clients {
		if c.Name == text {
			m.clientID = c.ID
			return nil
		}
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
func (m *projectsPane) rebuildClientMatches() {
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
func (m *projectsPane) applyClientSelection() {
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

// viewForm is the New project or Edit project modal.
func (m projectsPane) viewForm(w, h int) []string {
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
func (m projectsPane) viewConfirm(w, h int) []string {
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
	Confirm   key.Binding
	Cancel    key.Binding
	NextField key.Binding
	PrevField key.Binding
}

var projectsKeys = projectsKeyMap{
	Confirm:   key.NewBinding(key.WithKeys("enter")),
	Cancel:    key.NewBinding(key.WithKeys("esc")),
	NextField: key.NewBinding(key.WithKeys("tab")),
	PrevField: key.NewBinding(key.WithKeys("shift+tab")),
}
