package main

import (
	"strings"
	"testing"
	"time"
)

func startEntries(t *testing.T, path string) []entryOutput {
	t.Helper()
	return decodeJSON[[]entryOutput](t, mustCLI(t, path, "entries", "-json"))
}

func TestStart_QuickAddPlacesTheTimer(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "start", "--task", "Logo explorations @Fieldnote Studio/Brand refresh")
	got := startEntries(t, path)
	if len(got) != 1 {
		t.Fatalf("got %d entries, want 1", len(got))
	}
	e := got[0]
	if e.Task != "Logo explorations" || e.ClientName != "Fieldnote Studio" || e.ProjectName != "Brand refresh" || e.EndTime != "" {
		t.Errorf("entry %+v: want a running \"Logo explorations\" on Fieldnote Studio / Brand refresh", e)
	}

	// Same names, other case: found, not created again. The first timer stops.
	mustCLI(t, path, "start", "--task", "Moodboard @fieldnote studio/brand REFRESH")
	got = startEntries(t, path)
	if len(got) != 2 || got[0].ProjectID != got[1].ProjectID {
		t.Fatalf("second quick add: %+v, want two entries on one project", got)
	}
	running := 0
	for _, e := range got {
		if e.EndTime == "" {
			running++
		}
	}
	if running != 1 {
		t.Errorf("%d running timers, want 1", running)
	}
	if out := mustCLI(t, path, "clients"); strings.Count(out, "Fieldnote") != 1 {
		t.Errorf("clients after two quick adds:\n%s", out)
	}
}

func TestStart_QuickAddClientOnly(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "start", "--task", "Call @Acme")
	e := startEntries(t, path)[0]
	if e.Task != "Call" || e.ClientName != "Acme" || e.ProjectName != "Acme" {
		t.Errorf("entry %+v: want \"Call\" on Acme / Acme, as --client-name alone does", e)
	}
}

// With placement flags, or no marker, the task is kept as typed.
func TestStart_TaskKeptAsTyped(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "start", "--client-name", "Acme", "--task", "Reply to @sam")
	mustCLI(t, path, "start", "--task", "Email bob@example.com")
	got := startEntries(t, path)
	tasks := map[string]string{}
	for _, e := range got {
		tasks[e.Task] = e.ClientName
	}
	if tasks["Reply to @sam"] != "Acme" {
		t.Errorf("with --client-name: %+v, want task \"Reply to @sam\" on Acme", got)
	}
	if c, ok := tasks["Email bob@example.com"]; !ok || c == "bob" || c == "example.com" {
		t.Errorf("email address: %+v, want the address kept in the task", got)
	}
}

func minuteAgo(d time.Duration) time.Time {
	return time.Now().Add(-d).Truncate(time.Minute)
}

func TestStart_PastTimes(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "start", "--task", "Running @Acme", "--start", minuteAgo(90*time.Minute).Format(time.RFC3339))

	from, to := minuteAgo(3*time.Hour), minuteAgo(2*time.Hour)
	mustCLI(t, path, "start", "--task", "Logged @Acme/Web", "--notes", "kickoff",
		"--start", from.Format("2006-01-02 15:04"), "--end", to.Format(time.RFC3339))
	var logged, running *entryOutput
	got := startEntries(t, path)
	for i := range got {
		switch got[i].Task {
		case "Logged":
			logged = &got[i]
		case "Running":
			running = &got[i]
		}
	}
	if logged == nil || running == nil {
		t.Fatalf("entries %+v: want Logged and Running", got)
	}
	if running.EndTime != "" {
		t.Error("--start with --end stopped the running timer; it should leave it alone")
	}
	if logged.EndTime == "" || logged.DurationSeconds != 3600 || logged.Notes != "kickoff" {
		t.Errorf("logged entry %+v: want a finished hour with notes", *logged)
	}
	if s, _ := time.Parse(time.RFC3339, logged.StartTime); !s.Equal(from) {
		t.Errorf("logged start %s, want %s", logged.StartTime, from.Format(time.RFC3339))
	}

	// --start alone: a timer that began then. The running one stops at
	// that time, so no time is counted twice.
	began := minuteAgo(45 * time.Minute)
	mustCLI(t, path, "start", "--task", "Late start", "--start", began.Format(time.RFC3339))
	for _, e := range startEntries(t, path) {
		switch e.Task {
		case "Late start":
			if s, _ := time.Parse(time.RFC3339, e.StartTime); e.EndTime != "" || !s.Equal(began) {
				t.Errorf("late start %+v: want running since %s", e, began.Format(time.RFC3339))
			}
		case "Running":
			if end, _ := time.Parse(time.RFC3339, e.EndTime); !end.Equal(began) {
				t.Errorf("earlier timer ended %q, want at the new start %s", e.EndTime, began.Format(time.RFC3339))
			}
		}
	}

	// Before the running timer's own start: refused, nothing changes.
	failCLI(t, path, "running timer started after", "start", "--task", "Too early @Newco",
		"--start", minuteAgo(time.Hour).Format(time.RFC3339))
	if out := mustCLI(t, path, "clients"); strings.Contains(out, "Newco") {
		t.Errorf("a refused start created its client:\n%s", out)
	}
	if n := len(startEntries(t, path)); n != 3 {
		t.Errorf("%d entries after a refused start, want 3", n)
	}
}

func TestStart_RejectsBadTimes(t *testing.T) {
	path := emptyDB(t)
	past := minuteAgo(time.Hour).Format(time.RFC3339)
	future := time.Now().Add(time.Hour).Format(time.RFC3339)
	for _, c := range []struct {
		want string
		args []string
	}{
		{"--end needs --start", []string{"--end", past}},
		{"in the future", []string{"--start", future}},
		{"in the future", []string{"--start", past, "--end", future}},
		{"before the start", []string{"--start", past, "--end", minuteAgo(2 * time.Hour).Format(time.RFC3339)}},
		{"--start:", []string{"--start", "yesterday"}},
		{"--end:", []string{"--start", past, "--end", "soon"}},
		{"unexpected argument", []string{"--task", "Two", "words"}},
	} {
		failCLI(t, path, c.want, append([]string{"start", "--task", "Bad @Newco/Site"}, c.args...)...)
	}
	// Nothing was written, not even the client the task names.
	if got := startEntries(t, path); len(got) != 0 {
		t.Errorf("rejected starts wrote %d entries", len(got))
	}
	if out := mustCLI(t, path, "clients"); strings.Contains(out, "Newco") {
		t.Errorf("a rejected start created its client:\n%s", out)
	}
}
