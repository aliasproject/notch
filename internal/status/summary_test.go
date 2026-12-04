package status

import (
	"testing"
	"time"

	"github.com/aliasproject/notch/internal/model"
)

func mkFinished(start, end time.Time) *model.Entry {
	return &model.Entry{StartTime: start, EndTime: &end}
}

func TestStartOfWeek_MondayStart(t *testing.T) {
	loc := time.FixedZone("test", -4*3600)
	cases := []struct {
		now  time.Time
		want time.Time
	}{
		{time.Date(2026, 9, 24, 15, 0, 0, 0, loc), time.Date(2026, 9, 21, 0, 0, 0, 0, loc)}, // Thursday
		{time.Date(2026, 9, 21, 0, 0, 1, 0, loc), time.Date(2026, 9, 21, 0, 0, 0, 0, loc)},  // Monday
		{time.Date(2026, 9, 27, 23, 0, 0, 0, loc), time.Date(2026, 9, 21, 0, 0, 0, 0, loc)}, // Sunday
	}
	for _, c := range cases {
		if got := StartOfWeek(c.now); !got.Equal(c.want) {
			t.Errorf("StartOfWeek(%v) = %v, want %v", c.now, got, c.want)
		}
	}
}

func TestSummarize(t *testing.T) {
	loc := time.FixedZone("test", -4*3600)
	now := time.Date(2026, 9, 24, 15, 0, 0, 0, loc) // Thursday
	entries := []*model.Entry{
		// Today, fully inside: 1h.
		mkFinished(time.Date(2026, 9, 24, 9, 0, 0, 0, loc), time.Date(2026, 9, 24, 10, 0, 0, 0, loc)),
		// Crosses midnight into today: 30m today, 1h this week.
		mkFinished(time.Date(2026, 9, 23, 23, 30, 0, 0, loc), time.Date(2026, 9, 24, 0, 30, 0, 0, loc)),
		// Earlier this week: 2h.
		mkFinished(time.Date(2026, 9, 21, 9, 0, 0, 0, loc), time.Date(2026, 9, 21, 11, 0, 0, 0, loc)),
		// Last week: none.
		mkFinished(time.Date(2026, 9, 19, 9, 0, 0, 0, loc), time.Date(2026, 9, 19, 11, 0, 0, 0, loc)),
		// Running: excluded, the consumer adds its live elapsed itself.
		{StartTime: time.Date(2026, 9, 24, 14, 0, 0, 0, loc)},
	}

	got := Summarize(entries, entries, now)
	if want := int64(90 * 60); got.TodaySeconds != want {
		t.Errorf("TodaySeconds = %d, want %d", got.TodaySeconds, want)
	}
	if want := int64(4 * 3600); got.WeekSeconds != want {
		t.Errorf("WeekSeconds = %d, want %d", got.WeekSeconds, want)
	}
}

func TestSummarize_Empty(t *testing.T) {
	if got := Summarize(nil, nil, time.Now()); got != (Summary{}) {
		t.Errorf("Summarize(nil, nil) = %+v, want zero", got)
	}
}

func TestSummarize_Money(t *testing.T) {
	loc := time.FixedZone("test", -4*3600)
	now := time.Date(2026, 9, 24, 15, 0, 0, 0, loc) // Thursday
	acme := &model.Project{Client: &model.Client{HourlyRate: 85}}
	globex := &model.Project{Client: &model.Client{HourlyRate: 120}}
	at := func(day, hour, min int) time.Time { return time.Date(2026, 9, day, hour, min, 0, 0, loc) }
	entry := func(p *model.Project, start, end time.Time, invoiced, paid bool) *model.Entry {
		return &model.Entry{Project: p, StartTime: start, EndTime: &end, Invoiced: invoiced, Paid: paid}
	}
	week := []*model.Entry{
		entry(acme, at(24, 9, 0), at(24, 10, 0), false, false),    // today 1h at 85: unbilled
		entry(globex, at(23, 23, 30), at(24, 0, 30), true, false), // 30m today, 1h this week at 120: outstanding
		entry(acme, at(21, 9, 0), at(21, 11, 0), true, true),      // this week 2h at 85: paid
		{Project: acme, StartTime: at(24, 14, 0)},                 // running: excluded
	}
	all := append([]*model.Entry{
		entry(globex, at(1, 9, 0), at(1, 9, 20), false, false),           // earlier month, 20m at 120: unbilled
		entry(&model.Project{}, at(2, 9, 0), at(2, 10, 0), false, false), // no client loaded: 0
		entry(acme, at(3, 9, 0), at(3, 11, 0), false, true),              // legacy paid, not invoiced: neither total
	}, week...)

	got := Summarize(week, all, now)
	want := Summary{
		TodaySeconds: 90 * 60, WeekSeconds: 4 * 3600,
		EarnedToday: 85 + 60,         // 1h at 85, 30m at 120
		EarnedWeek:  85 + 120 + 2*85, // 375
		Unbilled:    85 + 40,         // today's acme hour, the old 20m at 120
		Outstanding: 120,             // the globex hour
	}
	if got != want {
		t.Errorf("Summarize = %+v\nwant        %+v", got, want)
	}
}

func TestCents(t *testing.T) {
	for in, want := range map[float64]float64{0: 0, 1.005: 1, 28.333333: 28.33, 14.166666: 14.17} {
		if got := Cents(in); got != want {
			t.Errorf("Cents(%v) = %v, want %v", in, got, want)
		}
	}
}
