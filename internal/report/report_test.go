package report

import (
	"bytes"
	"encoding/csv"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/model"
)

func at(m time.Month, d, h, min int) time.Time {
	return time.Date(2026, m, d, h, min, 0, 0, time.Local)
}

var (
	harbor   = &model.Client{ID: 1, Name: "Harbor & Pine", HourlyRate: 120}
	internal = &model.Client{ID: 2, Name: "internal", HourlyRate: 0}
	website  = &model.Project{ID: 10, ClientID: 1, Name: "Website", Client: harbor}
	booking  = &model.Project{ID: 11, ClientID: 1, Name: "booking app", Client: harbor}
	tooling  = &model.Project{ID: 20, ClientID: 2, Name: "notch", Client: internal}
)

func entry(id int64, p *model.Project, task string, start, end time.Time, invoiced, paid bool) *model.Entry {
	return &model.Entry{ID: id, ProjectID: p.ID, Project: p, Task: task,
		StartTime: start, EndTime: &end, Invoiced: invoiced, Paid: paid}
}

// sample is newest first, like ListEntries.
func sample() []*model.Entry {
	running := entry(7, website, "live", at(12, 3, 13, 0), at(12, 3, 13, 0), false, false)
	running.EndTime = nil
	return []*model.Entry{
		running,
		entry(6, tooling, "Release", at(12, 3, 10, 0), at(12, 3, 12, 10), false, false),
		entry(5, booking, "Late fix", at(12, 2, 23, 30), at(12, 3, 1, 0), false, false), // crosses midnight
		entry(4, website, "Hero", at(12, 1, 9, 0), at(12, 1, 11, 30), true, false),
		entry(3, website, "Legacy", at(12, 1, 8, 0), at(12, 1, 8, 30), false, true), // paid, not invoiced
		entry(2, website, "Old", at(11, 20, 10, 0), at(11, 20, 11, 0), true, true),
	}
}

func TestPreset(t *testing.T) {
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local) // a Thursday
	for name, want := range map[string]Range{
		"today": {"2026-12-03", "2026-12-03"},
		"week":  {"2026-11-30", "2026-12-03"},
		"month": {"2026-12-01", "2026-12-03"},
		"year":  {"2026-01-01", "2026-12-03"},
		"all":   {},
	} {
		got, err := Preset(name, now)
		if err != nil || got != want {
			t.Errorf("Preset(%q) = %+v, %v; want %+v", name, got, err, want)
		}
	}
	if _, err := Preset("fortnight", now); err == nil {
		t.Error("Preset(fortnight): want an error")
	}
}

func TestParseRange(t *testing.T) {
	if r, err := ParseRange("2026-12-01", ""); err != nil || r != (Range{From: "2026-12-01"}) {
		t.Errorf("open end: %+v, %v", r, err)
	}
	for _, bad := range [][2]string{{"2026-13-01", ""}, {"", "12/03/2026"}, {"2026-12-05", "2026-12-01"}} {
		if _, err := ParseRange(bad[0], bad[1]); err == nil {
			t.Errorf("ParseRange(%q, %q): want an error", bad[0], bad[1])
		}
	}
}

func TestEntries_FiltersByLocalStartDayAndSkipsRunning(t *testing.T) {
	got := Entries(sample(), Range{"2026-12-02", "2026-12-03"})
	var ids []int64
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if want := []int64{5, 6}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v (oldest first, the midnight-crossing entry on its start day, no running entry)", ids, want)
	}
}

func TestBuild(t *testing.T) {
	rep := Build(sample(), Range{"2026-12-01", "2026-12-03"})

	// Entries 3, 4, 5, 6: 0:30 + 2:30 + 1:30 + 2:10 = 6:40.
	if rep.Seconds != 6*3600+40*60 || rep.Entries != 4 || rep.Invoiced != 1 || rep.Paid != 1 {
		t.Errorf("totals = %+v", rep.Counts)
	}
	// Harbor & Pine's 0:30 + 2:30 + 1:30 = 4.5 h at 120 = 540; internal is at 0.
	if rep.Earned != 540 {
		t.Errorf("earned = %v, want 540", rep.Earned)
	}
	if want := math.Round(540/(400.0/60)*100) / 100; rep.AverageRate != want {
		t.Errorf("averageRate = %v, want %v", rep.AverageRate, want)
	}
	// Outstanding: entry 4 (invoiced, not paid) = 300. Unbilled: 5 and 6 =
	// 180 + 0; the legacy paid-not-invoiced entry 3 is neither.
	if rep.Outstanding != 300 || rep.Unbilled != 180 || rep.UnbilledEntries != 2 {
		t.Errorf("outstanding %v, unbilled %v over %d entries; want 300, 180, 2", rep.Outstanding, rep.Unbilled, rep.UnbilledEntries)
	}

	wantDays := []Day{{"2026-12-01", 3 * 3600}, {"2026-12-02", 5400}, {"2026-12-03", 7800}}
	if !reflect.DeepEqual(rep.Days, wantDays) {
		t.Errorf("days = %+v, want %+v", rep.Days, wantDays)
	}

	if len(rep.Clients) != 2 || rep.Clients[0].Name != "Harbor & Pine" || rep.Clients[1].Name != "internal" {
		t.Fatalf("clients = %+v, want Harbor & Pine then internal (case-insensitive order)", rep.Clients)
	}
	h := rep.Clients[0]
	if h.Seconds != 4*3600+30*60 || h.Entries != 3 || h.Earned != 540 || h.HourlyRate != 120 {
		t.Errorf("Harbor & Pine = %+v", h)
	}
	if len(h.Projects) != 2 || h.Projects[0].Name != "booking app" || h.Projects[1].Name != "Website" {
		t.Fatalf("projects = %+v, want booking app then Website", h.Projects)
	}
	if w := h.Projects[1]; w.Entries != 2 || w.Invoiced != 1 || w.Paid != 1 || w.Earned != 360 {
		t.Errorf("Website = %+v, want 2 entries, 1 invoiced, 1 paid, 360", w)
	}
}

func TestBuild_DaysCoverTheRangeAndOpenSides(t *testing.T) {
	rep := Build(sample(), Range{"2026-11-29", "2026-12-01"})
	if len(rep.Days) != 3 || rep.Days[0] != (Day{"2026-11-29", 0}) || rep.Days[2].Seconds != 3*3600 {
		t.Errorf("days = %+v, want 3 days with empty ones as 0", rep.Days)
	}
	all := Build(sample(), Range{})
	if n := len(all.Days); n != 14 || all.Days[0].Date != "2026-11-20" || all.Days[n-1].Date != "2026-12-03" {
		t.Errorf("all-time days run %v…%v (%d), want 2026-11-20…2026-12-03 (14)", all.Days[0].Date, all.Days[n-1].Date, n)
	}
	// Wider than a year: only the entries' span, not millions of rows.
	wide := Build(sample(), Range{"2026-01-01", "9999-12-31"})
	if n := len(wide.Days); n != 14 || wide.Days[0].Date != "2026-11-20" {
		t.Errorf("wide range days = %d from %v, want 14 from 2026-11-20", n, wide.Days[0].Date)
	}
	if year := Build(sample(), Range{"2026-01-01", "2026-12-31"}); len(year.Days) != 365 {
		t.Errorf("a year's range lists %d days, want all 365", len(year.Days))
	}
	for _, r := range []Range{{"", "9999-12-31"}, {"0001-01-01", ""}} {
		if d := Build(sample(), r).Days; len(d) != 14 || d[0].Date != "2026-11-20" || d[13].Date != "2026-12-03" {
			t.Errorf("one-sided wide range %+v lists %d days, want the 14 of the entries' span", r, len(d))
		}
	}
	if d := Build(sample(), Range{"", "2026-12-05"}).Days; len(d) != 16 || d[15] != (Day{"2026-12-05", 0}) {
		t.Errorf("open start, near end: %d days, want 16 ending at an empty 2026-12-05", len(d))
	}
	if none := Build(sample(), Range{"2000-01-01", "2001-12-31"}); len(none.Days) != 0 {
		t.Errorf("wide range with no entries lists %d days, want 0", len(none.Days))
	}

	empty := Build(nil, Range{})
	if empty.Days == nil || len(empty.Days) != 0 || empty.Clients == nil || empty.Earned != 0 || empty.AverageRate != 0 {
		t.Errorf("empty report = %+v, want empty (non-nil) lists and zeros", empty)
	}
}

func TestWriteCSV(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteCSV(&buf, Entries(sample(), Range{"2026-12-02", "2026-12-02"})); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{CSVHeader, {
		"2026-12-02", "2026-12-02 23:30", "2026-12-03 01:00", "1:30:00", "1.50",
		"Harbor & Pine", "booking app", "Late fix", "", "120.00", "180.00", "no", "no",
	}}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %q\nwant  %q", rows, want)
	}
}

func TestWriteCSV_DefusesFormulas(t *testing.T) {
	for in, want := range map[string]string{
		`=HYPERLINK("x")`: `'=HYPERLINK("x")`,
		"+1":              "'+1",
		"-2":              "'-2",
		"@SUM(A1)":        "'@SUM(A1)",
		"  =1+1":          "'  =1+1",
		"Hero layout":     "Hero layout",
		"":                "",
	} {
		e := entry(1, website, in, at(12, 1, 9, 0), at(12, 1, 10, 0), false, false)
		e.Notes = in
		var buf bytes.Buffer
		if err := WriteCSV(&buf, []*model.Entry{e}); err != nil {
			t.Fatal(err)
		}
		rows, _ := csv.NewReader(&buf).ReadAll()
		if got := rows[1][7]; got != want {
			t.Errorf("task %q written as %q, want %q", in, got, want)
		}
		if got := rows[1][8]; got != want {
			t.Errorf("notes %q written as %q, want %q", in, got, want)
		}
	}
}
