package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/status"
)

// seedRange makes a database with finished entries on fixed local dates:
//
//	1  2026-11-02 09:00–10:00  Acme Co › Website   "Homepage build"  (85/h)
//	2  2026-11-02 23:30–23:45  Acme Co › Website   "Login fix"       (85/h)
//	3  2026-11-03 09:00–09:30  Globex › API        "Rate limits"     (120/h)
//	4  2026-11-05 14:00–16:00  Acme Co › Website   "homepage copy"   (85/h)
func seedRange(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notch.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer d.Close()
	project := func(client string, rate float64, name string) int64 {
		c, err := d.CreateClient(client, rate)
		if err != nil {
			t.Fatalf("CreateClient: %v", err)
		}
		p, err := d.CreateProject(c.ID, name)
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}
		return p.ID
	}
	acme, globex := project("Acme Co", 85, "Website"), project("Globex", 120, "API")
	at := func(day, hour, min int) time.Time { return time.Date(2026, 11, day, hour, min, 0, 0, time.Local) }
	for _, x := range []struct {
		project    int64
		task       string
		start, end time.Time
	}{
		{acme, "Homepage build", at(2, 9, 0), at(2, 10, 0)},
		{acme, "Login fix", at(2, 23, 30), at(2, 23, 45)},
		{globex, "Rate limits", at(3, 9, 0), at(3, 9, 30)},
		{acme, "homepage copy", at(5, 14, 0), at(5, 16, 0)},
	} {
		e, err := d.StartEntry(x.project, x.task)
		if err != nil {
			t.Fatalf("StartEntry: %v", err)
		}
		end := x.end
		e.StartTime, e.EndTime = x.start, &end
		if err := d.UpdateEntry(e); err != nil {
			t.Fatalf("UpdateEntry: %v", err)
		}
	}
	return path
}

func entryIDs(es []entryOutput) []int64 {
	ids := make([]int64, len(es))
	for i, e := range es {
		ids[i] = e.ID
	}
	return ids
}

func TestEntries_Range(t *testing.T) {
	path := seedRange(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"one day, late-night entry included", []string{"--from", "2026-11-02", "--to", "2026-11-02"}, "[2 1]"},
		{"open-ended from", []string{"--from", "2026-11-03"}, "[4 3]"},
		{"open-ended to", []string{"--to", "2026-11-02"}, "[2 1]"},
		{"all time", nil, "[4 3 2 1]"},
		{"query, case-insensitive", []string{"--query", "HOMEPAGE"}, "[4 1]"},
		{"query within a range", []string{"--from", "2026-11-03", "--query", "home"}, "[4]"},
		{"one project", []string{"--project", "2"}, "[3]"},
		{"limit", []string{"--limit", "2"}, "[4 3]"},
	}
	for _, c := range cases {
		stdout, stderr, ok := notchCLI(t, path, append([]string{"entries", "-json"}, c.args...)...)
		if !ok {
			t.Fatalf("%s: %s", c.name, stderr)
		}
		var got []entryOutput
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("%s: decode %q: %v", c.name, stdout, err)
		}
		if ids := fmt.Sprint(entryIDs(got)); ids != c.want {
			t.Errorf("%s: ids = %s, want %s", c.name, ids, c.want)
		}
	}
}

func TestEntries_JSONCarriesClientProjectAndMoney(t *testing.T) {
	path := seedRange(t)
	stdout, stderr, ok := notchCLI(t, path, "entries", "-json", "--from", "2026-11-03", "--to", "2026-11-03")
	if !ok {
		t.Fatalf("entries: %s", stderr)
	}
	var got []entryOutput
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	want := entryOutput{
		ID: 3, ProjectID: 2, ProjectName: "API", ClientID: 2, ClientName: "Globex",
		Task: "Rate limits", DurationSeconds: 1800, HourlyRate: 120, Earned: 60,
	}
	if len(got) != 1 {
		t.Fatalf("got %d entries, want 1", len(got))
	}
	g := got[0]
	g.StartTime, g.EndTime = "", ""
	if g != want {
		t.Errorf("entry = %+v\nwant    %+v", g, want)
	}
}

func TestEntries_RejectsBadInput(t *testing.T) {
	path := seedRange(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--task", "x"}, "--task needs --project"},
		{[]string{"--project", "1", "--task", "x", "--from", "2026-11-01"}, "leave out --task"},
		{[]string{"--from", "11/02/2026"}, "want a date like"},
		{[]string{"--from", "2026-11-05", "--to", "2026-11-01"}, "--from is after --to"},
		{[]string{"--limit", "0"}, "--limit must be at least 1"},
	} {
		_, stderr, ok := notchCLI(t, path, append([]string{"entries"}, c.args...)...)
		if ok || !strings.Contains(stderr, c.want) {
			t.Errorf("%v: ok=%v stderr=%q, want an error containing %q", c.args, ok, stderr, c.want)
		}
	}
}

// The task mode keeps its old shape and default limit of 20.
func TestEntries_TaskModeUnchanged(t *testing.T) {
	path := seedRange(t)
	stdout, stderr, ok := notchCLI(t, path, "entries", "-json", "--project", "1", "--task", "Login fix")
	if !ok {
		t.Fatalf("entries: %s", stderr)
	}
	var got []entryOutput
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("got %s (err %v), want entry 2 only", stdout, err)
	}
}

func TestSummary_JSONMoney(t *testing.T) {
	path := seedRange(t)
	// Invoice entry 1 and pay it; invoice entry 3 only.
	for _, args := range [][]string{
		{"edit", "--id", "1", "--invoiced", "--paid"},
		{"edit", "--id", "3", "--invoiced"},
	} {
		if _, stderr, ok := notchCLI(t, path, args...); !ok {
			t.Fatalf("%v: %s", args, stderr)
		}
	}
	stdout, stderr, ok := notchCLI(t, path, "summary", "-json")
	if !ok {
		t.Fatalf("summary: %s", stderr)
	}
	var got status.Summary
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	// The seeded entries are in the past, so nothing today or this week.
	// Unbilled: entry 2 (15m at 85 = 21.25) and 4 (2h at 85 = 170).
	// Outstanding: entry 3 (30m at 120 = 60). Entry 1 is paid.
	want := status.Summary{Unbilled: 191.25, Outstanding: 60}
	if got != want {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
}

// Moving an entry to another client's project: -json shows the new
// project, client, rate and earnings, not the ones it was loaded with.
func TestEdit_JSONAfterMoveShowsNewProject(t *testing.T) {
	path := seedRange(t)
	stdout, stderr, ok := notchCLI(t, path, "edit", "--id", "1", "--client-name", "Globex", "--project-name", "API", "-json")
	if !ok {
		t.Fatalf("edit: %s", stderr)
	}
	var e entryOutput
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if e.ProjectID != 2 || e.ProjectName != "API" || e.ClientName != "Globex" || e.HourlyRate != 120 || e.Earned != 120 {
		t.Errorf("-json = %+v, want project 2 API, Globex, 120/h, earned 120 (1h)", e)
	}
}
