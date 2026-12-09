package db_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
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

// newTestDBAtPath is like newTestDB but also returns the backing file path,
// needed by tests that use dropTableRaw to isolate a single DB call's error
// branch from an earlier call's.
func newTestDBAtPath(t *testing.T) (*db.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d, path
}

// dropTableRaw opens a second raw connection to the same sqlite file backing
// d and drops the named table, so a specific query against d fails (table
// missing) while queries against other, untouched tables still succeed.
func dropTableRaw(t *testing.T, path, table string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec("DROP TABLE " + table); err != nil {
		t.Fatalf("drop table %s: %v", table, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw connection: %v", err)
	}
}

// ── Clients ──────────────────────────────────────────────────────────────────

func TestClientCRUD(t *testing.T) {
	d := newTestDB(t)

	c, err := d.CreateClient("Acme", 100)
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if c.ID == 0 {
		t.Fatal("CreateClient returned zero ID")
	}

	got, err := d.GetClient(c.ID)
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}
	if got.Name != "Acme" || got.HourlyRate != 100 {
		t.Errorf("GetClient = %+v, want Name=Acme HourlyRate=100", got)
	}

	c.Name = "Acme Corp"
	c.HourlyRate = 150
	if err := d.UpdateClient(c); err != nil {
		t.Fatalf("UpdateClient: %v", err)
	}
	got, _ = d.GetClient(c.ID)
	if got.Name != "Acme Corp" || got.HourlyRate != 150 {
		t.Errorf("after update, GetClient = %+v, want Name=Acme Corp HourlyRate=150", got)
	}

	if err := d.DeleteClient(c.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	if _, err := d.GetClient(c.ID); err == nil {
		t.Error("GetClient after delete: want error, got nil")
	}
}

func TestListClients_SortedByName(t *testing.T) {
	d := newTestDB(t)
	for _, name := range []string{"Zeta", "Alpha", "Mid"} {
		if _, err := d.CreateClient(name, 0); err != nil {
			t.Fatalf("CreateClient(%s): %v", name, err)
		}
	}

	clients, err := d.ListClients()
	if err != nil {
		t.Fatalf("ListClients: %v", err)
	}
	if len(clients) != 3 {
		t.Fatalf("len(clients) = %d, want 3", len(clients))
	}
	want := []string{"Alpha", "Mid", "Zeta"}
	for i, name := range want {
		if clients[i].Name != name {
			t.Errorf("clients[%d].Name = %q, want %q", i, clients[i].Name, name)
		}
	}
}

func TestCreateClient_DuplicateNameRejected(t *testing.T) {
	d := newTestDB(t)
	if _, err := d.CreateClient("Acme", 0); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if _, err := d.CreateClient("Acme", 0); err == nil {
		t.Error("CreateClient with duplicate name: want error, got nil")
	}
}

// ── Projects ─────────────────────────────────────────────────────────────────

func mustClient(t *testing.T, d *db.DB, name string) *model.Client {
	t.Helper()
	c, err := d.CreateClient(name, 100)
	if err != nil {
		t.Fatalf("CreateClient(%s): %v", name, err)
	}
	return c
}

func TestProjectCRUD(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme")

	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	got, err := d.GetProject(p.ID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.Name != "Website" || got.ClientID != c.ID || got.Client.Name != "Acme" {
		t.Errorf("GetProject = %+v, want Name=Website ClientID=%d Client.Name=Acme", got, c.ID)
	}

	p.Name = "Redesign"
	if err := d.UpdateProject(p); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	got, _ = d.GetProject(p.ID)
	if got.Name != "Redesign" {
		t.Errorf("after update, GetProject.Name = %q, want Redesign", got.Name)
	}

	if err := d.DeleteProject(p.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if _, err := d.GetProject(p.ID); err == nil {
		t.Error("GetProject after delete: want error, got nil")
	}
}

func TestListProjects_AllAndScoped(t *testing.T) {
	d := newTestDB(t)
	c1 := mustClient(t, d, "Alpha")
	c2 := mustClient(t, d, "Beta")
	if _, err := d.CreateProject(c1.ID, "P1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProject(c1.ID, "P2"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProject(c2.ID, "P3"); err != nil {
		t.Fatal(err)
	}

	all, err := d.ListProjects(0)
	if err != nil {
		t.Fatalf("ListProjects(0): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len(all) = %d, want 3", len(all))
	}

	scoped, err := d.ListProjects(c1.ID)
	if err != nil {
		t.Fatalf("ListProjects(c1): %v", err)
	}
	if len(scoped) != 2 {
		t.Fatalf("len(scoped) = %d, want 2", len(scoped))
	}
	for _, p := range scoped {
		if p.ClientID != c1.ID {
			t.Errorf("scoped project %+v has ClientID != c1.ID", p)
		}
	}
}

func TestCreateProject_DuplicateNameWithinClientRejected(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme")
	if _, err := d.CreateProject(c.ID, "Website"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProject(c.ID, "Website"); err == nil {
		t.Error("CreateProject with duplicate (client,name): want error, got nil")
	}
	// Same name under a different client is fine.
	c2 := mustClient(t, d, "Other")
	if _, err := d.CreateProject(c2.ID, "Website"); err != nil {
		t.Errorf("CreateProject with same name under different client: %v", err)
	}
}

func TestDeleteClient_CascadesToProjectsAndEntries(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme")
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartEntry(p.ID, "build"); err != nil {
		t.Fatal(err)
	}

	if err := d.DeleteClient(c.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}

	if _, err := d.GetProject(p.ID); err == nil {
		t.Error("project should have been cascade-deleted with its client")
	}
	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("entries after cascading client delete = %d, want 0", len(entries))
	}
}

// ── Entries ──────────────────────────────────────────────────────────────────

func mustProject(t *testing.T, d *db.DB) *model.Project {
	t.Helper()
	c := mustClient(t, d, "Acme")
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	return p
}

func TestEntryLifecycle(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)

	e, err := d.StartEntry(p.ID, "build feature")
	if err != nil {
		t.Fatalf("StartEntry: %v", err)
	}
	if e.EndTime != nil {
		t.Error("freshly started entry should have nil EndTime")
	}

	running, err := d.GetRunningEntry()
	if err != nil {
		t.Fatalf("GetRunningEntry: %v", err)
	}
	if running == nil || running.ID != e.ID {
		t.Errorf("GetRunningEntry = %+v, want entry with ID %d", running, e.ID)
	}

	if err := d.StopEntry(e.ID); err != nil {
		t.Fatalf("StopEntry: %v", err)
	}
	running, err = d.GetRunningEntry()
	if err != nil {
		t.Fatalf("GetRunningEntry after stop: %v", err)
	}
	if running != nil {
		t.Errorf("GetRunningEntry after stop = %+v, want nil", running)
	}

	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].EndTime == nil {
		t.Fatalf("ListEntries = %+v, want 1 entry with EndTime set", entries)
	}

	if err := d.DeleteEntry(e.ID); err != nil {
		t.Fatalf("DeleteEntry: %v", err)
	}
	entries, _ = d.ListEntries(0, "", "", true)
	if len(entries) != 0 {
		t.Errorf("entries after delete = %d, want 0", len(entries))
	}
}

func TestStopAllRunning(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)

	e1, err := d.StartEntry(p.ID, "task1")
	if err != nil {
		t.Fatal(err)
	}
	e2, err := d.StartEntry(p.ID, "task2")
	if err != nil {
		t.Fatal(err)
	}

	ids, err := d.StopAllRunning()
	if err != nil {
		t.Fatalf("StopAllRunning: %v", err)
	}
	if !slices.Equal(ids, []int64{e1.ID, e2.ID}) {
		t.Errorf("StopAllRunning = %v, want [%d %d]", ids, e1.ID, e2.ID)
	}
	if ids, err := d.StopAllRunning(); err != nil || len(ids) != 0 {
		t.Errorf("StopAllRunning with nothing running = %v, %v; want none", ids, err)
	}

	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]*model.Entry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	for _, id := range []int64{e1.ID, e2.ID} {
		if e := byID[id]; e == nil || e.EndTime == nil {
			t.Errorf("entry %d should be stopped after StopAllRunning", id)
		}
	}
}

func TestUpdateEntry(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	e, err := d.StartEntry(p.ID, "original task")
	if err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)
	upd := &model.Entry{
		ID:        e.ID,
		ProjectID: p.ID,
		Task:      "renamed task",
		StartTime: start,
		EndTime:   &end,
		Invoiced:  true,
		Paid:      false,
		Notes:     "some notes",
	}
	if err := d.UpdateEntry(upd); err != nil {
		t.Fatalf("UpdateEntry: %v", err)
	}

	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	got := entries[0]
	if got.Task != "renamed task" || !got.Invoiced || got.Paid || got.Notes != "some notes" {
		t.Errorf("UpdateEntry did not persist: %+v", got)
	}
	if !got.StartTime.Equal(start) {
		t.Errorf("StartTime = %v, want %v", got.StartTime, start)
	}
	if got.EndTime == nil || !got.EndTime.Equal(end) {
		t.Errorf("EndTime = %v, want %v", got.EndTime, end)
	}
}

func TestDeleteProject_CascadesToEntries(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	if _, err := d.StartEntry(p.ID, "task"); err != nil {
		t.Fatal(err)
	}

	if err := d.DeleteProject(p.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}

	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("entries after cascading project delete = %d, want 0", len(entries))
	}
}

// forceStartTime overwrites an entry's start_time (and clears end_time) via
// UpdateEntry so tests can construct exact timestamp ties that StartEntry's
// wall-clock resolution wouldn't reliably reproduce.
func forceStartTime(t *testing.T, d *db.DB, e *model.Entry, ts time.Time) {
	t.Helper()
	if err := d.UpdateEntry(&model.Entry{
		ID:        e.ID,
		ProjectID: e.ProjectID,
		Task:      e.Task,
		StartTime: ts,
		EndTime:   nil,
	}); err != nil {
		t.Fatalf("forceStartTime: %v", err)
	}
}

func TestGetRunningEntry_TieBreaksByHighestID(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)

	e1, err := d.StartEntry(p.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	e2, err := d.StartEntry(p.ID, "second")
	if err != nil {
		t.Fatal(err)
	}
	if e2.ID <= e1.ID {
		t.Fatalf("expected e2.ID > e1.ID, got e1=%d e2=%d", e1.ID, e2.ID)
	}

	same := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	forceStartTime(t, d, e1, same)
	forceStartTime(t, d, e2, same)

	running, err := d.GetRunningEntry()
	if err != nil {
		t.Fatalf("GetRunningEntry: %v", err)
	}
	if running == nil || running.ID != e2.ID {
		t.Errorf("GetRunningEntry = %+v, want the higher-id entry (%d) on a start_time tie", running, e2.ID)
	}
}

func TestListEntries_TieBreaksByHighestID(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)

	e1, err := d.StartEntry(p.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	e2, err := d.StartEntry(p.ID, "second")
	if err != nil {
		t.Fatal(err)
	}

	same := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	forceStartTime(t, d, e1, same)
	forceStartTime(t, d, e2, same)

	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("len(entries) = %d, want 2", len(entries))
	}
	if entries[0].ID != e2.ID || entries[1].ID != e1.ID {
		t.Errorf("ListEntries order = [%d, %d], want [%d, %d] (higher id first on a tie)",
			entries[0].ID, entries[1].ID, e2.ID, e1.ID)
	}
}

func TestListEntries_Filters(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme")
	p1, err := d.CreateProject(c.ID, "P1")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := d.CreateProject(c.ID, "P2")
	if err != nil {
		t.Fatal(err)
	}

	// p1: one finished entry on 2026-01-05, one running entry (no end_time).
	e1, err := d.StartEntry(p1.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	forceStartTime(t, d, e1, time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC))
	if err := d.UpdateEntry(&model.Entry{
		ID: e1.ID, ProjectID: p1.ID, Task: "a",
		StartTime: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC),
		EndTime:   ptrTime(time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)),
	}); err != nil {
		t.Fatal(err)
	}

	e2, err := d.StartEntry(p1.ID, "running-on-p1")
	if err != nil {
		t.Fatal(err)
	}
	forceStartTime(t, d, e2, time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC))

	// p2: one finished entry on 2026-02-01.
	e3, err := d.StartEntry(p2.ID, "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateEntry(&model.Entry{
		ID: e3.ID, ProjectID: p2.ID, Task: "b",
		StartTime: time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC),
		EndTime:   ptrTime(time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)),
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("by project", func(t *testing.T) {
		entries, err := d.ListEntries(p1.ID, "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 {
			t.Fatalf("len(entries) = %d, want 2", len(entries))
		}
		for _, e := range entries {
			if e.ProjectID != p1.ID {
				t.Errorf("entry %d has ProjectID %d, want %d", e.ID, e.ProjectID, p1.ID)
			}
		}
	})

	t.Run("by date range", func(t *testing.T) {
		entries, err := d.ListEntries(0, "2026-01-01", "2026-01-31", true)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 {
			t.Fatalf("len(entries) = %d, want 2 (both January entries)", len(entries))
		}
	})

	t.Run("excludeRunning", func(t *testing.T) {
		entries, err := d.ListEntries(0, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsRunning() {
				t.Errorf("entry %d is running but includeRunning=false was requested", e.ID)
			}
		}
		if len(entries) != 2 {
			t.Fatalf("len(entries) = %d, want 2 (the two finished entries)", len(entries))
		}
	})
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestSetEntryInvoiced(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	e, err := d.StartEntry(p.ID, "task")
	if err != nil {
		t.Fatal(err)
	}

	if err := d.SetEntryInvoiced(e.ID, true); err != nil {
		t.Fatalf("SetEntryInvoiced(true): %v", err)
	}
	entries, _ := d.ListEntries(0, "", "", true)
	if !entries[0].Invoiced {
		t.Error("entry should be invoiced")
	}

	if err := d.SetEntryInvoiced(e.ID, false); err != nil {
		t.Fatalf("SetEntryInvoiced(false): %v", err)
	}
	entries, _ = d.ListEntries(0, "", "", true)
	if entries[0].Invoiced {
		t.Error("entry should no longer be invoiced")
	}
}

func TestSetEntryPaid_RequiresInvoiced(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	e, err := d.StartEntry(p.ID, "task")
	if err != nil {
		t.Fatal(err)
	}

	// Not yet invoiced: SetEntryPaid must be a no-op per the WHERE invoiced=1 guard.
	if err := d.SetEntryPaid(e.ID, true); err != nil {
		t.Fatalf("SetEntryPaid: %v", err)
	}
	entries, _ := d.ListEntries(0, "", "", true)
	if entries[0].Paid {
		t.Error("entry should not be payable before it is invoiced")
	}

	if err := d.SetEntryInvoiced(e.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetEntryPaid(e.ID, true); err != nil {
		t.Fatalf("SetEntryPaid after invoicing: %v", err)
	}
	entries, _ = d.ListEntries(0, "", "", true)
	if !entries[0].Paid {
		t.Error("entry should be paid once invoiced and marked paid")
	}
}

// ── Reports ──────────────────────────────────────────────────────────────────

func TestReportByProject_Aggregation(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme") // hourly rate 100
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatal(err)
	}

	// Two finished 1-hour entries in February, one invoiced+paid, one invoiced only.
	e1, _ := d.StartEntry(p.ID, "a")
	mustFinishEntry(t, d, e1, "2026-02-01 09:00:00", "2026-02-01 10:00:00")
	if err := d.SetEntryInvoiced(e1.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetEntryPaid(e1.ID, true); err != nil {
		t.Fatal(err)
	}

	e2, _ := d.StartEntry(p.ID, "b")
	mustFinishEntry(t, d, e2, "2026-02-02 09:00:00", "2026-02-02 10:00:00")
	if err := d.SetEntryInvoiced(e2.ID, true); err != nil {
		t.Fatal(err)
	}

	// A running entry (no end_time) and an entry outside the date range must be excluded.
	if _, err := d.StartEntry(p.ID, "running"); err != nil {
		t.Fatal(err)
	}
	e4, _ := d.StartEntry(p.ID, "outside range")
	mustFinishEntry(t, d, e4, "2026-03-01 09:00:00", "2026-03-01 10:00:00")

	rows, err := d.ReportByProject("2026-02-01", "2026-02-28")
	if err != nil {
		t.Fatalf("ReportByProject: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.ClientName != "Acme" || r.ProjectName != "Website" {
		t.Errorf("row identity = %s/%s, want Acme/Website", r.ClientName, r.ProjectName)
	}
	// ClientID/ProjectID/HourlyRate must be populated: the reports view uses
	// ProjectID to fetch this row's underlying entries for its drill-down
	// (see ReportsModel.loadCmd), so a row with these left at their zero
	// value would silently fetch entries for project/client 0 instead.
	if r.ClientID != c.ID {
		t.Errorf("ClientID = %d, want %d", r.ClientID, c.ID)
	}
	if r.ProjectID != p.ID {
		t.Errorf("ProjectID = %d, want %d", r.ProjectID, p.ID)
	}
	if r.HourlyRate != 100 {
		t.Errorf("HourlyRate = %v, want 100", r.HourlyRate)
	}
	if r.EntryCount != 2 {
		t.Errorf("EntryCount = %d, want 2", r.EntryCount)
	}
	if diff := r.TotalHours - 2; diff < -0.001 || diff > 0.001 {
		t.Errorf("TotalHours = %v, want ~2", r.TotalHours)
	}
	if r.Invoiced != 2 {
		t.Errorf("Invoiced = %d, want 2", r.Invoiced)
	}
	if r.Paid != 1 {
		t.Errorf("Paid = %d, want 1", r.Paid)
	}
	if diff := r.Earnings - 200; diff < -0.1 || diff > 0.1 {
		t.Errorf("Earnings = %v, want ~200 (2 hours * $100/hr)", r.Earnings)
	}
}

func mustFinishEntry(t *testing.T, d *db.DB, e *model.Entry, start, end string) {
	t.Helper()
	st, err := time.Parse("2006-01-02 15:04:05", start)
	if err != nil {
		t.Fatal(err)
	}
	et, err := time.Parse("2006-01-02 15:04:05", end)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateEntry(&model.Entry{
		ID: e.ID, ProjectID: e.ProjectID, Task: e.Task,
		StartTime: st, EndTime: &et,
	}); err != nil {
		t.Fatalf("mustFinishEntry: %v", err)
	}
}

func TestReportByProject_ExcludesRunningEntries(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	if _, err := d.StartEntry(p.ID, "still running"); err != nil {
		t.Fatal(err)
	}

	rows, err := d.ReportByProject("", "")
	if err != nil {
		t.Fatalf("ReportByProject: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("rows = %+v, want none since the only entry is still running", rows)
	}
}

func TestOpen_CreatesSchemaIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reopen.db")
	d1, err := db.Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if _, err := d1.CreateClient("Acme", 0); err != nil {
		t.Fatal(err)
	}
	d1.Close()

	d2, err := db.Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer d2.Close()
	clients, err := d2.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].Name != "Acme" {
		t.Errorf("clients after reopen = %+v, want the previously created Acme", clients)
	}
}

// sanity check that our error-based assertions above would actually catch a
// missing-row condition rather than silently passing on a nil-safe method.
func TestGetProject_NotFoundError(t *testing.T) {
	d := newTestDB(t)
	_, err := d.GetProject(9999)
	if err == nil {
		t.Fatal("GetProject(missing id): want error, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("GetProject error = %q, want it to mention 'not found'", err.Error())
	}
}

// ── ResolveOrCreateProject ──────────────────────────────────────────────────
// Moved here from internal/ui/views (formerly the unexported resolveProject)
// when it became a DB method so the CLI could share it with the TUI.

func TestResolveOrCreateProject_ExplicitProjectIDShortCircuits(t *testing.T) {
	d := newTestDB(t)
	got, err := d.ResolveOrCreateProject(0, "", 5, "")
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got != 5 {
		t.Errorf("ResolveOrCreateProject = %d, want 5 (explicit projectID)", got)
	}
}

func TestResolveOrCreateProject_BothBlankIsUncategorized(t *testing.T) {
	d := newTestDB(t)
	got, err := d.ResolveOrCreateProject(0, "", 0, "")
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got != 0 {
		t.Errorf("ResolveOrCreateProject with everything blank = %d, want 0", got)
	}
}

func TestResolveOrCreateProject_ExistingClientCaseInsensitiveMatch(t *testing.T) {
	d := newTestDB(t)
	c, err := d.CreateClient("Acme", 0)
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	got, err := d.ResolveOrCreateProject(0, "acme", 0, "New Project")
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got == 0 {
		t.Fatal("want a nonzero project ID")
	}
	projects, _ := d.ListProjects(c.ID)
	if len(projects) != 1 || projects[0].Name != "New Project" {
		t.Errorf("projects for existing client = %+v, want one 'New Project'", projects)
	}
	clients, _ := d.ListClients()
	if len(clients) != 1 {
		t.Errorf("want the existing client to be reused, not duplicated: %+v", clients)
	}
}

func TestResolveOrCreateProject_NewClientCreated(t *testing.T) {
	d := newTestDB(t)
	got, err := d.ResolveOrCreateProject(0, "Brand New Client", 0, "")
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got == 0 {
		t.Fatal("want a nonzero project ID")
	}
	clients, _ := d.ListClients()
	if len(clients) != 1 || clients[0].Name != "Brand New Client" {
		t.Errorf("clients = %+v, want one 'Brand New Client'", clients)
	}
	// projectName == "" && clientName != "" -> project defaults to the client name.
	projects, _ := d.ListProjects(clients[0].ID)
	if len(projects) != 1 || projects[0].Name != "Brand New Client" {
		t.Errorf("projects = %+v, want project named after the client", projects)
	}
}

func TestResolveOrCreateProject_ProjectNameOnlyCreatesClientFromProjectName(t *testing.T) {
	d := newTestDB(t)
	got, err := d.ResolveOrCreateProject(0, "", 0, "Standalone Project")
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got == 0 {
		t.Fatal("want a nonzero project ID")
	}
	clients, _ := d.ListClients()
	if len(clients) != 1 || clients[0].Name != "Standalone Project" {
		t.Errorf("clients = %+v, want one client named after the project", clients)
	}
}

func TestResolveOrCreateProject_ExistingProjectFoundWithoutDuplicating(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	got, err := d.ResolveOrCreateProject(c.ID, "Acme", 0, "website") // case-insensitive match
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got != p.ID {
		t.Errorf("ResolveOrCreateProject = %d, want existing project ID %d", got, p.ID)
	}
	projects, _ := d.ListProjects(c.ID)
	if len(projects) != 1 {
		t.Errorf("want no duplicate project created: %+v", projects)
	}
}

func TestResolveOrCreateProject_NewProjectUnderExistingClient(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)

	got, err := d.ResolveOrCreateProject(c.ID, "Acme", 0, "New Project")
	if err != nil {
		t.Fatalf("ResolveOrCreateProject: %v", err)
	}
	if got == 0 {
		t.Fatal("want a nonzero project ID")
	}
	projects, _ := d.ListProjects(c.ID)
	if len(projects) != 1 || projects[0].Name != "New Project" {
		t.Errorf("projects = %+v, want one 'New Project' under the existing client", projects)
	}
}

func TestResolveOrCreateProject_ListClientsError(t *testing.T) {
	d := newTestDB(t)
	d.Close()
	_, err := d.ResolveOrCreateProject(0, "Acme", 0, "")
	if err == nil {
		t.Error("want an error when ListClients fails on a closed db")
	}
}

func TestResolveOrCreateProject_ListProjectsError(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 0)
	d.Close()
	_, err := d.ResolveOrCreateProject(c.ID, "Acme", 0, "Some Project")
	if err == nil {
		t.Error("want an error when ListProjects fails on a closed db")
	}
}

// ── EnsureUncategorizedProject ──────────────────────────────────────────────
// Moved here from internal/ui/views (formerly the unexported
// ensureUncategorizedProject) alongside ResolveOrCreateProject.

func TestEnsureUncategorizedProject_CreatesThenFinds(t *testing.T) {
	d := newTestDB(t)

	id1, err := d.EnsureUncategorizedProject()
	if err != nil {
		t.Fatalf("EnsureUncategorizedProject (1st call): %v", err)
	}
	if id1 == 0 {
		t.Fatal("want a nonzero project ID")
	}

	id2, err := d.EnsureUncategorizedProject()
	if err != nil {
		t.Fatalf("EnsureUncategorizedProject (2nd call): %v", err)
	}
	if id2 != id1 {
		t.Errorf("2nd call returned a different project (%d vs %d); want the existing one reused", id2, id1)
	}

	clients, _ := d.ListClients()
	count := 0
	for _, c := range clients {
		if c.Name == "Uncategorized" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("want exactly one 'Uncategorized' client, got %d", count)
	}
}

func TestEnsureUncategorizedProject_ListClientsError(t *testing.T) {
	d := newTestDB(t)
	d.Close()
	_, err := d.EnsureUncategorizedProject()
	if err == nil {
		t.Error("want an error when ListClients fails on a closed db")
	}
}

func TestEnsureUncategorizedProject_ListProjectsError(t *testing.T) {
	d, path := newTestDBAtPath(t)
	dropTableRaw(t, path, "projects")
	_, err := d.EnsureUncategorizedProject()
	if err == nil {
		t.Error("want an error when ListProjects fails (projects table missing)")
	}
}

func TestDeleteTaskEntries_OnlyThatProjectAndTask(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	other, err := d.CreateProject(p.ClientID, "Other")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	for _, spec := range []struct {
		projectID int64
		task      string
	}{{p.ID, "meeting"}, {p.ID, "meeting"}, {p.ID, "build"}, {other.ID, "meeting"}} {
		e, err := d.StartEntry(spec.projectID, spec.task)
		if err != nil {
			t.Fatalf("StartEntry: %v", err)
		}
		if err := d.StopEntry(e.ID); err != nil {
			t.Fatalf("StopEntry: %v", err)
		}
	}
	// A running entry of the same task goes too.
	if _, err := d.StartEntry(p.ID, "meeting"); err != nil {
		t.Fatalf("StartEntry: %v", err)
	}

	n, err := d.DeleteTaskEntries(p.ID, "meeting")
	if err != nil {
		t.Fatalf("DeleteTaskEntries: %v", err)
	}
	if n != 3 {
		t.Errorf("deleted %d entries, want 3", n)
	}

	left, _ := d.ListEntries(0, "", "", true)
	if len(left) != 2 {
		t.Fatalf("entries left = %d, want 2 (build, and meeting on the other project)", len(left))
	}
	for _, e := range left {
		if e.ProjectID == p.ID && e.Task == "meeting" {
			t.Errorf("entry %d (%s on project %d) should have been deleted", e.ID, e.Task, e.ProjectID)
		}
	}
}

func TestListRecentTasks_BillingCounts(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)

	var ids []int64
	for i := 0; i < 3; i++ {
		e, err := d.StartEntry(p.ID, "meeting")
		if err != nil {
			t.Fatalf("StartEntry: %v", err)
		}
		if err := d.StopEntry(e.ID); err != nil {
			t.Fatalf("StopEntry: %v", err)
		}
		ids = append(ids, e.ID)
	}
	if err := d.SetEntryInvoiced(ids[0], true); err != nil {
		t.Fatalf("SetEntryInvoiced: %v", err)
	}
	if err := d.SetEntryInvoiced(ids[1], true); err != nil {
		t.Fatalf("SetEntryInvoiced: %v", err)
	}
	if err := d.SetEntryPaid(ids[1], true); err != nil {
		t.Fatalf("SetEntryPaid: %v", err)
	}

	tasks, err := d.ListRecentTasks(10)
	if err != nil {
		t.Fatalf("ListRecentTasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	got := tasks[0]
	if got.EntryCount != 3 || got.InvoicedCount != 2 || got.PaidCount != 1 {
		t.Errorf("counts = %d/%d/%d (entries/invoiced/paid), want 3/2/1", got.EntryCount, got.InvoicedCount, got.PaidCount)
	}
}

func TestUpdateTaskEntries_RenameMoveAndMerge(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	other, err := d.CreateProject(p.ClientID, "Other")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	finished := func(projectID int64, task string) {
		t.Helper()
		e, err := d.StartEntry(projectID, task)
		if err != nil {
			t.Fatalf("StartEntry: %v", err)
		}
		if err := d.StopEntry(e.ID); err != nil {
			t.Fatalf("StopEntry: %v", err)
		}
	}
	finished(p.ID, "Appointment View")
	finished(p.ID, "Appointment View")
	finished(other.ID, "Appointments View")
	finished(p.ID, "untouched")

	// Rename + move onto an existing pairing: the two merge.
	n, err := d.UpdateTaskEntries(p.ID, "Appointment View", other.ID, "Appointments View")
	if err != nil {
		t.Fatalf("UpdateTaskEntries: %v", err)
	}
	if n != 2 {
		t.Errorf("updated %d entries, want 2", n)
	}

	tasks, err := d.ListRecentTasks(10)
	if err != nil {
		t.Fatalf("ListRecentTasks: %v", err)
	}
	counts := map[string]int{}
	for _, rt := range tasks {
		counts[rt.ProjectName+"/"+rt.Task] = rt.EntryCount
	}
	if counts["Other/Appointments View"] != 3 {
		t.Errorf("merged task has %d entries, want 3 (got %v)", counts["Other/Appointments View"], counts)
	}
	if _, ok := counts["Website/Appointment View"]; ok {
		t.Errorf("old pairing should be gone, got %v", counts)
	}
	if counts["Website/untouched"] != 1 {
		t.Errorf("unrelated task changed: %v", counts)
	}
}

func TestListFinishedEntriesOverlapping(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme")
	p, err := d.CreateProject(c.ID, "P")
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 0, 0, 0, time.UTC) }
	add := func(task string, start time.Time, end *time.Time) {
		e, err := d.StartEntry(p.ID, task)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.UpdateEntry(&model.Entry{ID: e.ID, ProjectID: p.ID, Task: task, StartTime: start, EndTime: end}); err != nil {
			t.Fatal(err)
		}
	}
	// Window: Mon 2026-03-09 00:00 to Wed 2026-03-11 12:00.
	from, to := at(9, 0), at(11, 12)
	add("crosses-start", at(7, 18), ptrTime(at(9, 9))) // Sat evening to Mon morning
	add("inside", at(10, 9), ptrTime(at(10, 10)))
	add("before", at(6, 9), ptrTime(at(6, 10)))
	add("after", at(11, 13), ptrTime(at(11, 14)))
	add("ends-at-start", at(8, 23), ptrTime(at(9, 0)))
	add("running", at(10, 11), nil)

	entries, err := d.ListFinishedEntriesOverlapping(from, to)
	if err != nil {
		t.Fatalf("ListFinishedEntriesOverlapping: %v", err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Task)
	}
	if want := []string{"inside", "crosses-start"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("tasks = %v, want %v", got, want)
	}
}

func TestDeleteEntry_NotFoundError(t *testing.T) {
	d := newTestDB(t)
	err := d.DeleteEntry(9999)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("DeleteEntry(missing id) = %v, want a 'not found' error", err)
	}
}

// ── Billing (invoiced / paid) ────────────────────────────────────────────────

// billingState returns each entry of the database as "task:IP" flags, in
// ID order: I and P when invoiced and paid, "-" otherwise.
func billingState(t *testing.T, d *db.DB) []string {
	t.Helper()
	entries, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	byID := map[int64]string{}
	var ids []int64
	for _, e := range entries {
		f := e.Task + ":"
		if e.Invoiced {
			f += "I"
		} else {
			f += "-"
		}
		if e.Paid {
			f += "P"
		} else {
			f += "-"
		}
		byID[e.ID] = f
		ids = append(ids, e.ID)
	}
	out := make([]string, 0, len(ids))
	for id := int64(1); len(out) < len(ids); id++ {
		if f, ok := byID[id]; ok {
			out = append(out, f)
		}
	}
	return out
}

func ptr(b bool) *bool { return &b }

// seedBilling makes entries 1-2 of task "a" and 3 of "b" on p, 4 of "a"
// on another project, all stopped, and 5 of "a" on p, still running.
func seedBilling(t *testing.T, d *db.DB) (p, other *model.Project) {
	t.Helper()
	p = mustProject(t, d)
	other, err := d.CreateProject(p.ClientID, "Other")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	for i, x := range []struct {
		project int64
		task    string
	}{{p.ID, "a"}, {p.ID, "a"}, {p.ID, "b"}, {other.ID, "a"}, {p.ID, "c"}} {
		e, err := d.StartEntry(x.project, x.task)
		if err != nil {
			t.Fatalf("StartEntry: %v", err)
		}
		if i < 4 {
			if err := d.StopEntry(e.ID); err != nil {
				t.Fatalf("StopEntry: %v", err)
			}
		}
	}
	return p, other
}

func TestEditTaskEntries_Billing(t *testing.T) {
	d := newTestDB(t)
	p, _ := seedBilling(t, d)
	same := func(got []string, want ...string) bool { return strings.Join(got, " ") == strings.Join(want, " ") }

	if _, err := d.EditTaskEntries(p.ID, "a", p.ID, "a", nil, ptr(true)); err != model.ErrPaidNotInvoiced {
		t.Fatalf("paid on uninvoiced entries: err = %v, want ErrPaidNotInvoiced", err)
	}
	if got := billingState(t, d); !same(got, "a:--", "a:--", "b:--", "a:--", "c:--") {
		t.Fatalf("after rejected paid: %v, want nothing changed", got)
	}

	n, err := d.EditTaskEntries(p.ID, "a", p.ID, "a", ptr(true), ptr(true))
	if err != nil || n != 2 {
		t.Fatalf("invoiced+paid: n=%d err=%v, want 2, nil", n, err)
	}
	if got := billingState(t, d); !same(got, "a:IP", "a:IP", "b:--", "a:--", "c:--") {
		t.Fatalf("after invoiced+paid: %v, want only p's task a changed", got)
	}

	if _, err := d.EditTaskEntries(p.ID, "a", p.ID, "a", ptr(false), nil); err != nil {
		t.Fatalf("un-invoice: %v", err)
	}
	if got := billingState(t, d); !same(got, "a:--", "a:--", "b:--", "a:--", "c:--") {
		t.Fatalf("after un-invoice: %v, want paid cleared too", got)
	}

	// Task c's only entry is running: it can't be invoiced.
	if _, err := d.EditTaskEntries(p.ID, "c", p.ID, "c", ptr(true), nil); err != model.ErrRunningBilled {
		t.Fatalf("invoice a running entry: err = %v, want ErrRunningBilled", err)
	}

	if n, err := d.EditTaskEntries(p.ID, "missing", p.ID, "missing", ptr(true), nil); err != nil || n != 0 {
		t.Errorf("missing task: n=%d err=%v, want 0, nil", n, err)
	}
}

// A rename with a rejected --paid must not rename either: one transaction.
func TestEditTaskEntries_RejectedBillingSkipsRename(t *testing.T) {
	d := newTestDB(t)
	p, _ := seedBilling(t, d)
	if _, err := d.EditTaskEntries(p.ID, "a", p.ID, "renamed", nil, ptr(true)); err != model.ErrPaidNotInvoiced {
		t.Fatalf("err = %v, want ErrPaidNotInvoiced", err)
	}
	if got := billingState(t, d); strings.Join(got, " ") != "a:-- a:-- b:-- a:-- c:--" {
		t.Fatalf("state = %v, want no rename and no billing change", got)
	}

	// Accepted: billing applies to the renamed entries, not to the task
	// they merge into (b).
	n, err := d.EditTaskEntries(p.ID, "a", p.ID, "b", ptr(true), nil)
	if err != nil || n != 2 {
		t.Fatalf("rename+invoice: n=%d err=%v", n, err)
	}
	if got := billingState(t, d); strings.Join(got, " ") != "b:I- b:I- b:-- a:-- c:--" {
		t.Fatalf("state = %v, want entries 1-2 renamed to b and invoiced, 3 untouched", got)
	}
}

// ── Checked deletes and name errors ─────────────────────────────────────────

func TestNameTakenErrors(t *testing.T) {
	d := newTestDB(t)
	a, b := mustClient(t, d, "Acme"), mustClient(t, d, "Beta")
	if _, err := d.CreateClient("Acme", 0); !errors.Is(err, db.ErrClientNameTaken) {
		t.Errorf("CreateClient duplicate: err = %v, want ErrClientNameTaken", err)
	}
	b.Name = "Acme"
	if err := d.UpdateClient(b); !errors.Is(err, db.ErrClientNameTaken) {
		t.Errorf("UpdateClient to a taken name: err = %v, want ErrClientNameTaken", err)
	}
	if _, err := d.CreateProject(a.ID, "Website"); err != nil {
		t.Fatal(err)
	}
	p, err := d.CreateProject(b.ID, "Website") // same name, other client: fine
	if err != nil {
		t.Fatalf("CreateProject under another client: %v", err)
	}
	if _, err := d.CreateProject(a.ID, "Website"); !errors.Is(err, db.ErrProjectNameTaken) {
		t.Errorf("CreateProject duplicate: err = %v, want ErrProjectNameTaken", err)
	}
	p.ClientID = a.ID
	if err := d.UpdateProject(p); !errors.Is(err, db.ErrProjectNameTaken) {
		t.Errorf("UpdateProject into a client with that name: err = %v, want ErrProjectNameTaken", err)
	}
	if _, err := d.GetClient(999); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("GetClient(999): err = %v, want ErrNotFound", err)
	}
	if _, err := d.GetProject(999); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("GetProject(999): err = %v, want ErrNotFound", err)
	}
}

func countEntries(t *testing.T, d *db.DB) int {
	t.Helper()
	es, err := d.ListEntries(0, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

func TestDeleteClientChecked(t *testing.T) {
	d := newTestDB(t)
	c := mustClient(t, d, "Acme")
	web, _ := d.CreateProject(c.ID, "Website")
	api, _ := d.CreateProject(c.ID, "API")
	empty := mustClient(t, d, "Empty")
	if _, err := d.CreateProject(empty.ID, "Idle"); err != nil {
		t.Fatal(err)
	}
	e, _ := d.StartEntry(web.ID, "build")
	if err := d.StopEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartEntry(api.ID, "spec"); err != nil { // left running
		t.Fatal(err)
	}

	impact, err := d.DeleteClientChecked(c.ID, false)
	if !errors.Is(err, db.ErrHasEntries) {
		t.Fatalf("without withEntries: err = %v, want ErrHasEntries", err)
	}
	if impact != (db.DeleteImpact{Projects: 2, Entries: 2, Running: true}) {
		t.Errorf("impact = %+v, want 2 projects, 2 entries, running", impact)
	}
	if _, err := d.GetClient(c.ID); err != nil || countEntries(t, d) != 2 {
		t.Fatalf("refused delete changed data: client err %v, %d entries", err, countEntries(t, d))
	}

	if impact, err = d.DeleteClientChecked(c.ID, true); err != nil || impact.Entries != 2 {
		t.Fatalf("with withEntries: %+v, %v", impact, err)
	}
	if _, err := d.GetClient(c.ID); !errors.Is(err, db.ErrNotFound) || countEntries(t, d) != 0 {
		t.Errorf("after delete: client err %v, %d entries; want gone, 0", err, countEntries(t, d))
	}

	// A client with projects but no entries goes without withEntries.
	if impact, err = d.DeleteClientChecked(empty.ID, false); err != nil || impact.Projects != 1 {
		t.Errorf("empty client: %+v, %v; want deleted with 1 project", impact, err)
	}
	if _, err := d.DeleteClientChecked(empty.ID, true); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("deleted client again: err = %v, want ErrNotFound", err)
	}
}

func TestDeleteProjectChecked(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	other, _ := d.CreateProject(p.ClientID, "Other")
	if _, err := d.StartEntry(other.ID, "keep"); err != nil {
		t.Fatal(err)
	}
	e, _ := d.StartEntry(p.ID, "build") // stops "keep"
	if err := d.StopEntry(e.ID); err != nil {
		t.Fatal(err)
	}

	impact, err := d.DeleteProjectChecked(p.ID, false)
	if !errors.Is(err, db.ErrHasEntries) || impact != (db.DeleteImpact{Entries: 1}) {
		t.Fatalf("without withEntries: %+v, %v; want 1 entry, ErrHasEntries", impact, err)
	}
	if _, err := d.DeleteProjectChecked(p.ID, true); err != nil {
		t.Fatalf("with withEntries: %v", err)
	}
	if n := countEntries(t, d); n != 1 {
		t.Errorf("entries left = %d, want 1 (the other project's)", n)
	}
	if _, err := d.DeleteProjectChecked(p.ID, true); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("deleted project again: err = %v, want ErrNotFound", err)
	}
}

func TestUpdate_DeletedRowIsNotFound(t *testing.T) {
	d := newTestDB(t)
	p := mustProject(t, d)
	c, err := d.GetClient(p.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateClient(c); err != nil { // unchanged values still count as updated
		t.Fatalf("UpdateClient with unchanged values: %v", err)
	}
	if err := d.DeleteClient(c.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateClient(c); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("UpdateClient after delete: err = %v, want ErrNotFound", err)
	}
	if err := d.UpdateProject(p); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("UpdateProject after delete: err = %v, want ErrNotFound", err)
	}
}

func TestGetEntry(t *testing.T) {
	d := newTestDB(t)
	c, _ := d.CreateClient("Acme", 95)
	p, _ := d.CreateProject(c.ID, "Web")
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	e, err := d.AddEntry(p.ID, "Logo", "notes", start, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.GetEntry(e.ID)
	if err != nil || got == nil {
		t.Fatalf("GetEntry = %v, %v", got, err)
	}
	if got.Task != "Logo" || got.Notes != "notes" || !got.StartTime.Equal(start) || got.EndTime != nil ||
		got.Project == nil || got.Project.Name != "Web" || got.Project.Client == nil || got.Project.Client.Name != "Acme" {
		t.Errorf("GetEntry = %+v, want the entry with its project and client", got)
	}
	if got, err := d.GetEntry(e.ID + 100); got != nil || err != nil {
		t.Errorf("GetEntry(missing) = %v, %v; want nil, nil", got, err)
	}
	d.Close()
	if _, err := d.GetEntry(e.ID); err == nil {
		t.Error("GetEntry on a closed database should fail")
	}
}
