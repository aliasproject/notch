package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/aliasproject/notch/internal/clock"
)

// notchAt runs notch with ALIAS_FAKE_NOW=at and fails the test unless it
// exits 0.
func notchAt(t *testing.T, path, at string, args ...string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	// TZ pinned: the fixed times are UTC, and local days must not move
	// with the machine's zone.
	cmd.Env = append(os.Environ(), "TZ=UTC", "NOTCH_TEST_CLI=1", "NOTCH_DB="+path, clock.Env+"="+at)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s=%s notch %v: %v: %s", clock.Env, at, args, err, errOut.String())
	}
	return out.String()
}

// Seed, start at a fixed time, stop at a later one: the duration is
// exact, and so is the sample's running timer (ALI-2993).
func TestFakeNow_SeedStartStopIsExact(t *testing.T) {
	path := emptyDB(t)
	const t0 = "2026-06-17T14:30:00Z"
	notchAt(t, path, t0, "seed", "--sample")

	// The sample's running timer started 1:23:46 before t0.
	status := decodeJSON[statusJSONShape](t, notchAt(t, path, t0, "status", "-json"))
	if status.Task != "Pricing page layout" || status.StartTime != "2026-06-17T13:06:14Z" {
		t.Errorf("status after seed = %+v, want the sample's running timer from 13:06:14", status)
	}

	started := decodeEntries(t, notchAt(t, path, "2026-06-17T15:00:00Z", "start", "--task", "Agent run @Acme/Tests", "-json"))
	if len(started) != 1 || started[0].StartTime != "2026-06-17T15:00:00Z" {
		t.Fatalf("start -json = %+v, want a start at 15:00:00", started)
	}
	stopped := decodeEntries(t, notchAt(t, path, "2026-06-17T15:45:30Z", "stop", "-json"))
	if len(stopped) != 1 || stopped[0].ID != started[0].ID {
		t.Fatalf("stop -json = %+v, want entry %d", stopped, started[0].ID)
	}

	for _, e := range decodeEntries(t, notchAt(t, path, "2026-06-18T09:00:00Z", "entries", "-json")) {
		switch e.Task {
		case "Agent run":
			if e.DurationSeconds != 45*60+30 || e.EndTime != "2026-06-17T15:45:30Z" {
				t.Errorf("Agent run = %+v, want exactly 45:30, ending 15:45:30", e)
			}
		case "Pricing page layout":
			// Stopped by the start at 15:00:00: 1:53:46.
			if e.DurationSeconds != 1*3600+53*60+46 {
				t.Errorf("sample running timer = %+v, want 1:53:46 once stopped by the start", e)
			}
		}
	}
}

// statusJSONShape is the part of status -json this test reads.
type statusJSONShape struct {
	Task      string `json:"task"`
	StartTime string `json:"startTime"`
}

func TestSeed_RefusesADatabaseWithData(t *testing.T) {
	path := emptyDB(t)
	mustCLI(t, path, "seed", "--sample")
	if n := len(decodeEntries(t, mustCLI(t, path, "entries", "-json"))); n != 7 {
		t.Errorf("seed --sample added %d entries, want 7", n)
	}
	failCLI(t, path, "already has clients or entries", "seed", "--sample")

	path = emptyDB(t)
	mustCLI(t, path, "clients", "add", "--name", "Mine")
	failCLI(t, path, "already has clients or entries", "seed", "--sample")
	failCLI(t, emptyDB(t), "pass --sample", "seed")

	// Never the default database, even an empty one.
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "seed", "--sample")
	cmd.Env = append(os.Environ(), "NOTCH_TEST_CLI=1", "NOTCH_DB=", "HOME="+home, "XDG_DATA_HOME="+home)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "NOTCH_DB") {
		t.Errorf("seed without NOTCH_DB: %v, %q; want a refusal naming NOTCH_DB", err, out)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("seed without NOTCH_DB wrote to %s: %v", home, entries)
	}
}

func TestFakeNow_RejectsABadValue(t *testing.T) {
	path := emptyDB(t)
	cmd := exec.Command(os.Args[0], "status")
	cmd.Env = append(os.Environ(), "NOTCH_TEST_CLI=1", "NOTCH_DB="+path, clock.Env+"=yesterday")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "want RFC 3339") {
		t.Errorf("status with %s=yesterday: %v, %q; want an RFC 3339 error", clock.Env, err, out)
	}
}
