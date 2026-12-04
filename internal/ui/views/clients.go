package views

import (
	"errors"
	"fmt"
	"strings"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/theme"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ClientsModel manages the Clients tab.
type ClientsModel struct {
	db      *db.DB
	width   int
	height  int
	clients []*model.Client
	cursor  int
	mode    clientMode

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
)

func NewClients(database *db.DB) ClientsModel {
	return ClientsModel{
		db:   database,
		mode: clientModeList,
	}
}

func (m ClientsModel) Init() tea.Cmd {
	return loadClientsCmd(m.db)
}

// IsBusy returns true when the view is in a form or confirmation mode
// and should receive all keystrokes before the root app handles them.
func (m ClientsModel) IsBusy() bool {
	return m.mode != clientModeList
}

// Help returns the contextual hotkey string for the view's current mode, for
// display in the app-level hotkey bar (see app.go renderBottomBar).
func (m ClientsModel) Help() []Hotkey {
	switch m.mode {
	case clientModeForm:
		return []Hotkey{{"tab", "next field"}, {"enter", "save"}, {"esc", "cancel"}}
	case clientModeConfirmDelete:
		return []Hotkey{{"y", "delete"}, {"esc", "keep"}}
	default:
		return []Hotkey{{"n", "new"}, {"e", "edit"}, {"d", "delete"}, {"↑ / ↓", "navigate"}}
	}
}

func (m *ClientsModel) SetSize(w, h int) {
	m.width = w
	m.height = h
}

// -- Update ------------------------------------------------------------------

func (m ClientsModel) Update(msg tea.Msg) (ClientsModel, tea.Cmd) {
	switch msg := msg.(type) {

	case clientsLoadedMsg:
		m.clients = msg.clients
		if m.cursor >= len(m.clients) && m.cursor > 0 {
			m.cursor = len(m.clients) - 1
		}
		if m.mode == clientModeConfirmDelete && m.clientByID(m.deleteID) == nil {
			m.mode = clientModeList
			return m, ErrCmd(errClientGone)
		}
		return m, nil

	case tea.KeyMsg:
		switch m.mode {
		case clientModeList:
			return m.updateList(msg)
		case clientModeForm:
			return m.updateForm(msg)
		case clientModeConfirmDelete:
			return m.updateConfirm(msg)
		}
	}
	return m, nil
}

func (m ClientsModel) updateList(msg tea.KeyMsg) (ClientsModel, tea.Cmd) {
	switch {
	case key.Matches(msg, listKeys.Up):
		if m.cursor > 0 {
			m.cursor--
		}
	case key.Matches(msg, listKeys.Down):
		if m.cursor < len(m.clients)-1 {
			m.cursor++
		}
	case key.Matches(msg, listKeys.New):
		m = m.openForm(nil)
	case key.Matches(msg, listKeys.Edit):
		if len(m.clients) > 0 {
			m = m.openForm(m.clients[m.cursor])
		}
	case key.Matches(msg, listKeys.Delete):
		if len(m.clients) > 0 {
			m.mode = clientModeConfirmDelete
			m.deleteFocused = false
			m.deleteID = m.clients[m.cursor].ID
		}
	}
	return m, nil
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
	return m, tea.Batch(
		loadClientsCmd(m.db),
		loadProjectsData(m.db),
		StatusCmd("Client deleted."),
	)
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
		_, err = m.db.CreateClient(name, rate)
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
	return m, tea.Batch(
		loadClientsCmd(m.db),
		loadProjectsCmd(m.db, 0),
		StatusCmd(fmt.Sprintf("Client %s.", action)),
	)
}

// FieldErrors is how many fields of the open form need fixing, for the
// app's status line.
func (m ClientsModel) FieldErrors() int {
	if m.mode == clientModeForm {
		return len(m.errs)
	}
	return 0
}

// -- View --------------------------------------------------------------------

func (m ClientsModel) View() string {
	w, h := usableWidth(m.width), max(1, m.height-2)
	switch m.mode {
	case clientModeForm:
		return modalOver(m.viewList(), w, h, m.viewForm(w, h))
	case clientModeConfirmDelete:
		if box := m.viewConfirm(w, h); box != nil {
			return modalOver(m.viewList(), w, h, box)
		}
	}
	return m.viewList()
}

// listColWidths returns the NAME and HOURLY RATE column widths so the list
// spans the full available content width.
func (m ClientsModel) listColWidths() (nameCol, rateCol int) {
	avail := usableWidth(m.width) - theme.Gutter
	rateCol = 18
	nameCol = avail - rateCol
	if nameCol < 24 {
		nameCol = 24
	}
	return nameCol, rateCol
}

func (m ClientsModel) viewList() string {
	var sb strings.Builder

	sb.WriteString(StyleTitle.Render("Clients") + "\n\n")

	if len(m.clients) == 0 {
		sb.WriteString(StyleMuted.Render("No clients yet.") + "\n")
		sb.WriteString(StyleHelp.Render("Press n to add one."))
		return sb.String()
	}

	// header — Padding(0,1) is on StyleTableHeader so each cell gets 1 space each side
	nameCol, rateCol := m.listColWidths()
	sb.WriteString(
		RowPrefix(false) +
			StyleTableHeader.Width(nameCol).Render("Name") +
			StyleTableHeader.Width(rateCol).Align(lipgloss.Right).Render("Hourly Rate") +
			"\n",
	)
	sb.WriteString(StyleTableDiv.Render(strings.Repeat("─", usableWidth(m.width))) + "\n")

	for i, c := range m.clients {
		sel := i == m.cursor
		prefix := RowPrefix(sel)
		name := truncate(c.Name, nameCol-3)
		rate := fmt.Sprintf("$%.2f / hr", c.HourlyRate)

		var s lipgloss.Style
		if sel {
			s = StyleTableRowSel
		} else {
			s = StyleTableRow
		}

		sb.WriteString(prefix + s.Width(nameCol).Render(name) + s.Width(rateCol).Align(lipgloss.Right).Render(rate) + "\n")
	}

	return sb.String()
}

// viewForm is the New client or Edit client modal.
func (m ClientsModel) viewForm(w, h int) []string {
	sw := stripWidth(modalInner(theme.ModalWidth, w))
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
