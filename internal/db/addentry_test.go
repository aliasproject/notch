package db

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAddEntry_RunningStopsOthersFinishedDoesNot(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "notch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pid, err := d.EnsureUncategorizedProject()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first, err := d.AddEntry(pid, "first", "", now.Add(-time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	end := now.Add(-2 * time.Hour)
	if _, err := d.AddEntry(pid, "logged", "n", now.Add(-3*time.Hour), &end); err != nil {
		t.Fatal(err)
	}
	if stopped(t, d, first.ID) {
		t.Fatal("adding a finished entry stopped the running one")
	}
	if _, err := d.AddEntry(pid, "second", "", now, nil); err != nil {
		t.Fatal(err)
	}
	if !stopped(t, d, first.ID) {
		t.Fatal("adding a running entry left the first one running")
	}
}

func stopped(t *testing.T, d *DB, id int64) bool {
	t.Helper()
	var end *string
	if err := d.sql.QueryRow(`SELECT end_time FROM entries WHERE id=?`, id).Scan(&end); err != nil {
		t.Fatal(err)
	}
	return end != nil
}

// A start before the running entry's own is refused, and the running
// entry is left as it was.
func TestAddEntry_RefusesStartBeforeRunning(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "notch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pid, err := d.EnsureUncategorizedProject()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	running, err := d.AddEntry(pid, "running", "", now.Add(-time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddEntry(pid, "too early", "", now.Add(-2*time.Hour), nil); !errors.Is(err, ErrRunningStartedLater) {
		t.Fatalf("start before the running entry: err %v, want ErrRunningStartedLater", err)
	}
	if stopped(t, d, running.ID) {
		t.Error("a refused start stopped the running entry")
	}
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d entries after a refused start, want 1 (%v)", n, err)
	}
}
