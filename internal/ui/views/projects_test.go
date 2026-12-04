package views

import (
	"strings"
	"testing"

	"github.com/aliasproject/notch/internal/model"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// ── "create a client first" gate ─────────────────────────────────────────────

// ── resolveClientID ──────────────────────────────────────────────────────────

func TestResolveClientID(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}, {ID: 2, Name: "Beta"}}

	t.Run("already resolved is a no-op", func(t *testing.T) {
		m := projectsPane{clients: clients, clientID: 2}
		if err := m.resolveClientID(); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if m.clientID != 2 {
			t.Errorf("clientID changed to %d, want unchanged 2", m.clientID)
		}
	})

	t.Run("blank input requires a selection", func(t *testing.T) {
		inputs := makeProjectInputs(nil, "")
		m := projectsPane{clients: clients, inputs: inputs}
		if err := m.resolveClientID(); err == nil {
			t.Error("want an error for a blank client field")
		}
	})

	t.Run("exact case-insensitive match resolves", func(t *testing.T) {
		inputs := makeProjectInputs(nil, "")
		inputs[projFieldClient].SetValue("acme")
		m := projectsPane{clients: clients, inputs: inputs}
		if err := m.resolveClientID(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.clientID != 1 {
			t.Errorf("clientID = %d, want 1 (Acme)", m.clientID)
		}
	})

	t.Run("no match is an error", func(t *testing.T) {
		inputs := makeProjectInputs(nil, "")
		inputs[projFieldClient].SetValue("Gamma")
		m := projectsPane{clients: clients, inputs: inputs}
		if err := m.resolveClientID(); err == nil {
			t.Error("want an error when the typed text matches no existing client")
		}
	})
}

// ── saveForm validation (pure — returns before touching the DB) ──────────────

func TestProjectsSaveForm_BlankNameRejected(t *testing.T) {
	inputs := makeProjectInputs(nil, "Acme")
	inputs[projFieldName].SetValue("   ")
	m := projectsPane{mode: projectsModeNewProject, clients: []*model.Client{{ID: 1, Name: "Acme"}}, clientID: 1, inputs: inputs}

	got, cmd := m.saveForm()
	if got.errs[projFieldName] != errNameRequired {
		t.Errorf("Name error = %q, want %q", got.errs[projFieldName], errNameRequired)
	}
	if _, ok := got.errs[projFieldClient]; ok {
		t.Error("the client resolves, so it shouldn't have an error")
	}
	if cmd != nil {
		t.Error("want nil cmd on validation failure (no DB touch)")
	}
}

func TestProjectsSaveForm_UnresolvedClientRejected(t *testing.T) {
	inputs := makeProjectInputs(nil, "")
	inputs[projFieldName].SetValue("Website")
	inputs[projFieldClient].SetValue("Nonexistent")
	m := projectsPane{mode: projectsModeNewProject, clients: []*model.Client{{ID: 1, Name: "Acme"}}, inputs: inputs}

	got, cmd := m.saveForm()
	if got.errs[projFieldClient] != errPickListClient {
		t.Errorf("Client error = %q, want %q", got.errs[projFieldClient], errPickListClient)
	}
	if cmd != nil {
		t.Error("want nil cmd on validation failure (no DB touch)")
	}
}

// ── Confirm-delete dispatch ───────────────────────────────────────────────────

func TestProjectsUpdateForm_ConfirmDeleteDispatch(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("y deletes", func(t *testing.T) {
		m := projectsPane{db: d, mode: projectsModeConfirmDelete, projects: []*model.Project{p}, deleteID: p.ID}
		got, cmd := m.updateForm(runeKey('y'))
		if got.mode != projectsModeList {
			t.Errorf("mode after 'y' = %v, want projectsModeList", got.mode)
		}
		if cmd == nil {
			t.Fatal("want a non-nil cmd after deleting")
		}
		cmd()
		projects, _ := d.ListProjects(0)
		if len(projects) != 0 {
			t.Errorf("projects after delete = %+v, want none", projects)
		}
	})

	t.Run("n cancels", func(t *testing.T) {
		p2, err := d.CreateProject(c.ID, "App")
		if err != nil {
			t.Fatal(err)
		}
		m := projectsPane{db: d, mode: projectsModeConfirmDelete, projects: []*model.Project{p2}, deleteID: p2.ID}
		got, cmd := m.updateForm(runeKey('n'))
		if got.mode != projectsModeList {
			t.Errorf("mode after 'n' = %v, want projectsModeList", got.mode)
		}
		if cmd != nil {
			t.Error("want nil cmd when cancelling delete")
		}
		projects, _ := d.ListProjects(0)
		if len(projects) != 1 {
			t.Errorf("project should not be deleted on cancel, got %d projects", len(projects))
		}
	})

	t.Run("esc cancels", func(t *testing.T) {
		m := projectsPane{db: d, mode: projectsModeConfirmDelete}
		got, cmd := m.updateForm(tea.KeyMsg{Type: tea.KeyEsc})
		if got.mode != projectsModeList {
			t.Errorf("mode after esc = %v, want projectsModeList", got.mode)
		}
		if cmd != nil {
			t.Error("want nil cmd on esc")
		}
	})
}

// ── Dropdown ──────────────────────────────────────────────────────────────────

func TestProjectsRebuildClientMatches(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme Corp"}, {ID: 2, Name: "Beta LLC"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{clients: clients, inputs: inputs}

	m.inputs[projFieldClient].SetValue("acme")
	m.rebuildClientMatches()
	if len(m.clientMatches) != 1 || m.clientMatches[0].id != 1 {
		t.Errorf("clientMatches = %+v, want just Acme Corp (no synthetic create option in projects.go)", m.clientMatches)
	}

	m.inputs[projFieldClient].SetValue("")
	m.rebuildClientMatches()
	if len(m.clientMatches) != 2 {
		t.Errorf("clientMatches with empty query = %+v, want both clients", m.clientMatches)
	}
}

func TestProjectsApplyClientSelection(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme Corp"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{clients: clients, inputs: inputs}
	m.inputs[projFieldClient].SetValue("Acme")
	m.rebuildClientMatches()
	m.clientSel = 0
	m.applyClientSelection()

	if m.clientID != 1 {
		t.Errorf("clientID = %d, want 1", m.clientID)
	}
	if m.inputs[projFieldClient].Value() != "Acme Corp" {
		t.Errorf("client input = %q, want %q", m.inputs[projFieldClient].Value(), "Acme Corp")
	}
	if m.showClientDrop {
		t.Error("dropdown should close after applying a selection")
	}
}

// ── selectedProject / listColWidths ──────────────────────────────────────────

// ── Trivial constructors / getters ───────────────────────────────────────────

func TestProjectsIsBusy(t *testing.T) {
	list := projectsPane{mode: projectsModeList}
	if list.IsBusy() {
		t.Error("IsBusy() in list mode = true, want false")
	}
	form := projectsPane{mode: projectsModeNewProject}
	if !form.IsBusy() {
		t.Error("IsBusy() in new-project mode = false, want true")
	}
}

func TestProjectsHelp(t *testing.T) {
	cases := []struct {
		name string
		mode projectsMode
	}{
		{"new", projectsModeNewProject},
		{"edit", projectsModeEditProject},
		{"confirm delete", projectsModeConfirmDelete},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := projectsPane{mode: c.mode}
			if got := m.Help(); len(got) == 0 {
				t.Error("Help() returned no hotkeys")
			}
		})
	}
}

// ── openEdit / openDelete ─────────────────────────────────────────────────────

func TestProjectsOpenEdit_WithClientSet(t *testing.T) {
	p := &model.Project{ID: 1, Name: "Website", Client: &model.Client{ID: 9, Name: "Acme"}}
	m := projectsPane{projects: []*model.Project{p}}
	got := m.openEdit(p)
	if got.mode != projectsModeEditProject {
		t.Fatalf("mode = %v, want projectsModeEditProject", got.mode)
	}
	if got.clientID != 9 {
		t.Errorf("clientID = %d, want 9", got.clientID)
	}
	if got.inputs[projFieldClient].Value() != "Acme" {
		t.Errorf("client input = %q, want %q", got.inputs[projFieldClient].Value(), "Acme")
	}
	if got.inputs[projFieldName].Value() != "Website" {
		t.Errorf("name input = %q, want %q", got.inputs[projFieldName].Value(), "Website")
	}
	if got.focusedInput != projFieldName {
		t.Errorf("focus on %d, want Name: the client is already filled in", got.focusedInput)
	}
}

func TestProjectsOpenEdit_WithNilClientFallsBack(t *testing.T) {
	p := &model.Project{ID: 1, Name: "Website", Client: nil}
	m := projectsPane{projects: []*model.Project{p}}
	got := m.openEdit(p)
	if got.mode != projectsModeEditProject {
		t.Fatalf("mode = %v, want projectsModeEditProject", got.mode)
	}
	if got.clientID != 0 {
		t.Errorf("clientID = %d, want 0 (no client to resolve)", got.clientID)
	}
	if got.inputs[projFieldClient].Value() != "" {
		t.Errorf("client input = %q, want empty", got.inputs[projFieldClient].Value())
	}
}

func TestProjectsOpenDelete(t *testing.T) {
	p := &model.Project{ID: 1, Name: "Website"}
	m := projectsPane{projects: []*model.Project{p}}
	got := m.openDelete(p)
	if got.mode != projectsModeConfirmDelete {
		t.Errorf("mode = %v, want projectsModeConfirmDelete", got.mode)
	}
	if got.deleteFocused {
		t.Error("want Keep it, not Delete, focused when the confirm opens")
	}
}

// ── updateForm ────────────────────────────────────────────────────────────────

func TestProjectsUpdateForm_ClientDropdownNavigation(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}, {ID: 2, Name: "Beta"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{
		mode:         projectsModeNewProject,
		clients:      clients,
		inputs:       inputs,
		focusedInput: projFieldClient,
	}
	m.rebuildClientMatches()

	// The first down opens the suggestions on the first match; the next
	// moves the selection.
	got, _ := m.updateForm(tea.KeyMsg{Type: tea.KeyDown})
	if got.clientSel != 0 || !got.showClientDrop {
		t.Errorf("first down: clientSel = %d, open = %v; want 0 and open", got.clientSel, got.showClientDrop)
	}
	got, _ = got.updateForm(tea.KeyMsg{Type: tea.KeyDown})
	if got.clientSel != 1 {
		t.Errorf("clientSel after down = %d, want 1", got.clientSel)
	}
	if !got.showClientDrop {
		t.Error("showClientDrop should be true after dropdown navigation")
	}

	// Down again is clamped at the last match.
	got, _ = got.updateForm(tea.KeyMsg{Type: tea.KeyDown})
	if got.clientSel != 1 {
		t.Errorf("clientSel after second down = %d, want clamped at 1", got.clientSel)
	}

	// Up moves selection back.
	got, _ = got.updateForm(tea.KeyMsg{Type: tea.KeyUp})
	if got.clientSel != 0 {
		t.Errorf("clientSel after up = %d, want 0", got.clientSel)
	}

	// Up again is clamped at 0.
	got, _ = got.updateForm(tea.KeyMsg{Type: tea.KeyUp})
	if got.clientSel != 0 {
		t.Errorf("clientSel after up at top = %d, want clamped at 0", got.clientSel)
	}
}

func TestProjectsUpdateForm_ConfirmOnClientAppliesSelection(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{
		mode:         projectsModeNewProject,
		clients:      clients,
		inputs:       inputs,
		focusedInput: projFieldClient,
	}
	m.inputs[projFieldClient].Focus()
	m.rebuildClientMatches()
	m.showClientDrop = true // as typing or ↓ leaves it

	got, cmd := m.updateForm(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Error("want nil cmd when confirming a client selection")
	}
	if got.clientID != 1 {
		t.Errorf("clientID = %d, want 1", got.clientID)
	}
	if got.focusedInput != projFieldName {
		t.Errorf("focusedInput = %d, want projFieldName", got.focusedInput)
	}
	if got.showClientDrop {
		t.Error("showClientDrop should be hidden after confirming a client selection")
	}
	if !got.inputs[projFieldName].Focused() {
		t.Error("name input should be focused after confirming a client selection")
	}
	if got.inputs[projFieldClient].Focused() {
		t.Error("client input should be blurred after confirming a client selection")
	}
}

func TestProjectsUpdateForm_ConfirmOnNameDispatchesSave(t *testing.T) {
	inputs := makeProjectInputs(nil, "")
	// Leave the name blank so saveForm hits its cheap validation-error return
	// rather than touching the DB.
	m := projectsPane{
		mode:         projectsModeNewProject,
		clients:      []*model.Client{{ID: 1, Name: "Acme"}},
		clientID:     1,
		inputs:       inputs,
		focusedInput: projFieldName,
	}
	got, _ := m.updateForm(tea.KeyMsg{Type: tea.KeyEnter})
	if got.errs[projFieldName] != errNameRequired {
		t.Error("want saveForm's blank-name validation error to surface via updateForm dispatch")
	}
}

func TestProjectsUpdateForm_Cancel(t *testing.T) {
	m := projectsPane{mode: projectsModeNewProject, inputs: makeProjectInputs(nil, ""), errs: fieldErrors{projFieldName: "boom"}}
	got, cmd := m.updateForm(tea.KeyMsg{Type: tea.KeyEsc})
	if got.mode != projectsModeList {
		t.Errorf("mode = %v, want projectsModeList", got.mode)
	}
	if len(got.errs) != 0 {
		t.Errorf("errs = %v, want cleared", got.errs)
	}
	if cmd != nil {
		t.Error("want nil cmd on cancel")
	}
}

func TestProjectsUpdateForm_NextFieldTogglesFocus(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{mode: projectsModeNewProject, clients: clients, inputs: inputs, focusedInput: projFieldClient}
	m.inputs[projFieldClient].Focus()

	got, _ := m.updateForm(tea.KeyMsg{Type: tea.KeyTab})
	if got.focusedInput != projFieldName {
		t.Errorf("focusedInput after tab from client = %d, want projFieldName", got.focusedInput)
	}
	if !got.inputs[projFieldName].Focused() {
		t.Error("name input should be focused after tab")
	}
	if got.showClientDrop {
		t.Error("dropdown should be hidden once focus leaves the client field")
	}

	// Then Save, Cancel, and round to Client again.
	for _, want := range []int{projFieldSave, projFieldCancel, projFieldClient} {
		got, _ = got.updateForm(tea.KeyMsg{Type: tea.KeyTab})
		if got.focusedInput != want {
			t.Errorf("focusedInput after tab = %d, want %d", got.focusedInput, want)
		}
	}
	if !got.inputs[projFieldClient].Focused() {
		t.Error("client input should be focused again")
	}
}

func TestProjectsUpdateForm_PrevFieldTogglesFocus(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{mode: projectsModeNewProject, clients: clients, inputs: inputs, focusedInput: projFieldName}
	m.inputs[projFieldName].Focus()

	got, _ := m.updateForm(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got.focusedInput != projFieldClient {
		t.Errorf("focusedInput after shift+tab from name = %d, want projFieldClient", got.focusedInput)
	}

	got2, _ := got.updateForm(tea.KeyMsg{Type: tea.KeyShiftTab})
	if got2.focusedInput != projFieldCancel {
		t.Errorf("focusedInput after shift+tab from client = %d, want projFieldCancel (wrapped)", got2.focusedInput)
	}
}

func TestProjectsUpdateForm_DefaultForwardsToFocusedInput(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{
		mode:         projectsModeNewProject,
		clients:      clients,
		inputs:       inputs,
		focusedInput: projFieldClient,
		clientID:     1,
	}
	m.inputs[projFieldClient].Focus()

	got, _ := m.updateForm(runeKey('a'))
	if got.inputs[projFieldClient].Value() != "a" {
		t.Errorf("client input = %q, want %q", got.inputs[projFieldClient].Value(), "a")
	}
	if got.clientID != 0 {
		t.Errorf("clientID = %d, want reset to 0 after editing the client field", got.clientID)
	}

	// Typing into the name field should not touch clientID or the dropdown.
	m2 := projectsPane{
		mode:         projectsModeNewProject,
		clients:      clients,
		inputs:       makeProjectInputs(nil, ""),
		focusedInput: projFieldName,
		clientID:     1,
	}
	m2.inputs[projFieldName].Focus()
	got2, _ := m2.updateForm(runeKey('x'))
	if got2.inputs[projFieldName].Value() != "x" {
		t.Errorf("name input = %q, want %q", got2.inputs[projFieldName].Value(), "x")
	}
	if got2.clientID != 1 {
		t.Errorf("clientID = %d, want unchanged when typing in the name field", got2.clientID)
	}
}

// ── saveForm (DB round trips) ─────────────────────────────────────────────────

func TestProjectsSaveForm_CreateSuccess(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	inputs := makeProjectInputs(nil, "")
	inputs[projFieldName].SetValue("Website")
	m := projectsPane{db: d, mode: projectsModeNewProject, clients: []*model.Client{c}, clientID: c.ID, inputs: inputs}

	got, cmd := m.saveForm()
	if got.mode != projectsModeList {
		t.Errorf("mode = %v, want projectsModeList after successful save", got.mode)
	}
	if cmd == nil {
		t.Fatal("want a non-nil cmd on successful create")
	}
	projects, err := d.ListProjects(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].Name != "Website" {
		t.Errorf("projects = %+v, want one project named Website", projects)
	}
}

func TestProjectsSaveForm_CreateError(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProject(c.ID, "Website"); err != nil {
		t.Fatal(err)
	}

	inputs := makeProjectInputs(nil, "")
	inputs[projFieldName].SetValue("Website") // duplicate (client, name)
	m := projectsPane{db: d, mode: projectsModeNewProject, clients: []*model.Client{c}, clientID: c.ID, inputs: inputs}

	got, cmd := m.saveForm()
	if got.errs[projFieldName] != errProjectTaken {
		t.Errorf("Name error = %q, want %q on a duplicate project name", got.errs[projFieldName], errProjectTaken)
	}
	if cmd != nil {
		t.Error("want nil cmd when CreateProject fails")
	}
	if got.mode != projectsModeNewProject {
		t.Errorf("mode = %v, want to stay projectsModeNewProject on error", got.mode)
	}
}

func TestProjectsSaveForm_EditSuccess(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}

	inputs := makeProjectInputs(p, c.Name)
	inputs[projFieldName].SetValue("Website Redesign")
	m := projectsPane{
		db: d, mode: projectsModeEditProject,
		clients: []*model.Client{c}, projects: []*model.Project{p},
		clientID: c.ID, inputs: inputs, editingID: p.ID,
	}

	got, cmd := m.saveForm()
	if got.mode != projectsModeList {
		t.Errorf("mode = %v, want projectsModeList after successful update", got.mode)
	}
	if cmd == nil {
		t.Fatal("want a non-nil cmd on successful update")
	}
	updated, err := d.GetProject(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Website Redesign" {
		t.Errorf("project name = %q, want %q", updated.Name, "Website Redesign")
	}
}

func TestProjectsSaveForm_EditError(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := d.CreateProject(c.ID, "App")
	if err != nil {
		t.Fatal(err)
	}

	// Rename p2 to collide with p1's (client, name) pair.
	inputs := makeProjectInputs(p2, c.Name)
	inputs[projFieldName].SetValue("Website")
	m := projectsPane{
		db: d, mode: projectsModeEditProject,
		clients: []*model.Client{c}, projects: []*model.Project{p2},
		clientID: c.ID, inputs: inputs, editingID: p2.ID,
	}

	got, cmd := m.saveForm()
	if got.errs[projFieldName] != errProjectTaken {
		t.Errorf("Name error = %q, want %q on a duplicate name during update", got.errs[projFieldName], errProjectTaken)
	}
	if cmd != nil {
		t.Error("want nil cmd when UpdateProject fails")
	}
	// The refused name mustn't reach the list, which shares the project.
	if got.projects[0].Name != "App" {
		t.Errorf("list shows %q after a refused rename, want App", got.projects[0].Name)
	}
	_ = p1
}

// Edit project saves to the project it opened for, even when a reload
// under it moves the cursor; when that project is gone it closes and
// says so.
func TestProjectsEditForm_SavesToTheProjectItOpenedFor(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	webP, _ := d.CreateProject(c.ID, "Web")
	appP, _ := d.CreateProject(c.ID, "App")
	web, _ := d.GetProject(webP.ID) // with its client, as the tab loads them
	app, _ := d.GetProject(appP.ID)
	m := projectsPane{db: d, clients: []*model.Client{c}, projects: []*model.Project{web, app}}
	m = m.openEdit(web)
	m, _ = m.setData([]*model.Client{c}, []*model.Project{app, web})
	m.inputs[projFieldName].SetValue("Website")
	got, _ := m.saveForm()
	if got.mode != projectsModeList {
		t.Fatalf("mode = %v, errs %v; want it saved", got.mode, got.errs)
	}
	if p, _ := d.GetProject(web.ID); p.Name != "Website" {
		t.Errorf("Web is now %q, want Website", p.Name)
	}
	if p, _ := d.GetProject(app.ID); p.Name != "App" {
		t.Errorf("App is now %q, want it untouched", p.Name)
	}

	m = got.openEdit(web)
	if err := d.DeleteProject(m.editingID); err != nil {
		t.Fatal(err)
	}
	got, cmd := m.saveForm()
	if got.mode != projectsModeList || cmd == nil {
		t.Fatalf("mode %v; want the form closed when its project is gone", got.mode)
	}
	found := false
	for _, msg := range runCmd(t, cmd) {
		found = found || msg == ErrMsg(errProjectGone)
	}
	if !found {
		t.Errorf("want %q", errProjectGone)
	}
}

func TestProjectsSaveForm_UnknownModeFallsThrough(t *testing.T) {
	// saveForm's switch only handles projectsModeNewProject and
	// projectsModeEditProject; any other mode (unreachable via the normal UI
	// flow, since updateForm only calls saveForm from those two modes) falls
	// through to the trailing "return m, nil".
	inputs := makeProjectInputs(nil, "")
	inputs[projFieldName].SetValue("Website")
	m := projectsPane{mode: projectsModeList, clients: []*model.Client{{ID: 1, Name: "Acme"}}, clientID: 1, inputs: inputs}

	got, cmd := m.saveForm()
	if got.mode != projectsModeList {
		t.Errorf("mode = %v, want unchanged projectsModeList", got.mode)
	}
	if cmd != nil {
		t.Error("want nil cmd for a mode saveForm doesn't handle")
	}
}

// ── doDelete ──────────────────────────────────────────────────────────────────

func TestProjectsDoDelete_Success(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := d.CreateProject(c.ID, "App")
	if err != nil {
		t.Fatal(err)
	}

	m := projectsPane{db: d, mode: projectsModeConfirmDelete, projects: []*model.Project{p1, p2}, deleteID: p2.ID}
	got, cmd := m.doDelete()
	if got.mode != projectsModeList {
		t.Errorf("mode = %v, want projectsModeList", got.mode)
	}
	if cmd == nil {
		t.Fatal("want a non-nil cmd on successful delete")
	}
}

func TestProjectsDoDelete_GoneProjectSaysSo(t *testing.T) {
	// The loaded list still has the project; the database doesn't.
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	p, _ := d.CreateProject(c.ID, "Web")
	m := projectsPane{db: d, mode: projectsModeConfirmDelete, projects: []*model.Project{p}, deleteID: p.ID}
	if err := d.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	got, cmd := m.doDelete()
	if got.mode != projectsModeList {
		t.Errorf("mode = %v, want projectsModeList", got.mode)
	}
	found := false
	for _, msg := range runCmd(t, cmd) {
		found = found || msg == ErrMsg(errProjectGone)
		if s, ok := msg.(StatusMsg); ok {
			t.Errorf("status %q for a project already gone", s)
		}
	}
	if !found {
		t.Errorf("want %q when the project is gone", errProjectGone)
	}
}

func TestProjectsDoDelete_Error(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	m := projectsPane{db: d, projects: []*model.Project{p}}
	_, cmd := m.doDelete()
	if cmd == nil {
		t.Fatal("want a non-nil error cmd when DeleteProject fails")
	}
	msg := cmd()
	if _, ok := msg.(ErrMsg); !ok {
		t.Errorf("cmd() produced %T, want ErrMsg", msg)
	}
}

// ── rebuildClientMatches / applyClientSelection edge cases ───────────────────

func TestProjectsRebuildClientMatches_ClampsSelectionWhenMatchesShrink(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme Corp"}, {ID: 2, Name: "Acme Two"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{clients: clients, inputs: inputs}
	m.rebuildClientMatches() // 2 matches
	m.clientSel = 1

	m.inputs[projFieldClient].SetValue("nonexistent")
	m.rebuildClientMatches() // 0 matches now; clientSel must clamp back to 0
	if m.clientSel != 0 {
		t.Errorf("clientSel = %d, want clamped to 0 when matches shrink below the old selection", m.clientSel)
	}
}

func TestProjectsApplyClientSelection_NoMatchesIsNoop(t *testing.T) {
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{inputs: inputs, showClientDrop: true}
	m.applyClientSelection()
	if m.clientID != 0 {
		t.Errorf("clientID = %d, want unchanged 0 when there are no matches", m.clientID)
	}
	if !m.showClientDrop {
		t.Error("showClientDrop should be left untouched by the early return")
	}
}

// ── viewForm ──────────────────────────────────────────────────────────────────

func viewText(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) }

func TestProjectsView_ConfirmDeleteNamesProjectAndClient(t *testing.T) {
	p := &model.Project{ID: 1, Name: "Website", Client: &model.Client{Name: "Acme"}}
	m := projectsPane{mode: projectsModeConfirmDelete, projects: []*model.Project{p}, deleteID: p.ID}
	got := viewText(m.viewConfirm(96, 28))
	for _, want := range []string{"Delete project?", "“Website”", "Acme", "Its time entries go too.", "Keep it"} {
		if !strings.Contains(got, want) {
			t.Errorf("View() in confirm-delete mode missing %q; got %q", want, got)
		}
	}
}

func TestProjectsViewForm_TitlesByMode(t *testing.T) {
	newM := projectsPane{mode: projectsModeNewProject, inputs: makeProjectInputs(nil, "")}
	if got := viewText(newM.viewForm(96, 28)); !strings.Contains(got, "New project") {
		t.Errorf("viewForm() in new mode = %q, want it to contain %q", got, "New project")
	}

	editM := projectsPane{mode: projectsModeEditProject, inputs: makeProjectInputs(nil, "")}
	if got := viewText(editM.viewForm(96, 28)); !strings.Contains(got, "Edit project") {
		t.Errorf("viewForm() in edit mode = %q, want it to contain %q", got, "Edit project")
	}
}

func TestProjectsViewForm_DropdownRenders(t *testing.T) {
	clients := []*model.Client{{ID: 1, Name: "Acme"}, {ID: 2, Name: "Beta"}}
	inputs := makeProjectInputs(nil, "")
	m := projectsPane{
		mode:    projectsModeNewProject,
		clients: clients, inputs: inputs,
		focusedInput: projFieldClient, showClientDrop: true,
	}
	m.rebuildClientMatches()

	got := viewText(m.viewForm(96, 28))
	if !strings.Contains(got, "Acme") || !strings.Contains(got, "Beta") || !strings.Contains(got, "↑↓ choose · enter pick") {
		t.Errorf("viewForm() with suggestions open = %q, want both client names listed", got)
	}
}

func TestProjectsViewForm_ErrorsSitUnderTheirFields(t *testing.T) {
	m := projectsPane{mode: projectsModeNewProject, inputs: makeProjectInputs(nil, "")}
	m, _ = m.saveForm()
	if m.FieldErrors() != 2 {
		t.Fatalf("FieldErrors() = %d, want 2 (Client and Name)", m.FieldErrors())
	}
	lines := strings.Split(viewText(m.viewForm(96, 28)), "\n")
	for _, c := range []struct{ label, msg string }{{"Client", errPickClient}, {"Name", errNameRequired}} {
		found := false
		for i, l := range lines[:len(lines)-1] {
			if strings.Contains(l, c.label) && strings.Contains(lines[i+1], "✕ "+c.msg) {
				found = true
			}
		}
		if !found {
			t.Errorf("want %q under %s; got %q", "✕ "+c.msg, c.label, lines)
		}
	}
}

func TestProjectsRenderField_FocusedAndUnfocused(t *testing.T) {
	inputs := makeProjectInputs(nil, "")
	inputs[projFieldClient].SetValue("Acme")
	inputs[projFieldName].SetValue("Website")
	m := projectsPane{mode: projectsModeNewProject, inputs: inputs, focusedInput: projFieldClient}

	got := viewText(m.viewForm(96, 28))
	if !strings.Contains(got, "Acme") || !strings.Contains(got, "Website") {
		t.Errorf("viewForm() = %q, want both field values rendered regardless of focus", got)
	}
}

// The confirm deletes the project it opened for, even when a reload under
// it moves the cursor; when that project is gone, it closes and says so.
func TestProjectsConfirm_DeletesTheProjectItOpenedFor(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	web, _ := d.CreateProject(c.ID, "Web")
	app, _ := d.CreateProject(c.ID, "App")
	m := projectsPane{db: d, projects: []*model.Project{web, app}}
	m = m.openDelete(web)
	m, _ = m.setData([]*model.Client{c}, []*model.Project{app, web})
	_, cmd := m.updateConfirm(runeKey('y'))
	if cmd == nil {
		t.Fatal("want the delete to run")
	}
	projects, _ := d.ListProjects(0)
	if len(projects) != 1 || projects[0].ID != app.ID {
		t.Errorf("projects = %v, want only App left", projects)
	}

	m = projectsPane{db: d, projects: []*model.Project{app}}
	m = m.openDelete(app)
	got, cmd := m.setData([]*model.Client{c}, nil)
	if got.mode != projectsModeList || cmd == nil || cmd() != ErrMsg(errProjectGone) {
		t.Errorf("mode %v; want the confirm closed with %q when its project is gone", got.mode, errProjectGone)
	}
}

// An exact client name wins on tab over a name that sorts before it
// ("ACME Corp" before "Acme" in the database's order).
func TestProjectsForm_ExactClientNameWins(t *testing.T) {
	d := newTestDB(t)
	corp, _ := d.CreateClient("ACME Corp", 0)
	acme, _ := d.CreateClient("Acme", 0)
	clients, _ := d.ListClients()
	if clients[0].ID != corp.ID {
		t.Fatalf("setup: want ACME Corp listed first, got %q", clients[0].Name)
	}
	m := projectsPane{db: d, clients: clients}
	m = m.openNew(nil).focus(projFieldClient)
	for _, r := range "Acme" {
		m, _ = m.updateForm(runeKey(r))
	}
	m, _ = m.updateForm(tea.KeyMsg{Type: tea.KeyTab})
	if m.clientID != acme.ID || m.inputs[projFieldClient].Value() != "Acme" {
		t.Errorf("Client = %q (id %d), want Acme", m.inputs[projFieldClient].Value(), m.clientID)
	}
}

// esc and n keep, in every confirm.
func TestConfirms_NKeeps(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	cm := ClientsModel{db: d, mode: clientModeConfirmDelete, clients: []*model.Client{c}, deleteID: c.ID}
	if got, cmd := cm.updateConfirm(runeKey('n')); got.mode != clientModeList || cmd != nil {
		t.Errorf("Clients: n gave mode %v, cmd %v; want kept", got.mode, cmd)
	}
	tm, _, _ := confirmTimers(t)
	tm, _ = tm.updateList(runeKey('d'))
	if got, cmd := tm.updateConfirm(runeKey('n')); got.mode != timersModeList || cmd != nil {
		t.Errorf("Timers: n gave mode %v, cmd %v; want kept", got.mode, cmd)
	}
	if clients, _ := d.ListClients(); len(clients) != 1 {
		t.Error("n deleted the client")
	}
}

// "Acme" picks Acme over acme in the Project form too.
func TestProjectsForm_ExactCaseWinsOverOtherCase(t *testing.T) {
	d := newTestDB(t)
	upper, _ := d.CreateClient("Acme", 0)
	lower, _ := d.CreateClient("acme", 0)
	clients, _ := d.ListClients()
	for typed, want := range map[string]int64{"Acme": upper.ID, "acme": lower.ID} {
		m := projectsPane{db: d, clients: clients}
		m = m.openNew(nil).focus(projFieldClient)
		for _, r := range typed {
			m, _ = m.updateForm(runeKey(r))
		}
		m, _ = m.updateForm(tea.KeyMsg{Type: tea.KeyTab})
		if m.clientID != want {
			t.Errorf("typed %q: client %d, want %d", typed, m.clientID, want)
		}
	}
}
