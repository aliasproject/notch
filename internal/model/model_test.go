package model

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		name string
		d    time.Duration
		want string
	}{
		{"zero", 0, "0:00:00"},
		{"seconds", 45 * time.Second, "0:00:45"},
		{"minutes", 5*time.Minute + 30*time.Second, "0:05:30"},
		{"exact hour", time.Hour, "1:00:00"},
		{"hour boundary minus a second", time.Hour - time.Second, "0:59:59"},
		{"many hours", 123*time.Hour + 4*time.Minute + 5*time.Second, "123:04:05"},
		{"rounds sub-second up", 59*time.Second + 600*time.Millisecond, "0:01:00"},
		{"rounds sub-second down", 59*time.Second + 400*time.Millisecond, "0:00:59"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FormatDuration(c.d); got != c.want {
				t.Errorf("FormatDuration(%v) = %q, want %q", c.d, got, c.want)
			}
		})
	}
}

func TestEntryDuration_Finished(t *testing.T) {
	start := time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)
	end := start.Add(90 * time.Minute)
	e := &Entry{StartTime: start, EndTime: &end}

	if got, want := e.Duration(), 90*time.Minute; got != want {
		t.Errorf("Duration() = %v, want %v", got, want)
	}
}

func TestEntryDuration_Running(t *testing.T) {
	e := &Entry{StartTime: time.Now().Add(-2 * time.Second)}

	got := e.Duration()
	if got < 2*time.Second || got > 5*time.Second {
		t.Errorf("Duration() = %v, want roughly 2s (running entry measured against time.Now)", got)
	}
}

func TestEntryIsRunning(t *testing.T) {
	start := time.Now()
	running := &Entry{StartTime: start}
	if !running.IsRunning() {
		t.Error("IsRunning() = false for entry with nil EndTime, want true")
	}

	end := start.Add(time.Hour)
	finished := &Entry{StartTime: start, EndTime: &end}
	if finished.IsRunning() {
		t.Error("IsRunning() = true for entry with set EndTime, want false")
	}
}

func TestEntryEarnings(t *testing.T) {
	start := time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	e := &Entry{StartTime: start, EndTime: &end}

	if got, want := e.Earnings(50), 100.0; got != want {
		t.Errorf("Earnings(50) = %v, want %v", got, want)
	}
	if got, want := e.Earnings(0), 0.0; got != want {
		t.Errorf("Earnings(0) = %v, want %v", got, want)
	}
}

func TestParseEditTime(t *testing.T) {
	got, err := ParseEditTime("2026-09-24T16:05:00Z")
	if err != nil || !got.Equal(time.Date(2026, 9, 24, 16, 5, 0, 0, time.UTC)) {
		t.Errorf("RFC3339: got %v, %v", got, err)
	}
	got, err = ParseEditTime(" 2026-09-24 09:05 ")
	if err != nil || !got.Equal(time.Date(2026, 9, 24, 9, 5, 0, 0, time.Local)) {
		t.Errorf("local form: got %v, %v", got, err)
	}
	for _, bad := range []string{"", "9:05", "2026-09-24", "tomorrow"} {
		if _, err := ParseEditTime(bad); err == nil {
			t.Errorf("ParseEditTime(%q) should fail", bad)
		}
	}
}

func TestApplyBilling(t *testing.T) {
	yes, no := true, false
	ended := time.Now()
	type state struct{ inv, paid bool }
	cases := []struct {
		name      string
		running   bool
		from      state
		inv, paid *bool
		want      state
		wantErr   error
	}{
		{"invoice", false, state{}, &yes, nil, state{true, false}, nil},
		{"invoice and pay at once", false, state{}, &yes, &yes, state{true, true}, nil},
		{"pay an invoiced entry", false, state{true, false}, nil, &yes, state{true, true}, nil},
		{"pay before invoicing", false, state{}, nil, &yes, state{}, ErrPaidNotInvoiced},
		{"un-invoice and pay", false, state{true, true}, &no, &yes, state{true, true}, ErrPaidNotInvoiced},
		{"un-invoice clears paid", false, state{true, true}, &no, nil, state{}, nil},
		{"clear paid", false, state{true, true}, nil, &no, state{true, false}, nil},
		{"nothing given", false, state{true, true}, nil, nil, state{true, true}, nil},
		{"invoice a running entry", true, state{}, &yes, nil, state{}, ErrRunningBilled},
		{"un-invoice a running entry", true, state{true, false}, &no, nil, state{true, false}, ErrRunningBilled},
		{"re-invoice an invoiced running entry", true, state{true, false}, &yes, nil, state{true, false}, nil},
	}
	for _, c := range cases {
		e := &Entry{Invoiced: c.from.inv, Paid: c.from.paid}
		if !c.running {
			e.EndTime = &ended
		}
		err := ApplyBilling(e, c.inv, c.paid)
		if err != c.wantErr {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.wantErr)
		}
		if got := (state{e.Invoiced, e.Paid}); got != c.want {
			t.Errorf("%s: state = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestUsableRate(t *testing.T) {
	for _, tc := range []struct{ in, want float64 }{
		{85, 85}, {0, 0}, {MaxRate, MaxRate},
		{math.NaN(), 0}, {math.Inf(1), 0}, {math.Inf(-1), 0}, {1e308, 0}, {-5, 0},
	} {
		if got := UsableRate(tc.in); got != tc.want {
			t.Errorf("UsableRate(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseRate(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
		ok   bool
	}{
		{"85", 85, true},
		{" 92.50 ", 92.5, true},
		{"0", 0, true},
		{"", 0, false},
		{"-1", 0, false},
		{"$85", 0, false},
		{"85/hr", 0, false},
		{"NaN", 0, false},
		{"Inf", 0, false},
		{"+Inf", 0, false},
		{"1e400", 0, false}, // out of range: ParseFloat returns +Inf and an error
		{"1e308", 0, false}, // finite, but an hour of it overflows
		{"1000000", 1000000, true},
		{"1000000.01", 0, false},
		{"-0", 0, true},
	} {
		got, err := ParseRate(tc.in)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("ParseRate(%q) = %v, %v; want %v, ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
		if tc.ok && math.Signbit(got) {
			t.Errorf("ParseRate(%q) = -0, want 0", tc.in)
		}
		if err != nil && !errors.Is(err, ErrBadRate) {
			t.Errorf("ParseRate(%q) error = %v, want ErrBadRate", tc.in, err)
		}
	}
}
