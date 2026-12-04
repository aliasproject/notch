// Package report builds notch's time and money report for a date range:
// the totals, hours by day, and rows by client and project that the
// redesigned TUI Reports tab and the bar panel show, and the per-entry CSV
// both export. "notch report" prints it. The TUI's Reports tab (ALI-2618)
// and the panel (ALI-2622) are to switch to this package; until then the
// TUI's tab still uses db.ReportByProject, which reads start dates in UTC,
// so near midnight the two can put an entry on different days.
package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/status"
)

const dateLayout = "2006-01-02"

// Range is an inclusive span of local dates, YYYY-MM-DD. An empty From or
// To leaves that side open. An entry belongs to the range if it started on
// one of its days, like the Timers list and "notch entries --from/--to": a
// timer that runs past midnight counts on the day it started.
type Range struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Presets lists the names Preset accepts.
var Presets = []string{"today", "week", "month", "year", "all"}

// Preset returns the range a preset names, as of now: today, this week
// (Monday start), this month or this year, each up to today, or all time.
func Preset(name string, now time.Time) (Range, error) {
	today := now.Format(dateLayout)
	switch name {
	case "today":
		return Range{today, today}, nil
	case "week":
		return Range{status.StartOfWeek(now).Format(dateLayout), today}, nil
	case "month":
		return Range{status.StartOfMonth(now).Format(dateLayout), today}, nil
	case "year":
		return Range{fmt.Sprintf("%d-01-01", now.Year()), today}, nil
	case "all":
		return Range{}, nil
	}
	return Range{}, fmt.Errorf("unknown range %q: use %s", name, strings.Join(Presets, ", "))
}

// ParseRange checks a custom range's dates and order.
func ParseRange(from, to string) (Range, error) {
	for _, d := range []struct{ name, val string }{{"from", from}, {"to", to}} {
		if d.val == "" {
			continue
		}
		if _, err := time.ParseInLocation(dateLayout, d.val, time.Local); err != nil {
			return Range{}, fmt.Errorf("--%s %q: want a date like 2026-12-03", d.name, d.val)
		}
	}
	if from != "" && to != "" && from > to {
		return Range{}, fmt.Errorf("--from is after --to")
	}
	return Range{from, to}, nil
}

// Contains reports whether the local date day (YYYY-MM-DD) is in r.
func (r Range) Contains(day string) bool {
	return (r.From == "" || day >= r.From) && (r.To == "" || day <= r.To)
}

// Entries returns the finished entries in all that started in r, oldest
// first. The running timer is left out, as in the TUI's report, until it
// stops.
func Entries(all []*model.Entry, r Range) []*model.Entry {
	var out []*model.Entry
	for _, e := range all {
		if e.EndTime != nil && r.Contains(localDay(e.StartTime)) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartTime.Equal(out[j].StartTime) {
			return out[i].StartTime.Before(out[j].StartTime)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func localDay(t time.Time) string { return t.Local().Format(dateLayout) }

// Counts is the time, entry counts and money shared by the report's totals
// and each of its client and project rows. Money is at each client's
// current hourly rate, rounded to cents once per row.
type Counts struct {
	Seconds  int64   `json:"seconds"`
	Entries  int     `json:"entries"`
	Invoiced int     `json:"invoiced"`
	Paid     int     `json:"paid"`
	Earned   float64 `json:"earned"`

	earned float64 // unrounded, for adding up
}

func (c *Counts) add(e *model.Entry) {
	c.Seconds += int64(e.Duration() / time.Second)
	c.Entries++
	if e.Invoiced {
		c.Invoiced++
	}
	if e.Paid {
		c.Paid++
	}
	c.earned += e.Earnings(status.HourlyRate(e))
}

func (c *Counts) round() { c.Earned = status.Cents(c.earned) }

// Report is the whole report for one range.
type Report struct {
	Range
	Counts
	// AverageRate is Earned over the hours, or 0 with no time.
	AverageRate float64 `json:"averageRate"`
	// Outstanding is the earnings of entries invoiced but not paid, and
	// Unbilled of those not yet invoiced, both within the range. An entry
	// an older version saved as paid but not invoiced is neither, as in
	// "notch summary".
	Outstanding     float64     `json:"outstanding"`
	Unbilled        float64     `json:"unbilled"`
	UnbilledEntries int         `json:"unbilledEntries"`
	Days            []Day       `json:"days"`
	Clients         []ClientRow `json:"clients"`
}

// Day is the time started on one local date.
type Day struct {
	Date    string `json:"date"`
	Seconds int64  `json:"seconds"`
}

// ClientRow is one client's share of the report, with its projects.
type ClientRow struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	HourlyRate float64 `json:"hourlyRate"`
	Counts
	Projects []ProjectRow `json:"projects"`
}

// ProjectRow is one project's share of the report.
type ProjectRow struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Counts
}

// Build makes the report for r from entries, which may hold entries outside
// r and the running one: Build keeps only what Entries does. Days lists
// every date from r's start to its end, with zero for a day with no time;
// an open side of r ends at the first or last entry instead. Clients and
// their projects are sorted by name.
func Build(entries []*model.Entry, r Range) Report {
	in := Entries(entries, r)
	rep := Report{Range: r, Days: []Day{}, Clients: []ClientRow{}}

	byDay := map[string]int64{}
	clients := map[int64]*ClientRow{}
	projects := map[int64]*ProjectRow{}
	clientOf := map[int64]int64{} // project ID → client ID
	var outstanding, unbilled float64
	for _, e := range in {
		rep.add(e)
		byDay[localDay(e.StartTime)] += int64(e.Duration() / time.Second)
		money := e.Earnings(status.HourlyRate(e))
		switch {
		case e.Paid:
		case !e.Invoiced:
			unbilled += money
			rep.UnbilledEntries++
		default:
			outstanding += money
		}

		var clientID int64
		clientName, projectName := "", ""
		if e.Project != nil {
			clientID, projectName = e.Project.ClientID, e.Project.Name
			if e.Project.Client != nil {
				clientName = e.Project.Client.Name
			}
		}
		c := clients[clientID]
		if c == nil {
			c = &ClientRow{ID: clientID, Name: clientName, HourlyRate: status.HourlyRate(e)}
			clients[clientID] = c
		}
		c.add(e)
		p := projects[e.ProjectID]
		if p == nil {
			p = &ProjectRow{ID: e.ProjectID, Name: projectName}
			projects[e.ProjectID] = p
			clientOf[e.ProjectID] = clientID
		}
		p.add(e)
	}

	rep.round()
	if rep.Seconds > 0 {
		rep.AverageRate = status.Cents(rep.earned / (float64(rep.Seconds) / 3600))
	}
	rep.Outstanding, rep.Unbilled = status.Cents(outstanding), status.Cents(unbilled)
	rep.Days = days(r, in, byDay)

	for id, p := range projects {
		p.round()
		c := clients[clientOf[id]]
		c.Projects = append(c.Projects, *p)
	}
	for _, c := range clients {
		c.round()
		sort.Slice(c.Projects, func(i, j int) bool {
			return byName(c.Projects[i].Name, c.Projects[i].ID, c.Projects[j].Name, c.Projects[j].ID)
		})
		rep.Clients = append(rep.Clients, *c)
	}
	sort.Slice(rep.Clients, func(i, j int) bool {
		return byName(rep.Clients[i].Name, rep.Clients[i].ID, rep.Clients[j].Name, rep.Clients[j].ID)
	})
	return rep
}

// byName orders by name ignoring case, then by ID, so the order is the
// same on every run (Build collects rows from maps).
func byName(a string, aID int64, b string, bID int64) bool {
	if la, lb := strings.ToLower(a), strings.ToLower(b); la != lb {
		return la < lb
	}
	return aID < bID
}

// maxFullDays is the longest span whose every date Days lists: a year,
// leap day included. Past that, it lists only the dates from the first
// entry to the last, so a range like --to 9999-12-31 can't build millions
// of rows.
const maxFullDays = 366

// days lists each date of r. An open side runs to the first or last entry
// instead, and so does the whole list if the span is longer than
// maxFullDays.
func days(r Range, in []*model.Entry, byDay map[string]int64) []Day {
	out := []Day{}
	from, to := r.From, r.To
	var first, last string
	if len(in) > 0 {
		first, last = localDay(in[0].StartTime), localDay(in[len(in)-1].StartTime)
	}
	if from == "" {
		from = first
	}
	if to == "" {
		to = last
	}
	if from == "" || to == "" {
		return out // open and no entries: no span to list
	}
	if spanDays(from, to) > maxFullDays {
		if len(in) == 0 {
			return out
		}
		from, to = first, last // in already lies within r
	}
	start, err1 := time.ParseInLocation(dateLayout, from, time.Local)
	end, err2 := time.ParseInLocation(dateLayout, to, time.Local)
	if err1 != nil || err2 != nil {
		return out
	}
	// AddDate on the date, not +24h, so a DST change can't skip or repeat one.
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		day := d.Format(dateLayout)
		out = append(out, Day{Date: day, Seconds: byDay[day]})
	}
	return out
}

// spanDays counts the dates from from to to, inclusive, or 0 if either
// doesn't parse.
func spanDays(from, to string) int {
	a, err1 := time.Parse(dateLayout, from)
	b, err2 := time.Parse(dateLayout, to)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours()/24) + 1
}

// CSVHeader is the first row WriteCSV writes.
var CSVHeader = []string{
	"date", "start", "end", "duration", "hours", "client", "project", "task",
	"notes", "hourly_rate", "earned", "invoiced", "paid",
}

// WriteCSV writes one row per entry, oldest first, for invoicing: the local
// start date, start and end as local date and time (an entry can end the
// next day), duration as h:mm:ss and as decimal hours, the client's
// current rate and the entry's earnings rounded to cents, and yes/no for
// invoiced and paid. Text that a spreadsheet would read as a formula is
// prefixed with an apostrophe.
func WriteCSV(w io.Writer, entries []*model.Entry) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	for _, e := range entries {
		if e.EndTime == nil {
			continue
		}
		secs := int64(e.Duration() / time.Second)
		rate := status.HourlyRate(e)
		clientName, projectName := "", ""
		if e.Project != nil {
			projectName = e.Project.Name
			if e.Project.Client != nil {
				clientName = e.Project.Client.Name
			}
		}
		row := []string{
			localDay(e.StartTime),
			e.StartTime.Local().Format("2006-01-02 15:04"),
			e.EndTime.Local().Format("2006-01-02 15:04"),
			fmt.Sprintf("%d:%02d:%02d", secs/3600, (secs%3600)/60, secs%60),
			strconv.FormatFloat(float64(secs)/3600, 'f', 2, 64),
			safeCell(clientName), safeCell(projectName), safeCell(e.Task), safeCell(e.Notes),
			strconv.FormatFloat(rate, 'f', 2, 64),
			strconv.FormatFloat(status.Cents(e.Earnings(rate)), 'f', 2, 64),
			yesNo(e.Invoiced), yesNo(e.Paid),
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// safeCell stops a spreadsheet running a cell as a formula: one whose
// first character, after any spaces, is =, +, -, @, a tab or a carriage
// return gets a leading apostrophe.
func safeCell(s string) string {
	if t := strings.TrimLeft(s, " "); t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + s
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
