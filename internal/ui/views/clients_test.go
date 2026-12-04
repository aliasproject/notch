package views

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func newTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// ── List navigation ──────────────────────────────────────────────────────────

func TestClientsUpdateList_CursorBounds(t *testing.T) {
	m := ClientsModel{clients: []*model.Client{
		{ID: 1, Name: "A"}, {ID: 2, Name: "B"},
	}}

	m, _ = m.updateList(tea.KeyMsg{Type: tea.KeyUp})
	if m.cursor != 0 {
		t.Errorf("cursor after up at top = %d, want 0 (clamped)", m.cursor)
	}

	m, _ = m.updateList(tea.KeyMsg{Type: tea.KeyDown})
	m, _ = m.updateList(tea.KeyMsg{Type: tea.KeyDown})
	if m.cursor != 1 {
		t.Errorf("cursor after two downs with 2 clients = %d, want 1 (clamped at end)", m.cursor)
	}
}

func TestClientsUpdateList_UpDecrementsWhenNotAtTop(t *testing.T) {
	m := ClientsModel{clients: []*model.Client{{ID: 1}, {ID: 2}}, cursor: 1}
	got, _ := m.updateList(tea.KeyMsg{Type: tea.KeyUp})
	if got.cursor != 0 {
		t.Errorf("cursor after up from 1 = %d, want 0", got.cursor)
	}
}

func TestClientsUpdateList_DeleteRequiresNonEmptyList(t *testing.T) {
	empty := ClientsModel{}
	got, _ := empty.updateList(runeKey('d'))
	if got.mode == clientModeConfirmDelete {
		t.Error("'d' on an empty client list should not enter confirm mode")
	}

	nonEmpty := ClientsModel{clients: []*model.Client{{ID: 1, Name: "A"}}}
	got2, _ := nonEmpty.updateList(runeKey('d'))
	if got2.mode != clientModeConfirmDelete {
		t.Errorf("'d' with clients present: mode = %v, want clientModeConfirmDelete", got2.mode)
	}
}

func TestClientsUpdateList_NewOpensForm(t *testing.T) {
	m := ClientsModel{}
	got, _ := m.updateList(runeKey('n'))
	if got.mode != clientModeForm {
		t.Errorf("mode after 'n' = %v, want clientModeForm", got.mode)
	}
	if got.editingID != 0 {
		t.Errorf("editingID for a new client = %d, want 0", got.editingID)
	}
}

func TestClientsUpdateList_EditOpensPrepopulatedForm(t *testing.T) {
	m := ClientsModel{clients: []*model.Client{{ID: 7, Name: "Acme", HourlyRate: 88.5}}, cursor: 0}
	got, _ := m.updateList(runeKey('e'))
	if got.mode != clientModeForm {
		t.Errorf("mode after 'e' = %v, want clientModeForm", got.mode)
	}
	if got.editingID != 7 {
		t.Errorf("editingID = %d, want 7", got.editingID)
	}
	if got.inputs[clientFieldName].Value() != "Acme" {
		t.Errorf("name field = %q, want %q", got.inputs[clientFieldName].Value(), "Acme")
	}
	if got.inputs[clientFieldRate].Value() != "88.50" {
		t.Errorf("rate field = %q, want %q", got.inputs[clientFieldRate].Value(), "88.50")
	}
}

// ── Form validation (pure — returns before touching the DB) ──────────────────

func TestClientsSubmitForm_BlankNameRejected(t *testing.T) {
	m := ClientsModel{}.openForm(nil)
	m.inputs[clientFieldName].SetValue("   ")
	m.inputs[clientFieldRate].SetValue("50")

	got, cmd := m.submitForm()
	if got.errs[clientFieldName] != errNameRequired {
		t.Errorf("Name error = %q, want %q", got.errs[clientFieldName], errNameRequired)
	}
	if got.FieldErrors() != 1 {
		t.Errorf("FieldErrors() = %d, want 1", got.FieldErrors())
	}
	if got.mode != clientModeForm {
		t.Errorf("mode after failed validation = %v, want to stay clientModeForm", got.mode)
	}
	if cmd != nil {
		t.Error("want nil cmd on validation failure (no DB touch)")
	}
}

func TestClientsSubmitForm_InvalidRateRejected(t *testing.T) {
	cases := []string{"not-a-number", "-5", "NaN", "1e308", "2000000"}
	for _, rate := range cases {
		m := ClientsModel{}.openForm(nil)
		m.inputs[clientFieldName].SetValue("Acme")
		m.inputs[clientFieldRate].SetValue(rate)

		got, cmd := m.submitForm()
		if got.errs[clientFieldRate] != errRate {
			t.Errorf("rate %q: Rate error = %q, want %q", rate, got.errs[clientFieldRate], errRate)
		}
		if _, ok := got.errs[clientFieldName]; ok {
			t.Errorf("rate %q: the name is fine, but it has an error too", rate)
		}
		if cmd != nil {
			t.Errorf("rate %q: want nil cmd on validation failure", rate)
		}
	}
}

func TestClientsSubmitForm_BlankRateDefaultsToZero(t *testing.T) {
	d := newTestDB(t)
	m := ClientsModel{db: d}.openForm(nil)
	m.inputs[clientFieldName].SetValue("Acme")
	m.inputs[clientFieldRate].SetValue("")

	got, cmd := m.submitForm()
	if len(got.errs) != 0 {
		t.Errorf("unexpected validation errors: %v", got.errs)
	}
	if cmd == nil {
		t.Fatal("want a non-nil save cmd on success")
	}
	cmd() // execute the batched save + reload
	clients, err := d.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].HourlyRate != 0 {
		t.Errorf("clients = %+v, want one client with rate 0", clients)
	}
}

func TestClientsSubmitForm_EditExistingClientUpdatesAndReportsAction(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 50)
	if err != nil {
		t.Fatal(err)
	}

	m := ClientsModel{db: d}.openForm(c)
	m.inputs[clientFieldName].SetValue("Acme Renamed")
	m.inputs[clientFieldRate].SetValue("99.00")

	got, cmd := m.submitForm()
	if len(got.errs) != 0 {
		t.Fatalf("unexpected validation errors: %v", got.errs)
	}
	if got.mode != clientModeList {
		t.Errorf("mode after successful edit = %v, want clientModeList", got.mode)
	}
	if cmd == nil {
		t.Fatal("want a non-nil save cmd on success")
	}
	cmd()

	clients, err := d.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].Name != "Acme Renamed" || clients[0].HourlyRate != 99 {
		t.Errorf("clients = %+v, want one client renamed to Acme Renamed with rate 99", clients)
	}
}

func TestClientsSubmitForm_DBErrorReportsErrCmd(t *testing.T) {
	d := newTestDB(t)
	d.Close() // force CreateClient to fail

	m := ClientsModel{db: d}.openForm(nil)
	m.inputs[clientFieldName].SetValue("Acme")
	m.inputs[clientFieldRate].SetValue("10")

	got, cmd := m.submitForm()
	if got.mode != clientModeForm {
		t.Errorf("mode = %v, want the form kept open", got.mode)
	}
	if cmd == nil {
		t.Fatal("want an ErrCmd when the DB save fails")
	}
	if msg, ok := cmd().(ErrMsg); !ok || !strings.Contains(string(msg), "Save failed:") {
		t.Errorf("cmd() = %#v, want an ErrMsg starting %q", cmd(), "Save failed:")
	}
}

func TestClientsSubmitForm_TakenNameIsANameError(t *testing.T) {
	d := newTestDB(t)
	if _, err := d.CreateClient("Acme", 50); err != nil {
		t.Fatal(err)
	}
	m := ClientsModel{db: d}.openForm(nil)
	m.inputs[clientFieldName].SetValue("Acme")

	got, cmd := m.submitForm()
	if got.errs[clientFieldName] != errClientTaken || cmd != nil {
		t.Errorf("errs = %v, cmd = %v; want %q under Name and no cmd", got.errs, cmd, errClientTaken)
	}
}

func TestClientsUpdateForm_TypingClearsThatFieldsError(t *testing.T) {
	m := ClientsModel{}.openForm(nil)
	m.inputs[clientFieldRate].SetValue("x")
	m, _ = m.submitForm()
	if len(m.errs) != 2 {
		t.Fatalf("errs = %v, want Name and Rate", m.errs)
	}
	m, _ = m.updateForm(runeKey('A'))
	if _, ok := m.errs[clientFieldName]; ok {
		t.Error("typing in Name should clear its error")
	}
	if m.errs[clientFieldRate] != errRate {
		t.Error("typing in Name shouldn't clear Rate's error")
	}
}

// ── Confirm-delete flow ───────────────────────────────────────────────────────

func TestClientsUpdateConfirm_YDeletes(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}

	m := ClientsModel{db: d, mode: clientModeConfirmDelete, clients: []*model.Client{c}, cursor: 0, deleteID: c.ID}
	got, cmd := m.updateConfirm(runeKey('y'))
	if got.mode != clientModeConfirmDelete && got.mode != clientModeList {
		t.Fatalf("unexpected mode after 'y': %v", got.mode)
	}
	if got.mode != clientModeList {
		t.Errorf("mode after 'y' = %v, want clientModeList (confirmation should close)", got.mode)
	}
	if cmd == nil {
		t.Fatal("want a non-nil cmd after deleting")
	}
	cmd()
	clients, _ := d.ListClients()
	if len(clients) != 0 {
		t.Errorf("clients after delete = %+v, want none", clients)
	}
}

func TestClientsUpdateConfirm_OtherKeyCancels(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	m := ClientsModel{db: d, mode: clientModeConfirmDelete, clients: []*model.Client{c}, cursor: 0, deleteID: c.ID}

	got, cmd := m.updateConfirm(tea.KeyMsg{Type: tea.KeyEsc})
	if got.mode != clientModeList {
		t.Errorf("mode after cancel = %v, want clientModeList", got.mode)
	}
	if cmd != nil {
		t.Error("want nil cmd when cancelling delete")
	}
	clients, _ := d.ListClients()
	if len(clients) != 1 {
		t.Errorf("client should not be deleted on cancel, got %d clients", len(clients))
	}
}

func TestClientsUpdateConfirm_YWithTheClientGoneSaysSo(t *testing.T) {
	// The loaded list still has the client; the database doesn't.
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	m := ClientsModel{db: d, mode: clientModeConfirmDelete, clients: []*model.Client{c}, deleteID: c.ID}
	if err := d.DeleteClient(c.ID); err != nil {
		t.Fatal(err)
	}
	got, cmd := m.updateConfirm(runeKey('y'))
	if got.mode != clientModeList {
		t.Errorf("mode = %v, want clientModeList", got.mode)
	}
	found := false
	for _, msg := range runCmd(t, cmd) {
		found = found || msg == ErrMsg(errClientGone)
		if s, ok := msg.(StatusMsg); ok {
			t.Errorf("status %q for a client already gone", s)
		}
	}
	if !found {
		t.Errorf("want %q when the client is gone", errClientGone)
	}
}

func TestClientsUpdateConfirm_YWithDBErrorReportsErrCmd(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	d.Close() // force DeleteClient to fail

	m := ClientsModel{db: d, mode: clientModeConfirmDelete, clients: []*model.Client{c}, cursor: 0, deleteID: c.ID}
	got, cmd := m.updateConfirm(runeKey('y'))
	if got.mode != clientModeList {
		t.Errorf("mode after DB error = %v, want clientModeList", got.mode)
	}
	if cmd == nil {
		t.Fatal("want a non-nil ErrCmd when DeleteClient fails")
	}
	msg := cmd()
	if _, ok := msg.(ErrMsg); !ok {
		t.Errorf("cmd() = %T, want ErrMsg", msg)
	}
}

// ── padRight / listColWidths ─────────────────────────────────────────────────

func TestPadRight(t *testing.T) {
	cases := []struct {
		s     string
		width int
		want  string
	}{
		{"hi", 5, "hi   "},
		{"hello", 5, "hello"},
		{"hello world", 5, "hello"},
		{"", 3, "   "},
	}
	for _, c := range cases {
		if got := padRight(c.s, c.width); got != c.want {
			t.Errorf("padRight(%q, %d) = %q, want %q", c.s, c.width, got, c.want)
		}
	}
}

func TestClientsListColWidths_SpansAvailableWidth(t *testing.T) {
	m := ClientsModel{width: 100}
	nameCol, rateCol := m.listColWidths()
	if nameCol < 24 {
		t.Errorf("nameCol = %d, want >= 24 (minimum floor)", nameCol)
	}
	if rateCol != 18 {
		t.Errorf("rateCol = %d, want fixed 18", rateCol)
	}
}

func TestClientsListColWidths_ClampsToMinimumWhenNarrow(t *testing.T) {
	m := ClientsModel{width: 30}
	nameCol, _ := m.listColWidths()
	if nameCol != 24 {
		t.Errorf("nameCol at width 30 = %d, want 24 (clamped floor)", nameCol)
	}
}

// ── Constructor / small accessors ────────────────────────────────────────────

func TestNewClients(t *testing.T) {
	d := newTestDB(t)
	m := NewClients(d)
	if m.mode != clientModeList {
		t.Errorf("NewClients mode = %v, want clientModeList", m.mode)
	}
	if m.db != d {
		t.Error("NewClients did not retain the given *db.DB")
	}
}

func TestClientsInit_LoadsClients(t *testing.T) {
	d := newTestDB(t)
	if _, err := d.CreateClient("Acme", 50); err != nil {
		t.Fatal(err)
	}
	m := NewClients(d)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() returned a nil cmd")
	}
	msg := cmd()
	loaded, ok := msg.(clientsLoadedMsg)
	if !ok {
		t.Fatalf("Init cmd produced %T, want clientsLoadedMsg", msg)
	}
	if len(loaded.clients) != 1 || loaded.clients[0].Name != "Acme" {
		t.Errorf("loaded.clients = %+v, want one client named Acme", loaded.clients)
	}
}

func TestClientsIsBusy(t *testing.T) {
	cases := []struct {
		mode clientMode
		want bool
	}{
		{clientModeList, false},
		{clientModeForm, true},
		{clientModeConfirmDelete, true},
	}
	for _, c := range cases {
		m := ClientsModel{mode: c.mode}
		if got := m.IsBusy(); got != c.want {
			t.Errorf("IsBusy() with mode %v = %v, want %v", c.mode, got, c.want)
		}
	}
}

func TestClientsHelp(t *testing.T) {
	cases := []struct {
		mode      clientMode
		wantKey   string
		wantLabel string
	}{
		{clientModeForm, "tab", "next field"},
		{clientModeConfirmDelete, "y", "delete"},
		{clientModeList, "n", "new"},
	}
	for _, c := range cases {
		m := ClientsModel{mode: c.mode}
		got := m.Help()
		found := false
		for _, h := range got {
			if h.Key == c.wantKey && h.Label == c.wantLabel {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Help() with mode %v = %v, want a hotkey {%q, %q}", c.mode, got, c.wantKey, c.wantLabel)
		}
	}
}

func TestClientsSetSize(t *testing.T) {
	m := ClientsModel{}
	m.SetSize(120, 40)
	if m.width != 120 || m.height != 40 {
		t.Errorf("after SetSize(120, 40): width=%d height=%d, want 120, 40", m.width, m.height)
	}
}

// ── Update: top-level dispatch ───────────────────────────────────────────────

func TestClientsUpdate_ClientsLoadedMsgClampsCursor(t *testing.T) {
	m := ClientsModel{cursor: 5}
	got, cmd := m.Update(clientsLoadedMsg{clients: []*model.Client{{ID: 1}, {ID: 2}}})
	if got.cursor != 1 {
		t.Errorf("cursor after loading with an out-of-range cursor = %d, want 1 (clamped)", got.cursor)
	}
	if cmd != nil {
		t.Error("want nil cmd from clientsLoadedMsg handling")
	}
}

func TestClientsUpdate_ClientsLoadedMsgLeavesInRangeCursorAlone(t *testing.T) {
	m := ClientsModel{cursor: 0}
	got, _ := m.Update(clientsLoadedMsg{clients: nil})
	if got.cursor != 0 {
		t.Errorf("cursor = %d, want 0 (cursor > 0 guard should skip clamp)", got.cursor)
	}

	m2 := ClientsModel{cursor: 1}
	got2, _ := m2.Update(clientsLoadedMsg{clients: []*model.Client{{ID: 1}, {ID: 2}, {ID: 3}}})
	if got2.cursor != 1 {
		t.Errorf("cursor = %d, want 1 (already in range, untouched)", got2.cursor)
	}
}

func TestClientsUpdate_KeyMsgDispatchesByMode(t *testing.T) {
	// list mode: 'n' should open the form, same as calling updateList directly.
	listM := ClientsModel{mode: clientModeList}
	got, _ := listM.Update(runeKey('n'))
	if got.mode != clientModeForm {
		t.Errorf("Update in list mode with 'n': mode = %v, want clientModeForm", got.mode)
	}

	// form mode: esc should cancel back to list, same as calling updateForm directly.
	formM := ClientsModel{}.openForm(nil)
	got2, _ := formM.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got2.mode != clientModeList {
		t.Errorf("Update in form mode with esc: mode = %v, want clientModeList", got2.mode)
	}

	// confirm mode: any non-y key cancels back to list without touching the DB.
	confirmM := ClientsModel{mode: clientModeConfirmDelete}
	got3, cmd3 := confirmM.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got3.mode != clientModeList {
		t.Errorf("Update in confirm mode with esc: mode = %v, want clientModeList", got3.mode)
	}
	if cmd3 != nil {
		t.Error("want nil cmd cancelling delete via top-level Update")
	}
}

func TestClientsUpdate_UnrecognizedMsgTypeIsNoop(t *testing.T) {
	m := ClientsModel{mode: clientModeList, cursor: 3}
	got, cmd := m.Update(StatusMsg("irrelevant"))
	if got.cursor != 3 {
		t.Errorf("cursor = %d, want unchanged 3 for an unhandled msg type", got.cursor)
	}
	if cmd != nil {
		t.Error("want nil cmd for an unhandled msg type")
	}
}

// ── updateForm ────────────────────────────────────────────────────────────────

func TestClientsUpdateForm_CancelKey(t *testing.T) {
	m := ClientsModel{}.openForm(nil)
	m.errs = fieldErrors{clientFieldName: "some error"}
	got, cmd := m.updateForm(tea.KeyMsg{Type: tea.KeyEsc})
	if got.mode != clientModeList {
		t.Errorf("mode after cancel = %v, want clientModeList", got.mode)
	}
	if len(got.errs) != 0 {
		t.Errorf("errs after cancel = %v, want none", got.errs)
	}
	if cmd != nil {
		t.Error("want nil cmd on cancel")
	}
}

func TestClientsUpdateForm_SubmitKeyDispatchesToSubmitForm(t *testing.T) {
	m := ClientsModel{}.openForm(nil)
	// leave the name blank so submitForm takes its validation-error path,
	// which is enough to prove the Submit branch dispatches correctly.
	got, cmd := m.updateForm(tea.KeyMsg{Type: tea.KeyEnter})
	if len(got.errs) == 0 {
		t.Error("want a validation error to confirm updateForm dispatched to submitForm")
	}
	if cmd != nil {
		t.Error("want nil cmd from a failed submit")
	}
}

func TestClientsUpdateForm_NextPrevFieldWraps(t *testing.T) {
	m := ClientsModel{}.openForm(nil)

	if !m.inputs[0].Focused() {
		t.Fatal("newly opened form should focus the first field")
	}

	// tab: 0 -> 1
	m, cmd := m.updateForm(tea.KeyMsg{Type: tea.KeyTab})
	if m.focusIdx != clientFieldRate {
		t.Errorf("focusIdx after tab = %d, want %d", m.focusIdx, clientFieldRate)
	}
	if m.inputs[clientFieldName].Focused() {
		t.Error("name field should be blurred after tab")
	}
	if !m.inputs[clientFieldRate].Focused() {
		t.Error("rate field should be focused after tab")
	}
	if cmd == nil {
		t.Error("want a non-nil blink cmd after tab")
	}

	// tab on through Save and Cancel, then back to Name.
	for _, want := range []int{clientFieldSave, clientFieldCancel, clientFieldName} {
		m, _ = m.updateForm(tea.KeyMsg{Type: tea.KeyTab})
		if m.focusIdx != want {
			t.Errorf("focusIdx after tab = %d, want %d", m.focusIdx, want)
		}
	}

	// shift+tab from Name wraps back to Cancel.
	m, cmd2 := m.updateForm(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.focusIdx != clientFieldCancel {
		t.Errorf("focusIdx after shift+tab from Name = %d, want %d (wrapped backward)", m.focusIdx, clientFieldCancel)
	}
	if cmd2 == nil {
		t.Error("want a non-nil blink cmd after shift+tab")
	}

	// enter on Cancel closes the form without saving.
	m, _ = m.updateForm(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != clientModeList {
		t.Errorf("enter on Cancel: mode = %v, want clientModeList", m.mode)
	}
}

func TestClientsUpdateForm_DefaultForwardsKeystrokeToFocusedInput(t *testing.T) {
	m := ClientsModel{}.openForm(nil)
	got, _ := m.updateForm(runeKey('x'))
	if got.inputs[clientFieldName].Value() != "x" {
		t.Errorf("name field value = %q, want %q", got.inputs[clientFieldName].Value(), "x")
	}
}

// ── View / viewList / viewForm / viewConfirm ─────────────────────────────────

func TestClientsView_ListModeEmpty(t *testing.T) {
	m := ClientsModel{mode: clientModeList, width: 100}
	out := m.View()
	if !strings.Contains(out, "No clients yet.") {
		t.Errorf("View() for empty list = %q, want to contain %q", out, "No clients yet.")
	}
	if !strings.Contains(out, "Press n to add one.") {
		t.Errorf("View() for empty list missing hint text: %q", out)
	}
}

func TestClientsView_ListModePopulated(t *testing.T) {
	m := ClientsModel{
		mode:   clientModeList,
		width:  100,
		cursor: 0,
		clients: []*model.Client{
			{ID: 1, Name: "Acme", HourlyRate: 75},
			{ID: 2, Name: "Globex", HourlyRate: 120},
		},
	}
	out := m.View()
	for _, want := range []string{"Name", "Hourly Rate", "Acme", "Globex", "$75.00 / hr"} {
		if !strings.Contains(out, want) {
			t.Errorf("View() for populated list missing %q; got %q", want, out)
		}
	}
}

func TestClientsView_FormModeNew(t *testing.T) {
	m := ClientsModel{}.openForm(nil)
	m.width, m.height = 100, 30
	out := ansi.Strip(m.View())
	for _, want := range []string{"New client", "Name", "Rate ($/h)", "Save", "Cancel", "tab next · esc close"} {
		if !strings.Contains(out, want) {
			t.Errorf("View() for new-client form missing %q; got %q", want, out)
		}
	}
}

func TestClientsView_FormModeEditShowsErrorUnderItsField(t *testing.T) {
	c := &model.Client{ID: 9, Name: "Acme", HourlyRate: 50}
	m := ClientsModel{}.openForm(c)
	m.width, m.height = 100, 30
	m.inputs[clientFieldRate].SetValue("lots")
	m, _ = m.submitForm()

	lines := strings.Split(ansi.Strip(m.View()), "\n")
	rate := -1
	for i, l := range lines {
		if strings.Contains(l, "Rate ($/h)") {
			rate = i
		}
	}
	if rate < 0 || rate+1 >= len(lines) || !strings.Contains(lines[rate+1], "✕ "+errRate) {
		t.Errorf("want %q on the line under Rate; got %q", "✕ "+errRate, lines)
	}
	if !strings.Contains(ansi.Strip(m.View()), "Edit client") {
		t.Error("want the Edit client title")
	}
}

func TestClientsView_ConfirmModeEmpty(t *testing.T) {
	m := ClientsModel{mode: clientModeConfirmDelete, width: 100, height: 30}
	if out := ansi.Strip(m.View()); !strings.Contains(out, "No clients yet.") || strings.Contains(out, "Delete") {
		t.Errorf("View() in confirm mode with no clients = %q, want just the list", out)
	}
}

func TestClientsView_ConfirmModePopulated(t *testing.T) {
	m := ClientsModel{
		mode:     clientModeConfirmDelete,
		deleteID: 1,
		width:    100,
		height:   30,
		cursor:   0,
		clients:  []*model.Client{{ID: 1, Name: "Acme", HourlyRate: 95}},
	}
	out := ansi.Strip(m.View())
	for _, want := range []string{"Delete client?", "“Acme”", "$95/h", "Its projects and time entries go too.", "Delete", "Keep it", "y / esc"} {
		if !strings.Contains(out, want) {
			t.Errorf("View() in confirm mode missing %q; got %q", want, out)
		}
	}
}

func TestClientsUpdateConfirm_EnterKeepsUntilDeleteHasFocus(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatal(err)
	}
	m := ClientsModel{db: d, mode: clientModeConfirmDelete, clients: []*model.Client{c}, deleteID: c.ID}
	if got, cmd := m.updateConfirm(tea.KeyMsg{Type: tea.KeyEnter}); got.mode != clientModeList || cmd != nil {
		t.Fatalf("enter with Keep it focused: mode %v, cmd %v; want the list and no delete", got.mode, cmd)
	}
	m, _ = m.updateConfirm(tea.KeyMsg{Type: tea.KeyTab})
	if !m.deleteFocused {
		t.Fatal("tab should move the focus to Delete")
	}
	_, cmd := m.updateConfirm(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter with Delete focused should delete")
	}
	cmd()
	if clients, _ := d.ListClients(); len(clients) != 0 {
		t.Errorf("clients = %v, want none", clients)
	}
}

// The confirm deletes the client it opened for, even when a reload under
// it moves the cursor onto another; when that client is deleted elsewhere,
// the confirm closes and says so.
func TestClientsConfirm_DeletesTheClientItOpenedFor(t *testing.T) {
	d := newTestDB(t)
	bravo, _ := d.CreateClient("Bravo", 0)
	charlie, _ := d.CreateClient("Charlie", 0)
	m := ClientsModel{db: d, clients: []*model.Client{bravo, charlie}, width: 100, height: 30}
	m, _ = m.updateList(runeKey('d')) // on Bravo
	alpha, _ := d.CreateClient("Alpha", 0)
	m, _ = m.Update(clientsLoadedMsg{clients: []*model.Client{alpha, bravo, charlie}})
	if !strings.Contains(ansi.Strip(m.View()), "“Bravo”") {
		t.Errorf("the confirm should still name Bravo:\n%s", ansi.Strip(m.View()))
	}
	_, cmd := m.updateConfirm(runeKey('y'))
	if cmd == nil {
		t.Fatal("want the delete to run")
	}
	cmd()
	clients, _ := d.ListClients()
	for _, c := range clients {
		if c.ID == bravo.ID {
			t.Error("Bravo is still there")
		}
	}
	if len(clients) != 2 {
		t.Errorf("clients = %d, want Alpha and Charlie left", len(clients))
	}

	m = ClientsModel{db: d, clients: []*model.Client{charlie}, width: 100, height: 30}
	m, _ = m.updateList(runeKey('d')) // on Charlie, then deleted elsewhere
	got, cmd := m.Update(clientsLoadedMsg{clients: []*model.Client{alpha}})
	if got.mode != clientModeList || cmd == nil || cmd() != ErrMsg(errClientGone) {
		t.Errorf("mode %v; want the confirm closed with %q when its client is gone", got.mode, errClientGone)
	}
}

// Edit client saves to the client it opened for; when that client is
// deleted elsewhere meanwhile, the form closes and says so, rather than
// reporting a save that wrote nothing.
func TestClientsEditForm_GoneClientClosesTheForm(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 95)
	other, _ := d.CreateClient("Beta", 0)
	m := ClientsModel{db: d, clients: []*model.Client{c, other}, width: 100, height: 30}
	m, _ = m.updateList(listKeyMsg("e")) // on Acme
	m, _ = m.Update(clientsLoadedMsg{clients: []*model.Client{other, c}})
	m.inputs[clientFieldName].SetValue("Acme Co")
	got, _ := m.submitForm()
	if got.mode != clientModeList {
		t.Fatalf("mode = %v, errs %v; want it saved", got.mode, got.errs)
	}
	if a, _ := d.GetClient(c.ID); a.Name != "Acme Co" {
		t.Errorf("Acme is now %q, want Acme Co", a.Name)
	}
	if b, _ := d.GetClient(other.ID); b.Name != "Beta" {
		t.Errorf("Beta is now %q, want it untouched", b.Name)
	}

	m, _ = m.updateList(listKeyMsg("e"))
	if err := d.DeleteClient(m.editingID); err != nil {
		t.Fatal(err)
	}
	got, cmd := m.submitForm()
	if got.mode != clientModeList || cmd == nil {
		t.Fatalf("mode %v; want the form closed when its client is gone", got.mode)
	}
	found := false
	for _, msg := range runCmd(t, cmd) {
		found = found || msg == ErrMsg(errClientGone)
	}
	if !found {
		t.Errorf("want %q", errClientGone)
	}
}

func listKeyMsg(k string) tea.KeyMsg { return runeKey([]rune(k)[0]) }
