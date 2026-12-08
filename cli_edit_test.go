package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/db"
)

// TestMain lets a test run the notch CLI in a child process: with
// NOTCH_TEST_CLI=1 the test binary acts as notch itself. The CLI exits
// the process on errors, so it can't run in the test's own.
func TestMain(m *testing.M) {
	if os.Getenv("NOTCH_TEST_CLI") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// notchCLI runs `notch args...` against the database at dbPath and
// returns stdout, stderr and whether it exited 0.
func notchCLI(t *testing.T, dbPath string, args ...string) (string, string, bool) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "NOTCH_TEST_CLI=1", "NOTCH_DB="+dbPath)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatalf("run notch %v: %v", args, err)
		}
	}
	return out.String(), errOut.String(), err == nil
}

// seedTask creates entries 1..n (stopped) of task "build" on a fresh
// database's project, plus entry n+1 of task "other", and returns the
// database path and the project's ID.
func seedTask(t *testing.T, n int) (string, int64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notch.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer d.Close()
	c, err := d.CreateClient("Acme Co", 85)
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	p, err := d.CreateProject(c.ID, "Website")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	for i := 0; i <= n; i++ {
		task := "build"
		if i == n {
			task = "other"
		}
		e, err := d.StartEntry(p.ID, task)
		if err != nil {
			t.Fatalf("StartEntry: %v", err)
		}
		if err := d.StopEntry(e.ID); err != nil {
			t.Fatalf("StopEntry: %v", err)
		}
	}
	return path, p.ID
}

func decodeEntries(t *testing.T, s string) []entryOutput {
	t.Helper()
	var out []entryOutput
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return out
}

func TestEditBilling_OneEntry(t *testing.T) {
	path, _ := seedTask(t, 2)

	_, stderr, ok := notchCLI(t, path, "edit", "--id", "1", "--paid")
	if ok || !strings.Contains(stderr, "must be invoiced before it can be paid") {
		t.Fatalf("--paid on an uninvoiced entry: ok=%v stderr=%q, want an error", ok, stderr)
	}

	stdout, stderr, ok := notchCLI(t, path, "edit", "--id", "1", "--invoiced", "--paid", "-json")
	if !ok {
		t.Fatalf("--invoiced --paid: %s", stderr)
	}
	var e entryOutput
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if e.ID != 1 || !e.Invoiced || !e.Paid {
		t.Fatalf("-json = %+v, want entry 1 invoiced and paid", e)
	}

	stdout, stderr, ok = notchCLI(t, path, "edit", "--id", "1", "--invoiced=false", "-json")
	if !ok {
		t.Fatalf("--invoiced=false: %s", stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if e.Invoiced || e.Paid {
		t.Fatalf("-json = %+v, want un-invoicing to clear paid too", e)
	}

	// Entry 2 is untouched throughout.
	stdout, _, _ = notchCLI(t, path, "entries", "--project", "1", "--task", "build", "-json")
	for _, x := range decodeEntries(t, stdout) {
		if x.ID == 2 && (x.Invoiced || x.Paid) {
			t.Errorf("entry 2 = %+v, want it untouched", x)
		}
	}
}

func TestEditBilling_WholeTask(t *testing.T) {
	path, project := seedTask(t, 2)
	pid := "1"
	if project != 1 {
		t.Fatalf("project ID = %d, want 1", project)
	}

	_, stderr, ok := notchCLI(t, path, "edit", "--from-project", pid, "--from-task", "build", "--paid")
	if ok || !strings.Contains(stderr, "must be invoiced") {
		t.Fatalf("--paid on uninvoiced entries: ok=%v stderr=%q, want an error", ok, stderr)
	}

	stdout, stderr, ok := notchCLI(t, path, "edit", "--from-project", pid, "--from-task", "build", "--invoiced", "-json")
	if !ok {
		t.Fatalf("--invoiced: %s", stderr)
	}
	got := decodeEntries(t, stdout)
	if len(got) != 2 {
		t.Fatalf("-json listed %d entries, want the task's 2", len(got))
	}
	for _, x := range got {
		if !x.Invoiced || x.Paid {
			t.Errorf("entry %d = %+v, want invoiced, not paid", x.ID, x)
		}
	}

	// Rename and mark paid in one call: billing applies to the renamed entries.
	stdout, stderr, ok = notchCLI(t, path, "edit", "--from-project", pid, "--from-task", "build", "--task", "build v2", "--paid")
	if !ok || strings.TrimSpace(stdout) != "updated 2 entries" {
		t.Fatalf("rename + --paid: ok=%v stdout=%q stderr=%q", ok, stdout, stderr)
	}
	stdout, _, _ = notchCLI(t, path, "entries", "--project", pid, "--task", "build v2", "-json")
	for _, x := range decodeEntries(t, stdout) {
		if !x.Invoiced || !x.Paid {
			t.Errorf("entry %d = %+v, want invoiced and paid", x.ID, x)
		}
	}
	stdout, _, _ = notchCLI(t, path, "entries", "--project", pid, "--task", "other", "-json")
	for _, x := range decodeEntries(t, stdout) {
		if x.Invoiced || x.Paid {
			t.Errorf("other task's entry %d = %+v, want it untouched", x.ID, x)
		}
	}
}

// Editing or deleting a whole task counts entries with the right noun:
// "1 entry", not "1 entries" (ALI-2672, ALI-2720).
func TestEditDelete_WholeTaskSaysOneEntry(t *testing.T) {
	path, _ := seedTask(t, 1)
	stdout, stderr, ok := notchCLI(t, path, "edit", "--from-project", "1", "--from-task", "build", "--invoiced")
	if !ok || strings.TrimSpace(stdout) != "updated 1 entry" {
		t.Errorf("edit: ok=%v stdout=%q stderr=%q, want \"updated 1 entry\"", ok, stdout, stderr)
	}
	stdout, stderr, ok = notchCLI(t, path, "delete", "--project", "1", "--task", "build")
	if !ok || strings.TrimSpace(stdout) != "deleted 1 entry" {
		t.Errorf("delete: ok=%v stdout=%q stderr=%q, want \"deleted 1 entry\"", ok, stdout, stderr)
	}
}

// With two entries both commands say "2 entries" (ALI-2720).
func TestEditDelete_WholeTaskSaysTwoEntries(t *testing.T) {
	path, _ := seedTask(t, 2)
	stdout, stderr, ok := notchCLI(t, path, "edit", "--from-project", "1", "--from-task", "build", "--invoiced")
	if !ok || strings.TrimSpace(stdout) != "updated 2 entries" {
		t.Errorf("edit: ok=%v stdout=%q stderr=%q, want \"updated 2 entries\"", ok, stdout, stderr)
	}
	stdout, stderr, ok = notchCLI(t, path, "delete", "--project", "1", "--task", "build")
	if !ok || strings.TrimSpace(stdout) != "deleted 2 entries" {
		t.Errorf("delete: ok=%v stdout=%q stderr=%q, want \"deleted 2 entries\"", ok, stdout, stderr)
	}
	stdout, _, _ = notchCLI(t, path, "entries", "--project", "1", "--task", "other", "-json")
	if e := decodeEntries(t, stdout); len(e) != 1 {
		t.Errorf("other task has %d entries after deleting build, want 1", len(e))
	}
}

// "--invoiced false" must fail, not set invoiced and drop the rest.
func TestEdit_RejectsSpaceSeparatedBool(t *testing.T) {
	path, _ := seedTask(t, 1)
	_, stderr, ok := notchCLI(t, path, "edit", "--id", "1", "--invoiced", "false", "--paid=false")
	if ok || !strings.Contains(stderr, `unexpected argument "false"`) {
		t.Fatalf("ok=%v stderr=%q, want an unexpected-argument error", ok, stderr)
	}
	stdout, _, _ := notchCLI(t, path, "entries", "--project", "1", "--task", "build", "-json")
	if e := decodeEntries(t, stdout); len(e) != 1 || e[0].Invoiced {
		t.Fatalf("entries = %+v, want entry 1 left uninvoiced", e)
	}
}

func TestEditBilling_RunningEntry(t *testing.T) {
	path, _ := seedTask(t, 1)
	if _, stderr, ok := notchCLI(t, path, "start", "--project", "1", "--task", "live"); !ok {
		t.Fatalf("start: %s", stderr)
	}

	// The running entry (no --id), and its task as a whole.
	for _, args := range [][]string{
		{"edit", "--invoiced"},
		{"edit", "--from-project", "1", "--from-task", "live", "--invoiced", "--paid", "--client-name", "New Co"},
	} {
		_, stderr, ok := notchCLI(t, path, args...)
		if ok || !strings.Contains(stderr, "stop the timer") {
			t.Fatalf("%v: ok=%v stderr=%q, want a stop-the-timer error", args, ok, stderr)
		}
	}
	// The rejected task edit must not have created "New Co".
	stdout, _, _ := notchCLI(t, path, "clients")
	if strings.Contains(stdout, "New Co") {
		t.Errorf("clients = %q, want no client created by a rejected edit", stdout)
	}

	// Stopping it in the same edit makes it invoiceable.
	start := time.Now().Add(-2 * time.Minute).Format(time.RFC3339)
	end := time.Now().Add(-time.Minute).Format(time.RFC3339)
	stdout, stderr, ok := notchCLI(t, path, "edit", "--invoiced", "--start", start, "--end", end, "-json")
	if !ok {
		t.Fatalf("--invoiced --end: %s", stderr)
	}
	var e entryOutput
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if !e.Invoiced || e.EndTime == "" {
		t.Fatalf("-json = %+v, want stopped and invoiced", e)
	}
}

// Older versions could store paid without invoiced. Such an entry must
// stay editable for its other fields; only a billing flag applies the rules.
func TestEdit_LegacyPaidNotInvoicedStaysEditable(t *testing.T) {
	path, _ := seedTask(t, 1)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(`UPDATE entries SET paid=1, invoiced=0 WHERE id=1`); err != nil {
		t.Fatalf("seed legacy state: %v", err)
	}
	raw.Close()

	if _, stderr, ok := notchCLI(t, path, "edit", "--id", "1", "--task", "renamed"); !ok {
		t.Fatalf("rename one entry: %s", stderr)
	}
	if _, stderr, ok := notchCLI(t, path, "edit", "--from-project", "1", "--from-task", "renamed", "--task", "again"); !ok {
		t.Fatalf("rename the task: %s", stderr)
	}
	// Un-invoicing clears the stray paid, as in the TUI.
	stdout, stderr, ok := notchCLI(t, path, "edit", "--id", "1", "--invoiced=false", "-json")
	if !ok {
		t.Fatalf("--invoiced=false: %s", stderr)
	}
	var e entryOutput
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if e.Invoiced || e.Paid {
		t.Fatalf("-json = %+v, want neither invoiced nor paid", e)
	}
}

func TestEdit_UnexpectedArgumentHint(t *testing.T) {
	path, _ := seedTask(t, 1)
	_, stderr, _ := notchCLI(t, path, "edit", "--id", "1", "--task", "Fix", "login")
	if !strings.Contains(stderr, `unexpected argument "login" -- quote values with spaces`) {
		t.Errorf("stderr = %q, want the quoting hint", stderr)
	}
	_, stderr, _ = notchCLI(t, path, "edit", "--id", "1", "--invoiced", "1", "--paid")
	if !strings.Contains(stderr, `like --invoiced=1`) {
		t.Errorf("stderr = %q, want the = hint for a bool value", stderr)
	}
}
