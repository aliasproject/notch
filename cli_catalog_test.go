package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/status"
)

func emptyDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notch.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	d.Close()
	return path
}

// mustCLI runs notch and fails the test unless it exits 0.
func mustCLI(t *testing.T, path string, args ...string) string {
	t.Helper()
	out, errOut, ok := notchCLI(t, path, args...)
	if !ok {
		t.Fatalf("notch %v failed: %s", args, errOut)
	}
	return out
}

// failCLI runs notch, fails the test unless it exits non-zero with
// stderr containing want, and returns stderr.
func failCLI(t *testing.T, path, want string, args ...string) {
	t.Helper()
	out, errOut, ok := notchCLI(t, path, args...)
	if ok {
		t.Fatalf("notch %v succeeded (%q), want an error containing %q", args, out, want)
	}
	if !strings.Contains(errOut, want) {
		t.Errorf("notch %v stderr = %q, want it to contain %q", args, errOut, want)
	}
}

func decodeJSON[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return v
}

func TestClients_AddEditDelete(t *testing.T) {
	path := emptyDB(t)

	c := decodeJSON[clientOutput](t, mustCLI(t, path, "clients", "add", "--name", " Acme Co ", "--rate", "85", "-json"))
	if c.ID == 0 || c.Name != "Acme Co" || c.HourlyRate != 85 {
		t.Fatalf("add = %+v, want Acme Co at 85 (name trimmed)", c)
	}
	if out := mustCLI(t, path, "clients", "add", "--name", "Globex"); !strings.Contains(out, "added client") {
		t.Errorf("add text = %q", out)
	}
	if g := decodeJSON[[]clientOutput](t, mustCLI(t, path, "clients", "-json")); len(g) != 2 || g[1].HourlyRate != 0 {
		t.Errorf("list = %+v, want 2 clients, Globex at the default rate 0", g)
	}

	id := jsonID(c.ID)
	e := decodeJSON[clientOutput](t, mustCLI(t, path, "clients", "edit", "--id", id, "--rate", "92.50", "-json"))
	if e.Name != "Acme Co" || e.HourlyRate != 92.5 {
		t.Errorf("edit --rate = %+v, want name kept, rate 92.5", e)
	}
	e = decodeJSON[clientOutput](t, mustCLI(t, path, "clients", "edit", "--id", id, "--name", "Acme Inc", "-json"))
	if e.Name != "Acme Inc" || e.HourlyRate != 92.5 {
		t.Errorf("edit --name = %+v, want rate kept", e)
	}

	d := decodeJSON[deleteOutput](t, mustCLI(t, path, "clients", "delete", "--id", id, "-json"))
	if d.ID != c.ID || d.Entries != 0 {
		t.Errorf("delete = %+v", d)
	}
	if g := decodeJSON[[]clientOutput](t, mustCLI(t, path, "clients", "-json")); len(g) != 1 || g[0].Name != "Globex" {
		t.Errorf("after delete = %+v, want only Globex", g)
	}
}

func TestClients_RejectsBadInput(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "clients", "add", "--name", "Acme Co", "--rate", "85")

	failCLI(t, path, "already exists", "clients", "add", "--name", "Acme Co")
	failCLI(t, path, "hourly rate must be a number", "clients", "add", "--name", "X", "--rate", "$85")
	failCLI(t, path, "hourly rate must be a number", "clients", "add", "--name", "X", "--rate", "NaN")
	failCLI(t, path, "hourly rate must be a number", "clients", "add", "--name", "X", "--rate", "-5")
	failCLI(t, path, "hourly rate must be a number", "clients", "add", "--name", "X", "--rate", "1e308")
	failCLI(t, path, "--name can't be empty", "clients", "add", "--name", "  ")
	failCLI(t, path, "tabs or line breaks", "clients", "add", "--name", "a\tb")
	failCLI(t, path, "tabs or line breaks", "clients", "add", "--name", "a\u2028b")
	failCLI(t, path, "quote values with spaces", "clients", "add", "--name", "Acme", "Co")
	failCLI(t, path, "--id <client ID> is required", "clients", "edit", "--name", "Y")
	failCLI(t, path, "nothing to change", "clients", "edit", "--id", "1")
	failCLI(t, path, "no client with ID 9", "clients", "edit", "--id", "9", "--name", "Y")
	failCLI(t, path, "hourly rate must be a number", "clients", "edit", "--id", "1", "--rate", "abc")
	failCLI(t, path, "no client with ID 9", "clients", "delete", "--id", "9")
	failCLI(t, path, `like --yes=true`, "clients", "delete", "--id", "1", "--yes", "true")
	failCLI(t, path, `unknown clients command "remove"`, "clients", "remove")

	if g := decodeJSON[[]clientOutput](t, mustCLI(t, path, "clients", "-json")); len(g) != 1 || g[0].HourlyRate != 85 {
		t.Errorf("after rejected commands = %+v, want Acme Co unchanged", g)
	}
}

func TestProjects_AddEditDelete(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "clients", "add", "--name", "Acme Co")
	mustCLI(t, path, "clients", "add", "--name", "Globex")

	p := decodeJSON[projectOutput](t, mustCLI(t, path, "projects", "add", "--client", "1", "--name", "Website", "-json"))
	if p.Name != "Website" || p.ClientID != 1 || p.ClientName != "Acme Co" {
		t.Fatalf("add = %+v", p)
	}
	failCLI(t, path, `Acme Co already has a project named "Website"`, "projects", "add", "--client", "1", "--name", "Website")
	failCLI(t, path, "no client with ID 9", "projects", "add", "--client", "9", "--name", "API")
	failCLI(t, path, "--client <client ID> is required", "projects", "add", "--name", "API")
	mustCLI(t, path, "projects", "add", "--client", "2", "--name", "Website") // same name, other client

	id := jsonID(p.ID)
	failCLI(t, path, `Globex already has a project named "Website"`, "projects", "edit", "--id", id, "--client", "2")
	failCLI(t, path, "no client with ID 9", "projects", "edit", "--id", id, "--client", "9")
	failCLI(t, path, "nothing to change", "projects", "edit", "--id", id)

	e := decodeJSON[projectOutput](t, mustCLI(t, path, "projects", "edit", "--id", id, "--name", "Site", "--client", "2", "-json"))
	if e.Name != "Site" || e.ClientID != 2 || e.ClientName != "Globex" {
		t.Errorf("edit = %+v, want Globex › Site", e)
	}

	mustCLI(t, path, "projects", "delete", "--id", id)
	failCLI(t, path, "no project with ID", "projects", "delete", "--id", id)
	if g := decodeJSON[[]projectOutput](t, mustCLI(t, path, "projects", "-json")); len(g) != 1 {
		t.Errorf("after delete = %+v, want 1 project", g)
	}
}

func TestDelete_NeedsYesWhenEntriesWouldGo(t *testing.T) {
	path, projectID := seedTask(t, 2) // 3 finished entries on Acme Co › Website
	pid := jsonID(projectID)

	failCLI(t, path, "also deletes 3 entries -- pass --yes", "projects", "delete", "--id", pid)
	failCLI(t, path, "also deletes 3 entries across 1 project -- pass --yes", "clients", "delete", "--id", "1")

	mustCLI(t, path, "start", "--project", pid, "--task", "live")
	failCLI(t, path, "4 entries, including the running timer", "projects", "delete", "--id", pid)

	if es := decodeEntries(t, mustCLI(t, path, "entries", "-json")); len(es) != 4 {
		t.Fatalf("refused deletes left %d entries, want 4", len(es))
	}
	d := decodeJSON[deleteOutput](t, mustCLI(t, path, "clients", "delete", "--id", "1", "--yes", "-json"))
	if d.Projects != 1 || d.Entries != 4 {
		t.Errorf("delete --yes = %+v, want 1 project, 4 entries", d)
	}
	if es := decodeEntries(t, mustCLI(t, path, "entries", "-json")); len(es) != 0 {
		t.Errorf("after delete --yes: %d entries, want 0", len(es))
	}
}

func TestClientsProjects_JSONTotals(t *testing.T) {
	path := emptyDB(t)
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	acme, _ := d.CreateClient("Acme Co", 90)
	web, _ := d.CreateProject(acme.ID, "Website")
	api, _ := d.CreateProject(acme.ID, "API")
	idle, _ := d.CreateClient("Idle", 50)

	now := time.Now()
	monthStart := status.StartOfMonth(now)
	add := func(projectID int64, start, end time.Time, invoiced bool) {
		e, err := d.StartEntry(projectID, "work")
		if err != nil {
			t.Fatal(err)
		}
		e.StartTime, e.EndTime, e.Invoiced = start, &end, invoiced
		if err := d.UpdateEntry(e); err != nil {
			t.Fatal(err)
		}
	}
	// Ends a minute ago and lasts 30 minutes, clipped to this month if the
	// test runs in the month's first half hour (none of it, in its first
	// minute).
	end := now.Add(-time.Minute).Truncate(time.Second)
	start := end.Add(-30 * time.Minute)
	clipped := start
	if clipped.Before(monthStart) {
		clipped = monthStart
	}
	recent := max(int64(end.Sub(clipped)/time.Second), 0)
	add(web.ID, start, end, false)
	add(api.ID, start, end, true) // invoiced: counts this month, not unbilled
	lastYear := now.AddDate(-1, 0, 0).Truncate(time.Second)
	add(web.ID, lastYear, lastYear.Add(time.Hour), false) // unbilled, not this month
	if _, err := d.StartEntry(web.ID, "running"); err != nil {
		t.Fatal(err)
	}
	d.Close()

	money := func(secs int64) float64 { return status.Cents(float64(secs) / 3600 * 90) }

	projects := decodeJSON[[]projectOutput](t, mustCLI(t, path, "projects", "-json"))
	byID := map[int64]projectOutput{}
	for _, p := range projects {
		byID[p.ID] = p
	}
	if p := byID[web.ID]; p.MonthSeconds != recent || p.MonthEarned != money(recent) || p.Unbilled != status.Cents(1800.0/3600*90+90) {
		t.Errorf("Website = %+v, want %ds and $%.2f this month, $%.2f unbilled", p, recent, money(recent), 1800.0/3600*90+90)
	}
	if p := byID[api.ID]; p.MonthSeconds != recent || p.Unbilled != 0 {
		t.Errorf("API = %+v, want %ds this month and nothing unbilled", p, recent)
	}

	clients := decodeJSON[[]clientOutput](t, mustCLI(t, path, "clients", "-json"))
	if len(clients) != 2 {
		t.Fatalf("clients = %+v", clients)
	}
	a, i := clients[0], clients[1]
	if a.ID != acme.ID || a.HourlyRate != 90 || a.MonthSeconds != 2*recent ||
		a.MonthEarned != money(2*recent) || a.Unbilled != byID[web.ID].Unbilled {
		t.Errorf("Acme Co = %+v, want both projects' totals", a)
	}
	if i.ID != idle.ID || i.MonthSeconds != 0 || i.MonthEarned != 0 || i.Unbilled != 0 {
		t.Errorf("Idle = %+v, want zeros", i)
	}

	if out := mustCLI(t, path, "clients"); out != "1\tAcme Co\n2\tIdle\n" {
		t.Errorf("text list = %q, unchanged format expected", out)
	}
}

func jsonID(id int64) string { return strconv.FormatInt(id, 10) }

// A rate saved before rates were checked (the TUI once took NaN or 1e308)
// must not break the listings the bar panel polls.
func TestListings_SurviveUnusableStoredRate(t *testing.T) {
	path, _ := seedTask(t, 1)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE clients SET hourly_rate = 1e308`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	// Make the entries long enough that 1e308 an hour overflows.
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	es, _ := d.ListEntries(0, "", "", false)
	for _, e := range es {
		end := e.StartTime.Add(2 * time.Hour)
		e.EndTime = &end
		if err := d.UpdateEntry(e); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()

	for _, args := range [][]string{{"clients", "-json"}, {"projects", "-json"}, {"summary", "-json"}, {"entries", "-json"}} {
		out := mustCLI(t, path, args...)
		if strings.Contains(out, "Inf") || strings.Contains(out, "NaN") {
			t.Errorf("notch %v = %s", args, out)
		}
	}
	if c := decodeJSON[[]clientOutput](t, mustCLI(t, path, "clients", "-json")); c[0].HourlyRate != 0 {
		t.Errorf("hourlyRate = %v, want an unusable stored rate shown as 0", c[0].HourlyRate)
	}
}
