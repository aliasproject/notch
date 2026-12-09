package db

import (
	"errors"
	"fmt"
	"time"
)

// ErrNotEmpty is SeedSample's refusal: the database already has data.
var ErrNotEmpty = errors.New("the database already has clients or entries; seed only an empty one")

// SeedSample fills an empty database with the design board's sample week,
// as of now: a running timer on Harbor & Pine, two more entries today,
// and earlier ones this week. Days before today are placed at fixed
// clock times; today's finished entries sit just before the running
// timer. The render tests draw it, and "notch seed --sample" writes it
// for demos and agent test runs. It refuses a database that has any
// client or entry (ErrNotEmpty).
func (d *DB) SeedSample(now time.Time) error {
	var n int
	if err := d.sql.QueryRow(`SELECT (SELECT COUNT(*) FROM clients) + (SELECT COUNT(*) FROM entries)`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrNotEmpty
	}

	var err error
	client := func(name string, rate float64) int64 {
		if err != nil {
			return 0
		}
		c, e := d.CreateClient(name, rate)
		if e != nil {
			err = fmt.Errorf("client %s: %w", name, e)
			return 0
		}
		return c.ID
	}
	project := func(clientID int64, name string) int64 {
		if err != nil {
			return 0
		}
		p, e := d.CreateProject(clientID, name)
		if e != nil {
			err = fmt.Errorf("project %s: %w", name, e)
			return 0
		}
		return p.ID
	}
	harbor, field, internal := client("Harbor & Pine", 120), client("Fieldnote Studio", 95), client("Internal", 0)
	web, booking := project(harbor, "Website rebuild"), project(harbor, "Booking app")
	brand, notch := project(field, "Brand refresh"), project(internal, "notch")

	add := func(pid int64, task, notes string, start time.Time, length time.Duration, invoiced, paid bool) {
		if err != nil {
			return
		}
		end := start.Add(length)
		e, e2 := d.AddEntry(pid, task, notes, start, &end)
		if e2 != nil {
			err = fmt.Errorf("entry %s: %w", task, e2)
			return
		}
		if invoiced || paid {
			e.Invoiced, e.Paid = invoiced, paid
			if e2 := d.UpdateEntry(e); e2 != nil {
				err = fmt.Errorf("entry %s: %w", task, e2)
			}
		}
	}
	day := func(back int, h, m int) time.Time {
		y, mo, dd := now.AddDate(0, 0, -back).Date()
		return time.Date(y, mo, dd, h, m, 0, 0, now.Location())
	}
	running := now.Add(-(1*time.Hour + 23*time.Minute + 46*time.Second))
	add(web, "Homepage hero and nav", "", running.Add(-4*time.Hour), 105*time.Minute, false, false)
	add(brand, "Logo explorations", "Three directions, one to keep.", running.Add(-2*time.Hour), 90*time.Minute, false, false)
	add(booking, "Calendar sync bug", "", day(1, 13, 0), 200*time.Minute, true, false)
	add(web, "Homepage hero and nav", "", day(1, 9, 0), 105*time.Minute, true, false)
	add(notch, "Bar widget panel", "", day(3, 10, 0), 130*time.Minute, false, false)
	add(brand, "Moodboard review call", "", day(4, 15, 0), time.Hour, true, true)
	if err != nil {
		return err
	}
	if _, err := d.AddEntry(web, "Pricing page layout", "", running, nil); err != nil {
		return fmt.Errorf("running entry: %w", err)
	}
	return nil
}
