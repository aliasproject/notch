package model

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/clock"
)

type Client struct {
	ID         int64
	Name       string
	HourlyRate float64
	CreatedAt  time.Time
}

type Project struct {
	ID        int64
	ClientID  int64
	Client    *Client
	Name      string
	CreatedAt time.Time
}

type Entry struct {
	ID        int64
	ProjectID int64
	Project   *Project
	Task      string
	StartTime time.Time
	EndTime   *time.Time
	Invoiced  bool
	Paid      bool
	Notes     string
	CreatedAt time.Time
}

func (e *Entry) Duration() time.Duration {
	if e.EndTime != nil {
		return e.EndTime.Sub(e.StartTime)
	}
	// Never negative, even if the clock is (or is fixed) before the start.
	return max(clock.Since(e.StartTime), 0)
}

func (e *Entry) IsRunning() bool {
	return e.EndTime == nil
}

// MaxRate is the highest hourly rate notch accepts. Far above any real
// rate, it keeps earnings finite: a rate near the float64 limit would turn
// an hour's earnings into +Inf, which JSON can't encode.
const MaxRate = 1_000_000

// ErrBadRate: an hourly rate must be a plain number from 0 to MaxRate.
var ErrBadRate = errors.New("hourly rate must be a number from 0 to 1000000, like 85 or 92.50")

// ParseRate reads an hourly rate typed by a person: a number from 0 to
// MaxRate, with surrounding spaces ignored. It rejects what
// strconv.ParseFloat would otherwise let through, NaN, infinity and huge
// values, which would poison every total that uses the rate.
func ParseRate(s string) (float64, error) {
	r, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(r) || r < 0 || r > MaxRate {
		return 0, ErrBadRate
	}
	return r + 0, nil // + 0 turns -0 into 0
}

// UsableRate is r, or 0 if r is a rate ParseRate would refuse. A rate
// saved before ParseRate existed (the TUI once took NaN, infinity or 1e308)
// would otherwise make earnings non-finite, which JSON can't encode.
func UsableRate(r float64) float64 {
	if math.IsNaN(r) || r < 0 || r > MaxRate {
		return 0
	}
	return r
}

// Billing errors: the TUI's rules for invoiced and paid.
var (
	// ErrPaidNotInvoiced: an entry is paid only once it's invoiced.
	ErrPaidNotInvoiced = errors.New("an entry must be invoiced before it can be paid")
	// ErrRunningBilled: a running timer can't be invoiced or paid yet.
	ErrRunningBilled = errors.New("stop the timer before marking it invoiced or paid")
)

// ApplyBilling sets e's invoiced and/or paid state (nil leaves a field as
// it is) by the TUI's rules, or returns an error and leaves e unchanged:
// un-invoicing also clears paid, paid needs invoiced, and a running
// entry's invoiced state can't change, nor can it become paid.
func ApplyBilling(e *Entry, invoiced, paid *bool) error {
	inv, pd := e.Invoiced, e.Paid
	if invoiced != nil {
		inv = *invoiced
		if !inv {
			pd = false
		}
	}
	if paid != nil {
		pd = *paid
	}
	if pd && !inv {
		return ErrPaidNotInvoiced
	}
	// Like the TUI, which won't toggle invoiced on a running timer either way.
	if e.IsRunning() && (inv != e.Invoiced || (pd && !e.Paid)) {
		return ErrRunningBilled
	}
	e.Invoiced, e.Paid = inv, pd
	return nil
}

func (e *Entry) Earnings(hourlyRate float64) float64 {
	return e.Duration().Hours() * hourlyRate
}

func FormatDuration(d time.Duration) string {
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%d:%02d:%02d", h, m, s)
}

type ReportRow struct {
	ClientName  string
	ProjectName string
	ClientID    int64
	ProjectID   int64
	HourlyRate  float64
	TotalHours  float64
	Earnings    float64
	EntryCount  int
	Invoiced    int
	Paid        int
	Entries     []*Entry // populated after load
}

// RecentTask is one distinct (project, task) pairing that's been tracked
// before, with its accumulated time across every finished entry -- for
// pickers that want to resume a specific named task rather than just start
// a bare project (see db.ListRecentTasks).
type RecentTask struct {
	ProjectID    int64
	ProjectName  string
	ClientName   string
	Task         string
	TotalSeconds int64
	LastUsed     time.Time
	// Billing status across the task's finished entries, so a picker can
	// show "2/3 invoiced" without listing every entry. Paid implies
	// invoiced, so PaidCount <= InvoicedCount <= EntryCount.
	EntryCount    int
	InvoicedCount int
	PaidCount     int
}

// ParseEditTime parses a time given on the command line: RFC3339 (what
// scripts and the bar-widget plugin send) or the TUI's own local
// "YYYY-MM-DD HH:MM" form.
func ParseEditTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q is not RFC3339 or YYYY-MM-DD HH:MM", s)
}
