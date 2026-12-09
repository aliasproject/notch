package main

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/report"
)

// End-to-end tests for the commands that had none (ALI-2995), each on a
// scratch NOTCH_DB through the exec harness in cli_edit_test.go.

// statusJSON is the part of status -json these tests read.
type statusJSON struct {
	Text        string `json:"text"`
	Class       string `json:"class"`
	EntryID     int64  `json:"entryId"`
	Task        string `json:"task"`
	StartTime   string `json:"startTime"`
	ProjectID   int64  `json:"projectId"`
	ProjectName string `json:"projectName"`
	ClientName  string `json:"clientName"`
}

func TestStatus_JSON(t *testing.T) {
	path := emptyDB(t)
	idle := decodeJSON[statusJSON](t, mustCLI(t, path, "status", "-json"))
	if idle.Class != "idle" || idle.EntryID != 0 || idle.Task != "" {
		t.Errorf("idle status -json = %+v, want class idle and no entry", idle)
	}

	e := decodeEntries(t, mustCLI(t, path, "start", "--task", "Logo @Acme/Brand", "-json"))[0]
	got := decodeJSON[statusJSON](t, mustCLI(t, path, "status", "-json"))
	if got.Class != "running" || got.EntryID != e.ID || got.Task != "Logo" ||
		got.ProjectID != e.ProjectID || got.ProjectName != "Brand" || got.ClientName != "Acme" ||
		got.StartTime != e.StartTime || got.Text == "" {
		t.Errorf("running status -json = %+v, want entry %+v", got, e)
	}
	if out := mustCLI(t, path, "status"); out == "" || out == "\n" {
		t.Error("status printed nothing for a running timer")
	}
}

func TestTasks_JSON(t *testing.T) {
	path, projectID := seedTask(t, 2) // "build" ×2, then "other"
	mustCLI(t, path, "edit", "--id", "1", "--invoiced")

	tasks := decodeJSON[[]taskOutput](t, mustCLI(t, path, "tasks", "-json"))
	if len(tasks) != 2 {
		t.Fatalf("tasks -json = %+v, want 2 tasks", tasks)
	}
	byTask := map[string]taskOutput{}
	for _, task := range tasks {
		byTask[task.Task] = task
	}
	build, other := byTask["build"], byTask["other"]
	if build.ProjectID != projectID || build.ProjectName != "Website" || build.ClientName != "Acme Co" ||
		build.EntryCount != 2 || build.InvoicedCount != 1 || build.PaidCount != 0 {
		t.Errorf("build = %+v, want 2 entries (1 invoiced) on Acme Co › Website", build)
	}
	if other.ProjectID != projectID || other.EntryCount != 1 || other.InvoicedCount != 0 {
		t.Errorf("other = %+v, want 1 entry on the same project", other)
	}

	if got := decodeJSON[[]taskOutput](t, mustCLI(t, path, "tasks", "--limit", "1", "-json")); len(got) != 1 {
		t.Errorf("tasks --limit 1 -json = %+v, want 1 task", got)
	}
	if got := decodeJSON[[]taskOutput](t, mustCLI(t, emptyDB(t), "tasks", "-json")); len(got) != 0 {
		t.Errorf("tasks -json on an empty database = %+v, want []", got)
	}
}

// stop stops every running entry, even two (which only an older version
// or a race could leave), and names each one.
func TestStop_StopsEveryRunningEntry(t *testing.T) {
	path, projectID := seedTask(t, 0)
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := d.StartEntry(projectID, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.StartEntry(projectID, "b")
	if err != nil {
		t.Fatal(err)
	}
	d.Close()

	want := "stopped entry " + jsonID(a.ID) + "\nstopped entry " + jsonID(b.ID) + "\n"
	if out := mustCLI(t, path, "stop"); out != want {
		t.Errorf("stop printed %q, want %q", out, want)
	}
	for _, e := range startEntries(t, path) {
		if e.EndTime == "" {
			t.Errorf("entry %d still running after stop", e.ID)
		}
	}
	if got := decodeJSON[statusJSON](t, mustCLI(t, path, "status", "-json")); got.Class != "idle" {
		t.Errorf("status after stop = %+v, want idle", got)
	}
	failCLI(t, path, "unexpected argument", "stop", "now")

	// Nothing running: a line saying so, and -json prints [], not null.
	if out := mustCLI(t, path, "stop"); out != "nothing was running\n" {
		t.Errorf("idle stop printed %q", out)
	}
	if out := strings.TrimSpace(mustCLI(t, path, "stop", "-json")); out != "[]" {
		t.Errorf("idle stop -json printed %q, want []", out)
	}
}

// watch prints "changed" when another process writes. It runs until
// killed, so the test kills it once it has seen a change.
func TestWatch_SeesAWrite(t *testing.T) {
	path := emptyDB(t)
	cmd := exec.Command(os.Args[0], "watch")
	cmd.Env = append(os.Environ(), "NOTCH_TEST_CLI=1", "NOTCH_DB="+path)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()

	// Buffered, so the reader never blocks once the test has returned.
	lines := make(chan string, 64)
	go func() {
		s := bufio.NewScanner(stdout)
		for s.Scan() {
			lines <- s.Text()
		}
		close(lines)
	}()

	// watch has no "ready" signal, so keep writing until it reports one:
	// a write before its watch is set up goes unseen.
	deadline := time.After(15 * time.Second)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("watch exited before reporting a change: %s", errOut.String())
			}
			if line != "changed" {
				t.Fatalf("watch printed %q, want \"changed\"", line)
			}
			return
		case <-tick.C:
			mustCLI(t, path, "start", "--task", "ping")
		case <-deadline:
			t.Fatal("watch reported no change in 15s")
		}
	}
}

func TestVersion_JSON(t *testing.T) {
	path := emptyDB(t)
	v := decodeJSON[versionOutput](t, mustCLI(t, path, "version", "-json"))
	if v.Version == "" || v.Go != runtime.Version() || v.OS != runtime.GOOS || v.Arch != runtime.GOARCH || v.Source == "" {
		t.Errorf("version -json = %+v", v)
	}
	if out := mustCLI(t, path, "version"); out != mustCLI(t, path, "--version") {
		t.Errorf("version = %q, --version = %q; want the same line", out, mustCLI(t, path, "--version"))
	}
}

// TestScenario_ADaysWork does a day's work through the CLI only, the way
// an agent would, at fixed times (ALIAS_FAKE_NOW, in UTC): seed the
// sample, add a client and project, start and stop a timer, mark it
// invoiced, log a second one, and check the day's report to the cent.
func TestScenario_ADaysWork(t *testing.T) {
	path := emptyDB(t)
	at := func(hm string) string { return "2026-06-24T" + hm + ":00Z" }
	notchAt(t, path, "2026-06-17T14:30:00Z", "seed", "--sample")

	client := decodeJSON[clientOutput](t, notchAt(t, path, at("08:00"), "clients", "add", "--name", "Northwind", "--rate", "100", "-json"))
	project := decodeJSON[projectOutput](t, notchAt(t, path, at("08:00"), "projects", "add", "--client", jsonID(client.ID), "--name", "Booking app", "-json"))

	// Starting stops the sample's running timer, a week old by now.
	started := decodeEntries(t, notchAt(t, path, at("09:00"), "start", "--project", jsonID(project.ID), "--task", "Design", "-json"))
	if len(started) != 1 || started[0].StartTime != at("09:00") || started[0].ClientName != "Northwind" {
		t.Fatalf("start -json = %+v, want Design on Northwind from 09:00", started)
	}
	id := started[0].ID
	if got := decodeJSON[statusJSON](t, notchAt(t, path, at("09:10"), "status", "-json")); got.EntryID != id {
		t.Errorf("status at 09:10 = %+v, want entry %d running", got, id)
	}

	stopped := decodeEntries(t, notchAt(t, path, at("10:30"), "stop", "-json"))
	if len(stopped) != 1 || stopped[0].ID != id || stopped[0].DurationSeconds != 5400 || stopped[0].Earned != 150 {
		t.Fatalf("stop -json = %+v, want entry %d at 1:30, 150 earned", stopped, id)
	}
	edited := decodeJSON[entryOutput](t, notchAt(t, path, at("10:31"), "edit", "--id", jsonID(id), "--invoiced", "-json"))
	if !edited.Invoiced || edited.DurationSeconds != 5400 {
		t.Errorf("edit --invoiced -json = %+v, want it invoiced, still 1:30", edited)
	}

	notchAt(t, path, at("11:00"), "start", "--project", jsonID(project.ID), "--task", "Call")
	notchAt(t, path, at("11:30"), "stop")

	rep := decodeJSON[report.Report](t, notchAt(t, path, at("18:00"), "report", "--from", "2026-06-24", "--to", "2026-06-24", "-json"))
	if rep.Seconds != 7200 || rep.Entries != 2 || rep.Invoiced != 1 || rep.Paid != 0 || rep.Earned != 200 {
		t.Errorf("report totals = %+v, want 2:00 over 2 entries, 1 invoiced, 200 earned", rep.Counts)
	}
	if rep.Outstanding != 150 || rep.Unbilled != 50 || rep.UnbilledEntries != 1 || rep.AverageRate != 100 {
		t.Errorf("report outstanding %v, unbilled %v (%d), average %v; want 150, 50 (1), 100",
			rep.Outstanding, rep.Unbilled, rep.UnbilledEntries, rep.AverageRate)
	}
	if len(rep.Clients) != 1 || rep.Clients[0].ID != client.ID || len(rep.Clients[0].Projects) != 1 ||
		rep.Clients[0].Projects[0].ID != project.ID || rep.Clients[0].Projects[0].Seconds != 7200 {
		t.Errorf("report clients = %+v, want Northwind › Booking app with 2:00", rep.Clients)
	}
	if got := decodeJSON[statusJSON](t, notchAt(t, path, at("18:00"), "status", "-json")); got.Class != "idle" {
		t.Errorf("status at the end = %+v, want idle", got)
	}
}
