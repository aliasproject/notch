package main

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/ui/views"
)

// TestKeySheetHasCLI checks that every key on the ? keys sheet that does
// something names a notch command, and that the command exists, takes
// -json and has every flag the sheet names (ALI-2992). A new key needs a
// CLI command (or views.NavOnly when it only moves around the TUI), so
// an agent can do everything a person can without driving the TUI.
func TestKeySheetHasCLI(t *testing.T) {
	path := emptyDB(t)
	help := map[string]string{} // "clients add" → its -h output
	for _, g := range views.KeyGroups() {
		for _, k := range g.Keys {
			where := g.Title + " " + k.Key + " (" + k.Label + ")"
			if k.CLI == "" {
				t.Errorf("%s: no CLI command; name one, or views.NavOnly for navigation", where)
				continue
			}
			if k.CLI == views.NavOnly {
				continue
			}
			for _, c := range strings.Split(k.CLI, "; ") {
				words, flags := splitCommand(c)
				if len(words) == 0 {
					t.Errorf("%s: %q names no command", where, c)
					continue
				}
				cmd := strings.Join(words, " ")
				out, ok := help[cmd]
				if !ok {
					out = commandHelp(t, path, words)
					help[cmd] = out
				}
				if out == "" {
					t.Errorf("%s: notch %s has no flags (is it a command?)", where, cmd)
					continue
				}
				for _, f := range append([]string{"json"}, flags...) {
					if !hasFlag(out, f) {
						t.Errorf("%s: notch %s has no -%s flag", where, cmd, f)
					}
				}
			}
		}
	}
}

// splitCommand splits "edit --id --paid" into its words ("edit") and the
// flag names it mentions ("id", "paid").
func splitCommand(c string) (words, flags []string) {
	for _, f := range strings.Fields(c) {
		if strings.HasPrefix(f, "-") {
			flags = append(flags, strings.TrimLeft(f, "-"))
		} else if len(flags) == 0 {
			words = append(words, f)
		}
	}
	return words, flags
}

// commandHelp runs "notch <words> -h" and returns the flag list Go's flag
// package prints, or "" if the command isn't one (an unknown command
// prints some other command's usage, or none). An unknown first word
// would start the TUI, so the run is cut off after a few seconds.
func commandHelp(t *testing.T, path string, words []string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], append(words, "-h")...)
	cmd.Env = append(os.Environ(), "NOTCH_TEST_CLI=1", "NOTCH_DB="+path)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	_ = cmd.Run() // -h exits 0 or 2 depending on the command; only the usage matters
	if !strings.Contains(errOut.String(), "Usage of "+strings.Join(words, " ")+":") {
		return ""
	}
	return errOut.String()
}

// hasFlag reports whether flag -name is in a flag package usage listing.
func hasFlag(usage, name string) bool {
	return regexp.MustCompile(`(?m)^\s+-` + regexp.QuoteMeta(name) + `(\s|$)`).MatchString(usage)
}

// The check itself: a command without -json, or without a flag the
// sheet names, is caught, and so is a word that isn't a command.
func TestKeySheetHasCLI_CatchesGaps(t *testing.T) {
	usage := "Usage of x:\n  -id int\n    \tentry ID\n  -jsonish\n    \tnot it\n  -paid\n"
	if hasFlag(usage, "json") {
		t.Error("-jsonish counted as -json")
	}
	if !hasFlag(usage, "id") || !hasFlag(usage, "paid") {
		t.Error("-id or -paid not found")
	}
	path := emptyDB(t)
	// "clients" with an unknown action lists clients instead of failing,
	// and prints no "Usage of clients frobnicate:" header.
	if commandHelp(t, path, []string{"clients", "frobnicate"}) != "" {
		t.Error("clients frobnicate looked like a command")
	}
	if !hasFlag(commandHelp(t, path, []string{"clients", "add"}), "json") {
		t.Error("clients add -json not found")
	}
}

func TestStartStopDelete_JSON(t *testing.T) {
	path := emptyDB(t)

	// Nothing running: stop is a no-op, and says so.
	if got := decodeEntries(t, mustCLI(t, path, "stop", "-json")); len(got) != 0 {
		t.Fatalf("stop -json with nothing running = %+v, want []", got)
	}
	if out := mustCLI(t, path, "stop"); out != "nothing was running\n" {
		t.Errorf("stop with nothing running printed %q", out)
	}

	started := decodeEntries(t, mustCLI(t, path, "start", "--task", "Logo @Acme/Brand", "-json"))
	if len(started) != 1 {
		t.Fatalf("start -json = %+v, want one entry", started)
	}
	s := started[0]
	if s.ID == 0 || s.Task != "Logo" || s.ClientName != "Acme" || s.ProjectName != "Brand" || s.EndTime != "" {
		t.Errorf("start -json = %+v, want the running \"Logo\" on Acme / Brand", s)
	}
	// A running entry's duration (and earnings) grow between the two
	// commands, so compare it with those taken out.
	running := func(e entryOutput) entryOutput { e.DurationSeconds, e.Earned = 0, 0; return e }
	if listed := startEntries(t, path); len(listed) != 1 || running(listed[0]) != running(s) {
		t.Errorf("start -json printed %+v, entries -json lists %+v", s, listed)
	}

	stopped := decodeEntries(t, mustCLI(t, path, "stop", "-json"))
	if len(stopped) != 1 || stopped[0].ID != s.ID || stopped[0].EndTime == "" {
		t.Fatalf("stop -json = %+v, want entry %d with an end time", stopped, s.ID)
	}
	if listed := startEntries(t, path); listed[0] != stopped[0] {
		t.Errorf("stop -json printed %+v, entries -json lists %+v", stopped[0], listed[0])
	}

	// Text stop names what it stopped.
	second := decodeEntries(t, mustCLI(t, path, "start", "--task", "Copy @Acme/Brand", "-json"))[0]
	if out := mustCLI(t, path, "stop"); out != "stopped entry "+jsonID(second.ID)+"\n" {
		t.Errorf("stop printed %q, want it to name entry %d", out, second.ID)
	}

	// A finished entry logged after the fact comes back with its end.
	past := decodeEntries(t, mustCLI(t, path, "start", "--task", "Call @Acme/Brand",
		"--start", minuteAgo(60*time.Minute).Format(time.RFC3339),
		"--end", minuteAgo(30*time.Minute).Format(time.RFC3339), "-json"))
	if len(past) != 1 || past[0].EndTime == "" || past[0].DurationSeconds != 1800 {
		t.Errorf("start --start --end -json = %+v, want one 30-minute finished entry", past)
	}

	deleted := decodeEntries(t, mustCLI(t, path, "delete", "--id", jsonID(s.ID), "-json"))
	if len(deleted) != 1 || deleted[0] != stopped[0] {
		t.Errorf("delete --id -json = %+v, want %+v", deleted, stopped[0])
	}

	// A whole task: every entry of it, as it was.
	mustCLI(t, path, "start", "--task", "Call @Acme/Brand")
	deleted = decodeEntries(t, mustCLI(t, path, "delete", "--project", jsonID(s.ProjectID), "--task", "Call", "-json"))
	if len(deleted) != 2 {
		t.Fatalf("delete --project --task -json = %+v, want the task's 2 entries", deleted)
	}
	for _, e := range deleted {
		if e.Task != "Call" {
			t.Errorf("deleted %+v, want only \"Call\" entries", e)
		}
	}
	if left := startEntries(t, path); len(left) != 1 || left[0].ID != second.ID {
		t.Errorf("after the deletes, entries = %+v, want only entry %d", left, second.ID)
	}

	// Without -json, delete's text output is unchanged.
	if out := mustCLI(t, path, "delete", "--id", jsonID(second.ID)); out != "" {
		t.Errorf("delete --id printed %q, want nothing", out)
	}
}
