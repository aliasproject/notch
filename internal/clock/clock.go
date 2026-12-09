// Package clock is the one place notch reads the current time, so a test
// run can fix it (ALI-2993). Everything else calls clock.Now instead of
// time.Now; clock_test.go fails if a time.Now, time.Since or time.Until
// appears anywhere else outside tests.
//
// ALIAS_FAKE_NOW (RFC 3339, the name every Alias app shares) fixes the
// time, but only when NOTCH_TEST_CLI=1 and NOTCH_DB are both set: a
// scratch database in a test run. Without them it's ignored, with a
// warning, so it can never change real tracking. The fixed time doesn't
// move: to stop a timer later, run the next command with a later
// ALIAS_FAKE_NOW.
package clock

import (
	"fmt"
	"os"
	"time"
)

// Env is the variable that fixes the time.
const Env = "ALIAS_FAKE_NOW"

// fixed is the time Init read from Env; nil means the real time.
var fixed *time.Time

// Now is the current time: the fixed one if Init set it, else time.Now.
func Now() time.Time {
	if fixed != nil {
		return *fixed
	}
	return time.Now()
}

// Since is Now().Sub(t).
func Since(t time.Time) time.Duration { return Now().Sub(t) }

// Fixed reports whether the time is fixed.
func Fixed() bool { return fixed != nil }

// Init reads Env once at startup. It returns an error for a value that
// isn't RFC 3339, and a warning (for stderr) when Env is set without
// the test-run variables, in which case the real time is used.
func Init() (warning string, err error) {
	fixed = nil
	v := os.Getenv(Env)
	if v == "" {
		return "", nil
	}
	if os.Getenv("NOTCH_TEST_CLI") != "1" || os.Getenv("NOTCH_DB") == "" {
		return fmt.Sprintf("%s is ignored: it only works with NOTCH_TEST_CLI=1 and NOTCH_DB set to a scratch database", Env), nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return "", fmt.Errorf("%s=%q: want RFC 3339, like 2026-06-17T14:30:00-07:00", Env, v)
	}
	// In the local zone, like time.Now: day and week boundaries are
	// local, whatever zone the value was written in.
	t = t.In(time.Local)
	fixed = &t
	return "", nil
}
