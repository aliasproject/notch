package main

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/report"
	"github.com/aliasproject/notch/internal/status"
)

func TestReport_JSONMatchesSeed(t *testing.T) {
	// seedRange: Acme Co › Website at 85/h on Nov 2 (1:00, 0:15) and Nov 5
	// (2:00); Globex › API at 120/h on Nov 3 (0:30).
	path := seedRange(t)
	mustCLI(t, path, "edit", "--id", "1", "--invoiced") // 1:00 of Acme: outstanding

	rep := decodeJSON[report.Report](t, mustCLI(t, path, "report", "--from", "2026-11-02", "--to", "2026-11-04", "-json"))
	if rep.From != "2026-11-02" || rep.To != "2026-11-04" {
		t.Errorf("range = %+v", rep.Range)
	}
	// Nov 2–4: entries 1, 2, 3 = 1:45. Earned 1.25 h × 85 + 0.5 h × 120 = 166.25.
	if rep.Seconds != 6300 || rep.Entries != 3 || rep.Earned != 166.25 || rep.Invoiced != 1 {
		t.Errorf("totals = %+v", rep.Counts)
	}
	if rep.Outstanding != 85 || rep.Unbilled != 81.25 || rep.UnbilledEntries != 2 {
		t.Errorf("outstanding %v, unbilled %v (%d entries); want 85, 81.25 (2)", rep.Outstanding, rep.Unbilled, rep.UnbilledEntries)
	}
	if len(rep.Days) != 3 || rep.Days[0].Seconds != 4500 || rep.Days[1].Seconds != 1800 || rep.Days[2].Seconds != 0 {
		t.Errorf("days = %+v", rep.Days)
	}
	if len(rep.Clients) != 2 || rep.Clients[0].Name != "Acme Co" || len(rep.Clients[0].Projects) != 1 ||
		rep.Clients[0].Projects[0].Name != "Website" || rep.Clients[1].Earned != 60 {
		t.Errorf("clients = %+v", rep.Clients)
	}
}

func TestReport_CSV(t *testing.T) {
	path := seedRange(t)
	out := mustCLI(t, path, "report", "--range", "all", "--csv")
	rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || strings.Join(rows[0], ",") != strings.Join(report.CSVHeader, ",") {
		t.Fatalf("rows = %q, want the header and 4 entries", rows)
	}
	if rows[1][7] != "Homepage build" || rows[4][7] != "homepage copy" {
		t.Errorf("rows not oldest first: %q", rows)
	}
}

func TestReport_TextAndDefaults(t *testing.T) {
	path := seedRange(t)
	out := mustCLI(t, path, "report", "--range", "all")
	for _, want := range []string{"range\tall time\n", "hours\t3:45:00\t4 entries\n", "Acme Co\t3:15:00\t0/3 invoiced\t0/3 paid\t$276.25\n", "  Website\t"} {
		if !strings.Contains(out, want) {
			t.Errorf("text report missing %q:\n%s", want, out)
		}
	}
	// No range flags: this month, up to today.
	now := time.Now()
	def := decodeJSON[report.Report](t, mustCLI(t, path, "report", "-json"))
	if want := status.StartOfMonth(now).Format("2006-01-02"); def.From != want || def.To != now.Format("2006-01-02") {
		t.Errorf("default range = %+v, want %s to today", def.Range, want)
	}
}

// The text output counts entries with the right noun: "1 entry", "2 entries",
// "0 entries" (ALI-2672).
func TestReport_TextPluralisesEntries(t *testing.T) {
	path := seedRange(t)
	for _, tc := range []struct{ day, hours, unbilled string }{
		{"2026-11-05", "hours\t2:00:00\t1 entry\n", "unbilled\t$170.00\t1 entry\n"},
		{"2026-11-02", "hours\t1:15:00\t2 entries\n", "unbilled\t$106.25\t2 entries\n"},
		{"2026-10-01", "hours\t0:00:00\t0 entries\n", "unbilled\t$0.00\t0 entries\n"},
	} {
		out := mustCLI(t, path, "report", "--from", tc.day, "--to", tc.day)
		for _, want := range []string{tc.hours, tc.unbilled} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: text report missing %q:\n%s", tc.day, want, out)
			}
		}
	}
}

func TestReport_RejectsBadInput(t *testing.T) {
	path := emptyDB(t)
	failCLI(t, path, "use either -json or --csv", "report", "-json", "--csv")
	failCLI(t, path, "use either --range or --from/--to", "report", "--range", "week", "--to", "2026-12-01")
	failCLI(t, path, `unknown range "fortnight"`, "report", "--range", "fortnight")
	failCLI(t, path, "want a date like", "report", "--from", "2026-13-01")
	failCLI(t, path, "--from is after --to", "report", "--from", "2026-12-05", "--to", "2026-12-01")
	failCLI(t, path, "unexpected argument", "report", "week")
}
