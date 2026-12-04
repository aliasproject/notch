package status

import (
	"math"
	"time"

	"github.com/aliasproject/notch/internal/model"
)

// Summary is the tracked time for today and for this week (Monday start,
// matching the TUI's own "this week" preset), in the local timezone. Only
// finished entries count: like "projects"' totalSeconds, a consumer showing
// a live total adds the running entry's own elapsed time on top, so it can
// tick locally instead of re-polling -- clipped to local midnight for today
// and to Monday's for the week, if the entry started before them.
//
// The money fields are in the clients' currency at their current hourly
// rates, and count finished entries only too. Each is summed unrounded and
// rounded to cents once, like the TUI's totals, so it can differ by a cent
// from adding up each entry's rounded "earned". EarnedToday and EarnedWeek
// are clipped like the seconds. Unbilled is every finished entry not yet
// invoiced, and Outstanding every one invoiced but not paid, whenever they
// were tracked. (The TUI's Reports card "Outstanding" is everything not yet
// paid: Unbilled plus Outstanding here.)
type Summary struct {
	TodaySeconds int64   `json:"todaySeconds"`
	WeekSeconds  int64   `json:"weekSeconds"`
	EarnedToday  float64 `json:"earnedToday"`
	EarnedWeek   float64 `json:"earnedWeek"`
	Unbilled     float64 `json:"unbilled"`
	Outstanding  float64 `json:"outstanding"`
}

// StartOfDay is local midnight on now's date.
func StartOfDay(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location())
}

// StartOfWeek is local midnight on the Monday of now's week.
func StartOfWeek(now time.Time) time.Time {
	weekday := int(now.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	return StartOfDay(now).AddDate(0, 0, -(weekday - 1))
}

// Summarize totals entries into today/this-week buckets as of now. An
// entry that crosses a boundary (say, one left running past midnight)
// counts only the part inside each period, not its whole duration.
//
// week holds the entries overlapping this week; all holds every finished
// entry, for Unbilled and Outstanding. Running entries are skipped in both.
func Summarize(week, all []*model.Entry, now time.Time) Summary {
	dayStart, weekStart := StartOfDay(now), StartOfWeek(now)
	var s Summary
	var earnedToday, earnedWeek, unbilled, outstanding float64
	for _, e := range week {
		if e.EndTime == nil {
			continue
		}
		today := overlapSeconds(e.StartTime, *e.EndTime, dayStart, now)
		thisWeek := overlapSeconds(e.StartTime, *e.EndTime, weekStart, now)
		s.TodaySeconds += today
		s.WeekSeconds += thisWeek
		rate := HourlyRate(e)
		earnedToday += float64(today) / 3600 * rate
		earnedWeek += float64(thisWeek) / 3600 * rate
	}
	for _, e := range all {
		if e.EndTime == nil {
			continue
		}
		switch {
		case e.Paid:
			// Paid, including an entry an older version stored as paid
			// but not invoiced: neither unbilled nor outstanding.
		case !e.Invoiced:
			unbilled += e.Earnings(HourlyRate(e))
		default: // invoiced, not paid
			outstanding += e.Earnings(HourlyRate(e))
		}
	}
	s.EarnedToday, s.EarnedWeek = Cents(earnedToday), Cents(earnedWeek)
	s.Unbilled, s.Outstanding = Cents(unbilled), Cents(outstanding)
	return s
}

// HourlyRate is e's client's hourly rate, or 0 if the entry wasn't loaded
// with its project and client, or its stored rate is unusable (see
// model.UsableRate).
func HourlyRate(e *model.Entry) float64 {
	if e.Project == nil || e.Project.Client == nil {
		return 0
	}
	return model.UsableRate(e.Project.Client.HourlyRate)
}

// Cents rounds an amount of money to two decimal places.
func Cents(x float64) float64 {
	return math.Round(x*100) / 100
}

func overlapSeconds(start, end, from, to time.Time) int64 {
	if start.Before(from) {
		start = from
	}
	if end.After(to) {
		end = to
	}
	if !end.After(start) {
		return 0
	}
	return int64(end.Sub(start) / time.Second)
}

// StartOfMonth is local midnight on the first of now's month.
func StartOfMonth(now time.Time) time.Time {
	y, m, _ := now.Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, now.Location())
}

// Totals is one project's (or, added up, one client's) money and time for
// the "clients" and "projects" listings. Its amounts are unrounded, so
// several can be added before rounding to cents once with Cents.
type Totals struct {
	MonthSeconds int64   // finished time this month, clipped like Summary's
	MonthEarned  float64 // MonthSeconds at the client's current rate
	Unbilled     float64 // every finished entry not yet invoiced, any date
}

// Add adds o's totals to t's.
func (t *Totals) Add(o Totals) {
	t.MonthSeconds += o.MonthSeconds
	t.MonthEarned += o.MonthEarned
	t.Unbilled += o.Unbilled
}

// TotalsByProject totals entries per project ID as of now. month holds the
// entries overlapping this month, all every finished entry; running
// entries are skipped in both, as in Summarize, and unbilled means the
// same as Summary.Unbilled.
func TotalsByProject(month, all []*model.Entry, now time.Time) map[int64]*Totals {
	out := map[int64]*Totals{}
	get := func(id int64) *Totals {
		if out[id] == nil {
			out[id] = &Totals{}
		}
		return out[id]
	}
	monthStart := StartOfMonth(now)
	for _, e := range month {
		if e.EndTime == nil {
			continue
		}
		s := overlapSeconds(e.StartTime, *e.EndTime, monthStart, now)
		t := get(e.ProjectID)
		t.MonthSeconds += s
		t.MonthEarned += float64(s) / 3600 * HourlyRate(e)
	}
	for _, e := range all {
		if e.EndTime == nil || e.Invoiced || e.Paid {
			continue
		}
		get(e.ProjectID).Unbilled += e.Earnings(HourlyRate(e))
	}
	return out
}
