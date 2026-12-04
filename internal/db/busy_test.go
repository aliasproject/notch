package db

import (
	"path/filepath"
	"testing"
	"time"
)

func openPair(t *testing.T) (*DB, *DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notch.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func TestOpen_SetsPragmas(t *testing.T) {
	a, _ := openPair(t)
	var busy, fk int
	var mode string
	if err := a.sql.QueryRow(`PRAGMA busy_timeout`).Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if err := a.sql.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if err := a.sql.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if busy != int(BusyTimeout.Milliseconds()) || fk != 1 || mode != "wal" {
		t.Errorf("busy_timeout %d, foreign_keys %d, journal_mode %q; want %d, 1, wal", busy, fk, mode, BusyTimeout.Milliseconds())
	}
}

func TestOpen_RejectsQuestionMarkPath(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "a?b.db")); err == nil {
		t.Error("Open with a ? in the path: want an error")
	}
}

// holdWriteLock starts a write transaction on a and commits it after d.
func holdWriteLock(t *testing.T, a *DB, d time.Duration) <-chan error {
	t.Helper()
	tx, err := a.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO clients (name, hourly_rate) VALUES ('Holder', 0)`); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(d)
		done <- tx.Commit()
	}()
	return done
}

// A plain write waits for another process's write to commit instead of
// failing with "database is locked".
func TestWrite_WaitsForAnotherWriter(t *testing.T) {
	a, b := openPair(t)
	done := holdWriteLock(t, a, 300*time.Millisecond)
	start := time.Now()
	if _, err := b.CreateClient("Waiter", 0); err != nil {
		t.Fatalf("CreateClient while another connection writes: %v", err)
	}
	if waited := time.Since(start); waited < 200*time.Millisecond {
		t.Errorf("CreateClient returned after %v; it should have waited for the other write", waited)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A read-then-write transaction waits too: with a deferred BEGIN, its
// write would fail at once once the other writer had committed.
func TestTransaction_WaitsForAnotherWriter(t *testing.T) {
	a, b := openPair(t)
	c, err := b.CreateClient("Acme", 0)
	if err != nil {
		t.Fatal(err)
	}
	done := holdWriteLock(t, a, 300*time.Millisecond)
	if _, err := b.DeleteClientChecked(c.ID, true); err != nil {
		t.Fatalf("DeleteClientChecked while another connection writes: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
