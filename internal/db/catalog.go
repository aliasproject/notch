package db

import (
	"database/sql"
	"errors"
	"strings"
)

// Errors from creating, renaming and deleting clients and projects.
var (
	// ErrNotFound: no client or project has that ID.
	ErrNotFound = errors.New("not found")
	// ErrClientNameTaken: client names are unique.
	ErrClientNameTaken = errors.New("a client with that name already exists")
	// ErrProjectNameTaken: project names are unique within a client.
	ErrProjectNameTaken = errors.New("that client already has a project with that name")
	// ErrHasEntries: the delete would take tracked entries with it, and
	// the caller didn't allow that.
	ErrHasEntries = errors.New("deleting it would also delete its tracked entries")
	// ErrRunningStartedLater: a timer can't start before the one running,
	// which stops when the new one starts.
	ErrRunningStartedLater = errors.New("the running timer started after that time; stop it or pick a later start")
)

// isUniqueViolation reports whether err is SQLite refusing a duplicate
// value in a UNIQUE column or index.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// nameTaken turns a UNIQUE violation into taken, leaving other errors as
// they are.
func nameTaken(err, taken error) error {
	if isUniqueViolation(err) {
		return taken
	}
	return err
}

// DeleteImpact is what deleting a client or project takes with it: SQLite
// cascades a client's delete to its projects, and a project's to its
// entries, the running one included.
type DeleteImpact struct {
	Projects int64 // a client's projects; 0 for a project
	Entries  int64
	Running  bool // one of Entries is the running timer
}

// DeleteClientChecked deletes a client, its projects and their entries.
// With withEntries false it refuses, with ErrHasEntries, if any entries
// would go. The check and the delete share one transaction, so a timer
// started in between can't be deleted unasked. The impact is returned
// either way, so a refusal can say how many entries are at stake.
func (d *DB) DeleteClientChecked(id int64, withEntries bool) (DeleteImpact, error) {
	return d.deleteChecked(withEntries,
		`SELECT COUNT(*) FROM clients WHERE id=?`,
		`SELECT (SELECT COUNT(*) FROM projects WHERE client_id=?),
		        COUNT(e.id), COALESCE(SUM(e.end_time IS NULL), 0)
		 FROM entries e JOIN projects p ON p.id = e.project_id
		 WHERE p.client_id=?`,
		`DELETE FROM clients WHERE id=?`, id, id, id)
}

// DeleteProjectChecked deletes a project and its entries, refusing like
// DeleteClientChecked when entries would go and withEntries is false.
func (d *DB) DeleteProjectChecked(id int64, withEntries bool) (DeleteImpact, error) {
	return d.deleteChecked(withEntries,
		`SELECT COUNT(*) FROM projects WHERE id=?`,
		`SELECT 0, COUNT(*), COALESCE(SUM(end_time IS NULL), 0)
		 FROM entries WHERE project_id=?`,
		`DELETE FROM projects WHERE id=?`, id, id)
}

// deleteChecked runs the shared steps of the two checked deletes. impactQ
// takes impactArgs and returns projects, entries and running.
func (d *DB) deleteChecked(withEntries bool, existsQ, impactQ, deleteQ string, id int64, impactArgs ...any) (DeleteImpact, error) {
	var impact DeleteImpact
	tx, err := d.sql.Begin()
	if err != nil {
		return impact, err
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRow(existsQ, id).Scan(&n); err != nil {
		return impact, err
	}
	if n == 0 {
		return impact, ErrNotFound
	}
	var running int64
	if err := tx.QueryRow(impactQ, impactArgs...).Scan(&impact.Projects, &impact.Entries, &running); err != nil {
		return impact, err
	}
	impact.Running = running > 0
	if impact.Entries > 0 && !withEntries {
		return impact, ErrHasEntries
	}
	if _, err := tx.Exec(deleteQ, id); err != nil {
		return impact, err
	}
	return impact, tx.Commit()
}

// updated returns err, or ErrNotFound if the UPDATE behind res matched no
// row: someone deleted it since it was read. (SQLite counts a matched row
// as changed even when its values stay the same.)
func updated(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// errNoRows maps sql.ErrNoRows to ErrNotFound.
func errNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
