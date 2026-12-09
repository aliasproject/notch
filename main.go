package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/aliasproject/notch/internal/clock"
	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/quickadd"
	"github.com/aliasproject/notch/internal/report"
	"github.com/aliasproject/notch/internal/status"
	"github.com/aliasproject/notch/internal/ui"
	"github.com/aliasproject/notch/internal/update"
	tea "github.com/charmbracelet/bubbletea"
)

// Build metadata, stamped by goreleaser via -ldflags "-X main.version=..."
// (see .goreleaser.yaml). A plain "go build" leaves them at these defaults;
// currentVersion falls back to Go's module build info in that case so a
// "go install github.com/aliasproject/notch@v0.7.1" still reports v0.7.1,
// while a build of a local checkout reports "dev".
var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	if warning, err := clock.Init(); err != nil {
		exitf("error: %v", err)
	} else if warning != "" {
		fmt.Fprintln(os.Stderr, "warning: "+warning)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "seed":
			runSeed(os.Args[2:])
			return
		case "render":
			runRender(os.Args[2:])
			return
		case "-v", "--version":
			fmt.Println(versionString())
			return
		case "version":
			runVersion(os.Args[2:])
			return
		case "upgrade", "update":
			runUpgrade(os.Args[2:])
			return
		case "status":
			runStatus(os.Args[2:])
			return
		case "summary":
			runSummary(os.Args[2:])
			return
		case "projects":
			runProjects(os.Args[2:])
			return
		case "clients":
			runClients(os.Args[2:])
			return
		case "tasks":
			runTasks(os.Args[2:])
			return
		case "start":
			runStart(os.Args[2:])
			return
		case "stop":
			runStop(os.Args[2:])
			return
		case "edit":
			runEdit(os.Args[2:])
			return
		case "report":
			runReport(os.Args[2:])
			return
		case "entries":
			runEntries(os.Args[2:])
			return
		case "delete":
			runDelete(os.Args[2:])
			return
		case "watch":
			runWatch(os.Args[2:])
			return
		}
	}

	dbPath, err := resolveDBPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error resolving DB path: %v\n", err)
		os.Exit(1)
	}

	database, err := db.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error opening database: %v\n", err)
		os.Exit(1)
	}
	defer database.Close()

	app, err := ui.New(database)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error initializing UI: %v\n", err)
		os.Exit(1)
	}

	p := tea.NewProgram(
		app,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "error running program: %v\n", err)
		os.Exit(1)
	}
}

// runStatus prints the currently-running timer (or idle) to stdout and
// exits, for use by external status bars / shell status lines — see
// internal/status for the output formats and README.md for usage examples.
func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output as JSON (waybar-compatible)")
	fs.Parse(args)

	database := openDBOrExit()
	defer database.Close()

	entry, err := database.GetRunningEntry()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error reading running entry: %v\n", err)
		os.Exit(1)
	}

	if *jsonOut {
		fmt.Println(status.FormatJSON(entry))
	} else {
		fmt.Println(status.FormatText(entry))
	}
}

// runSummary prints how much time was tracked today and this week, for
// status bars that show a running daily total next to the live timer.
// Only finished entries are counted -- see status.Summary.
func runSummary(args []string) {
	fs := flag.NewFlagSet("summary", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output as JSON")
	fs.Parse(args)

	database := openDBOrExit()
	defer database.Close()

	// Everything overlapping this week, including an entry started last
	// week and stopped in this one; Summarize clips each to the period.
	now := clock.Now()
	entries, err := database.ListFinishedEntriesOverlapping(status.StartOfWeek(now), now)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error listing entries: %v\n", err)
		os.Exit(1)
	}

	// Every finished entry, for the unbilled and outstanding totals.
	all, err := database.ListEntries(0, "", "", false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error listing entries: %v\n", err)
		os.Exit(1)
	}

	s := status.Summarize(entries, all, now)
	if *jsonOut {
		printJSON(s)
		return
	}
	fmt.Printf("today\t%s\nweek\t%s\n", formatSeconds(s.TodaySeconds), formatSeconds(s.WeekSeconds))
}

func formatSeconds(s int64) string {
	return fmt.Sprintf("%d:%02d:%02d", s/3600, (s%3600)/60, s%60)
}

// taskOutput is the JSON shape for the "tasks" subcommand -- unlike
// "projects" (every project, no history needed), this lists specific
// previously-used tasks so a picker can resume "Meeting on Website"
// instead of just starting a bare project with no task text.
type taskOutput struct {
	ProjectID     int64  `json:"projectId"`
	ProjectName   string `json:"projectName"`
	ClientName    string `json:"clientName"`
	Task          string `json:"task"`
	TotalSeconds  int64  `json:"totalSeconds"`
	EntryCount    int    `json:"entryCount"`
	InvoicedCount int    `json:"invoicedCount"`
	PaidCount     int    `json:"paidCount"`
}

// runTasks lists the most recently-used distinct (project, task) pairings,
// for external pickers driving "start --project <id> --task <task>".
func runTasks(args []string) {
	fs := flag.NewFlagSet("tasks", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output as JSON")
	limit := fs.Int("limit", 10, "max recent tasks to list")
	fs.Parse(args)

	database := openDBOrExit()
	defer database.Close()

	tasks, err := database.ListRecentTasks(*limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error listing recent tasks: %v\n", err)
		os.Exit(1)
	}

	if *jsonOut {
		out := make([]taskOutput, len(tasks))
		for i, t := range tasks {
			out[i] = taskOutput{
				ProjectID: t.ProjectID, ProjectName: t.ProjectName,
				ClientName: t.ClientName, Task: t.Task, TotalSeconds: t.TotalSeconds,
				EntryCount: t.EntryCount, InvoicedCount: t.InvoicedCount, PaidCount: t.PaidCount,
			}
		}
		b, err := json.Marshal(out)
		if err != nil {
			panic(err) // taskOutput is a flat struct of strings/ints -- cannot fail
		}
		fmt.Println(string(b))
		return
	}

	for _, t := range tasks {
		fmt.Printf("%s\t%s › %s\t%s\n", t.Task, t.ProjectName, t.ClientName, formatSeconds(t.TotalSeconds))
	}
}

// entryOutput is the JSON shape for the "entries" subcommand (and "edit
// -json"): one entry with its task, project, client and money, for the
// bar-widget plugin's Timers tab and its expandable task rows. EndTime is
// omitted for the running entry; DurationSeconds and Earned are its
// elapsed time and earnings so far. Earned is DurationSeconds at the
// client's current HourlyRate, rounded to cents, like the TUI's totals.
type entryOutput struct {
	ID              int64   `json:"id"`
	ProjectID       int64   `json:"projectId"`
	ProjectName     string  `json:"projectName"`
	ClientID        int64   `json:"clientId"`
	ClientName      string  `json:"clientName"`
	Task            string  `json:"task"`
	StartTime       string  `json:"startTime"`
	EndTime         string  `json:"endTime,omitempty"`
	DurationSeconds int64   `json:"durationSeconds"`
	HourlyRate      float64 `json:"hourlyRate"`
	Earned          float64 `json:"earned"`
	Invoiced        bool    `json:"invoiced"`
	Paid            bool    `json:"paid"`
	Notes           string  `json:"notes,omitempty"`
}

// runEntries lists entries, newest first, in one of two modes.
//
// One task (--project with --task): the sessions behind a single "tasks"
// row, at most --limit (default 20).
//
// A range (no --task): every entry whose local start date falls within
// [--from, --to] (YYYY-MM-DD, either side optional; neither is all time),
// optionally only one --project's, and only tasks containing --query
// (case-insensitive). This is the TUI's Timers list: it compares local
// dates the same way (TimersModel.recomputeFiltered), so a timer started
// late at night counts on the day it started for the user. No limit
// unless --limit is given.
func runEntries(args []string) {
	fs := flag.NewFlagSet("entries", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output as JSON")
	projectID := fs.Int64("project", 0, "project ID (see 'notch tasks -json'); required with --task")
	task := fs.String("task", "", "task description, matched exactly; without it, list a date range")
	from := fs.String("from", "", "range: first local start date, YYYY-MM-DD (default: unbounded)")
	to := fs.String("to", "", "range: last local start date, YYYY-MM-DD (default: unbounded)")
	query := fs.String("query", "", "range: only tasks containing this text (case-insensitive)")
	limit := fs.Int("limit", 0, "max entries to list (default 20 with --task, no limit for a range)")
	fs.Parse(args)
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "error: unexpected argument %q -- quote values with spaces\n", fs.Arg(0))
		os.Exit(1)
	}

	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if given["limit"] && *limit < 1 {
		fmt.Fprintln(os.Stderr, "error: --limit must be at least 1")
		os.Exit(1)
	}
	if given["project"] && *projectID <= 0 {
		fmt.Fprintln(os.Stderr, "error: --project must be a positive project ID")
		os.Exit(1)
	}

	// --task given (even empty, for a blank task) means one task's sessions.
	byTask := given["task"]
	if byTask {
		if *projectID <= 0 {
			fmt.Fprintln(os.Stderr, "error: --task needs --project <id>")
			os.Exit(1)
		}
		if given["from"] || given["to"] || given["query"] {
			fmt.Fprintln(os.Stderr, "error: --from/--to/--query list a range; leave out --task")
			os.Exit(1)
		}
		if !given["limit"] {
			*limit = 20
		}
	}
	// The same range checks and day rule as "report".
	rng, err := report.ParseRange(*from, *to)
	if err != nil {
		exitf("error: %v", err)
	}

	database := openDBOrExit()
	defer database.Close()

	all, err := database.ListEntries(*projectID, "", "", true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error listing entries: %v\n", err)
		os.Exit(1)
	}
	q := strings.ToLower(*query)
	var entries []*model.Entry
	for _, e := range all {
		if byTask {
			if e.Task != *task {
				continue
			}
		} else {
			if !rng.Contains(e.StartTime.Local().Format("2006-01-02")) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.Task), q) {
				continue
			}
		}
		entries = append(entries, e)
		if *limit > 0 && len(entries) >= *limit {
			break
		}
	}

	if *jsonOut {
		printEntryList(entries)
		return
	}

	for _, e := range entries {
		end := "running"
		if e.EndTime != nil {
			end = e.EndTime.Local().Format("15:04")
		}
		line := fmt.Sprintf("%d\t%s–%s\t%s", e.ID, e.StartTime.Local().Format("2006-01-02 15:04"), end, formatSeconds(int64(e.Duration()/time.Second)))
		if !byTask {
			o := toEntryOutput(e)
			// One line per entry: a tab or newline in a name would split it.
			flat := strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")
			line += fmt.Sprintf("\t%s › %s\t%s", flat.Replace(o.ClientName), flat.Replace(o.ProjectName), flat.Replace(e.Task))
		}
		fmt.Println(line)
	}
}

// runStart stops any running entry and starts a new one, so, as in the TUI,
// only one timer runs at a time (here the stop and the start are one
// transaction, in db.AddEntry).
//
// The project can be given either as an existing --project <id>, or by
// name via --client-name/--project-name -- the latter resolves to an
// existing client/project (case-insensitive) or creates one that doesn't
// exist yet, via db.ResolveOrCreateProject, the same find-or-create logic
// the TUI's own new-timer form uses (see that method's doc comment for the
// exact matching/creation rules: a client name with no project name uses
// the client name as the project name too, etc). If none of the three are
// given at all, falls back to db.EnsureUncategorizedProject() -- the TUI's
// own "Uncategorized / General" catch-all -- so a bare "notch start --task
// ..." (a quick-add with no client/project decided yet) always has
// somewhere valid to go, rather than erroring.
//
// A task ending in "@client" or "@client/project" is placed there (see
// internal/quickadd), unless --project, --client-name or --project-name
// is given: then the task is taken as typed, so a caller that already
// knows the project never has a "@name" in a task read as a placement.
//
// --start logs time after the fact: alone, it starts a timer that began
// then, and the running timer stops at that time (so none is counted
// twice; a start before the running timer's is refused); with --end, it
// records a finished entry and leaves any running timer alone. Both
// take edit's formats and rules: neither in the
// future, the end not before the start. They're checked before anything
// is written, so a bad time creates no client or project either.
//
// --notes is saved with the entry. (The TUI's new-timer form drops typed
// notes for a brand-new entry; that's a TUI gap, not copied here.)
func runStart(args []string) {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	projectID := fs.Int64("project", 0, "existing project ID to start a timer on (see 'notch projects')")
	clientName := fs.String("client-name", "", "client name -- resolved to an existing client or created (case-insensitive match)")
	projectName := fs.String("project-name", "", "project name -- resolved to an existing project or created (case-insensitive match, scoped to the client)")
	task := fs.String("task", "", "task description; end it with @client or @client/project to place it")
	notes := fs.String("notes", "", "optional notes")
	startAt := fs.String("start", "", "when the time began: RFC3339 or local \"YYYY-MM-DD HH:MM\" (default now)")
	endAt := fs.String("end", "", "with --start, when it ended: records a finished entry instead of starting a timer")
	jsonOut := fs.Bool("json", false, "print the new entry as JSON, in a list like 'entries -json'")
	fs.Parse(args)
	rejectArgs(fs)
	given := givenFlags(fs)

	start, end, err := startTimes(*startAt, *endAt, given["start"], given["end"], clock.Now())
	if err != nil {
		exitf("error: %v", err)
	}

	taskText := *task
	if !given["project"] && !given["client-name"] && !given["project-name"] {
		if q := quickadd.Parse(*task); q.Placed() {
			taskText, *clientName, *projectName = q.Task, q.Client, q.Project
		}
	}

	database := openDBOrExit()
	defer database.Close()

	// Checked again in AddEntry; here first, so a refused start creates no
	// client or project either.
	if end == nil {
		running, err := database.GetRunningEntry()
		if err != nil {
			exitf("error reading the running timer: %v", err)
		}
		if running != nil && running.StartTime.After(start) {
			startErr(given["start"])
		}
	}

	var resolvedProjectID int64
	if *projectID <= 0 && *clientName == "" && *projectName == "" {
		resolvedProjectID, err = database.EnsureUncategorizedProject()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error resolving uncategorized project: %v\n", err)
			os.Exit(1)
		}
	} else {
		resolvedProjectID, err = database.ResolveOrCreateProject(0, *clientName, *projectID, *projectName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error resolving project: %v\n", err)
			os.Exit(1)
		}
	}
	if resolvedProjectID <= 0 {
		fmt.Fprintln(os.Stderr, "error: could not resolve a project from the given flags")
		os.Exit(1)
	}

	// A running timer stops any other in the same write (see AddEntry).
	added, err := database.AddEntry(resolvedProjectID, taskText, *notes, start, end)
	if errors.Is(err, db.ErrRunningStartedLater) {
		startErr(given["start"])
	} else if err != nil {
		fmt.Fprintf(os.Stderr, "error starting entry: %v\n", err)
		os.Exit(1)
	}
	if *jsonOut {
		printEntries(database, []int64{added.ID})
	}
}

// startErr exits for a start before the running timer's own. Without
// --start that's only possible if the clock went back.
func startErr(hasStart bool) {
	if hasStart {
		exitf("error: --start: %v", db.ErrRunningStartedLater)
	}
	exitf("error: the running timer started after now (has the clock changed?); stop it first")
}

// startTimes reads start's --start and --end against now, with edit's
// rules. Without --start, the entry starts now and runs.
func startTimes(startAt, endAt string, hasStart, hasEnd bool, now time.Time) (time.Time, *time.Time, error) {
	if hasEnd && !hasStart {
		return time.Time{}, nil, fmt.Errorf("--end needs --start")
	}
	if !hasStart {
		return now, nil, nil
	}
	start, err := model.ParseEditTime(startAt)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("--start: %v", err)
	}
	var end *time.Time
	if hasEnd {
		t, err := model.ParseEditTime(endAt)
		if err != nil {
			return time.Time{}, nil, fmt.Errorf("--end: %v", err)
		}
		end = &t
	}
	if start.After(now) || (end != nil && end.After(now)) {
		return time.Time{}, nil, fmt.Errorf("times can't be in the future")
	}
	if end != nil && end.Before(start) {
		return time.Time{}, nil, fmt.Errorf("end time must not be before the start time")
	}
	return start, end, nil
}

// runStop stops any currently-running entry and says which it stopped. A
// no-op (not an error) if nothing is running: -json then prints [].
func runStop(args []string) {
	fs := flag.NewFlagSet("stop", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "print the stopped entries as JSON, in a list like 'entries -json' ([] if none)")
	fs.Parse(args)
	rejectArgs(fs)

	database := openDBOrExit()
	defer database.Close()

	ids, err := database.StopAllRunning()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error stopping running entry: %v\n", err)
		os.Exit(1)
	}
	if *jsonOut {
		printEntries(database, ids)
		return
	}
	if len(ids) == 0 {
		fmt.Println("nothing was running")
	}
	for _, id := range ids {
		fmt.Printf("stopped entry %d\n", id)
	}
}

// printEntries prints the entries with these IDs as JSON, in the shape
// "entries -json" prints, read back so project, client and rate are
// filled in. An entry deleted since (by another process) is left out.
// The write has already been saved, so an entry that can't be read back
// is a warning on stderr, not a failure: a caller that retried on a
// non-zero exit would start a second timer.
func printEntries(database *db.DB, ids []int64) {
	out := []entryOutput{}
	for _, id := range ids {
		e, err := database.GetEntry(id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: entry %d was saved, but reading it back failed (it's left out of this list): %v\n", id, err)
			continue
		}
		if e != nil {
			out = append(out, toEntryOutput(e))
		}
	}
	printJSON(out)
}

// runEdit updates entries, in one of two modes.
//
// One entry (--id, or the running entry when --id is omitted): its
// client/project/task/notes, plus --start/--end times. Mirrors the TUI's
// own edit-entry path (internal/ui/views/timers.go's submitEditEntryCmd):
// resolve-or-create the project the same way (db.ResolveOrCreateProject),
// then apply only the fields actually given and UpdateEntry. An empty
// --task means "leave it as it is"; --notes given explicitly, even empty,
// replaces the notes (so --notes "" clears them).
//
// A whole task (--from-project with --from-task): renames and/or re-files
// every entry of that pairing (db.EditTaskEntries), merging into an
// existing pairing if the result matches one. Only --task/--client-name/
// --project-name apply there; per-entry fields (--start/--end/--notes)
// are rejected.
//
// Both modes take --invoiced and --paid (true or false), with the TUI's
// rules (model.ApplyBilling): un-invoicing also clears paid, paid needs
// invoiced, and a running timer can't be invoiced or paid. A rejected
// edit changes nothing: one entry is written once, and a whole task in
// one transaction (db.EditTaskEntries). The one exception: a timer
// started in the task by another process between the check and the
// transaction can leave a client or project that --client-name or
// --project-name created. -json prints the result: the
// entry, or every entry of the resulting task (including entries a
// rename merged it into).
func runEdit(args []string) {
	fs := flag.NewFlagSet("edit", flag.ExitOnError)
	entryID := fs.Int64("id", 0, "entry ID to edit (default: the currently-running entry)")
	fromProject := fs.Int64("from-project", 0, "with --from-task: edit every entry of this project+task instead of one entry")
	fromTask := fs.String("from-task", "", "with --from-project: the task description, matched exactly")
	clientName := fs.String("client-name", "", "client name -- resolved to an existing client or created (case-insensitive match)")
	projectName := fs.String("project-name", "", "project name -- resolved to an existing project or created (case-insensitive match, scoped to the client)")
	task := fs.String("task", "", "new task description (omit to keep the current one)")
	notes := fs.String("notes", "", "new notes; pass --notes \"\" to clear them")
	start := fs.String("start", "", "new start time: RFC3339 or local \"YYYY-MM-DD HH:MM\"")
	end := fs.String("end", "", "new end time (stops a running entry at that time): RFC3339 or local \"YYYY-MM-DD HH:MM\"")
	invoiced := fs.Bool("invoiced", false, "mark invoiced (--invoiced=false to un-invoice, which also clears paid)")
	paid := fs.Bool("paid", false, "mark paid (--paid=false to clear); the entry must be invoiced, or pass --invoiced too")
	jsonOut := fs.Bool("json", false, "print the edited entry (or the task's entries) as JSON")
	fs.Parse(args)

	// Go's flag package stops at the first non-flag, so "--invoiced false"
	// would set invoiced and silently drop every flag after "false".
	if fs.NArg() > 0 {
		if a := fs.Arg(0); isBool(a) {
			fmt.Fprintf(os.Stderr, "error: unexpected argument %q -- write true/false flags with an =, like --invoiced=%s\n", a, a)
		} else {
			fmt.Fprintf(os.Stderr, "error: unexpected argument %q -- quote values with spaces\n", a)
		}
		os.Exit(1)
	}

	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })

	// nil = leave as it is.
	var setInvoiced, setPaid *bool
	if given["invoiced"] {
		setInvoiced = invoiced
	}
	if given["paid"] {
		setPaid = paid
	}
	billingErr := func(err error) {
		switch {
		case errors.Is(err, model.ErrPaidNotInvoiced) && setInvoiced != nil:
			fmt.Fprintln(os.Stderr, "error: an entry can't be paid without being invoiced")
		case errors.Is(err, model.ErrPaidNotInvoiced):
			fmt.Fprintln(os.Stderr, "error: an entry must be invoiced before it can be paid -- add --invoiced")
		case errors.Is(err, model.ErrRunningBilled):
			fmt.Fprintln(os.Stderr, "error: stop the timer before marking it invoiced or paid (or give it an --end)")
		default:
			fmt.Fprintf(os.Stderr, "error updating entries: %v\n", err)
		}
		os.Exit(1)
	}

	database := openDBOrExit()
	defer database.Close()

	resolveProject := func() int64 {
		if *clientName == "" && *projectName == "" {
			return 0
		}
		id, err := database.ResolveOrCreateProject(0, *clientName, 0, *projectName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error resolving project: %v\n", err)
			os.Exit(1)
		}
		return id
	}

	if given["id"] && *entryID <= 0 {
		fmt.Fprintln(os.Stderr, "error: --id must be a positive entry ID")
		os.Exit(1)
	}

	if given["from-project"] || given["from-task"] {
		if given["id"] {
			fmt.Fprintln(os.Stderr, "error: use either --id or --from-project/--from-task, not both")
			os.Exit(1)
		}
		// Both are required: a blank task is a real pairing, so a missing
		// --from-task must not silently mean "the blank-task entries".
		if !given["from-project"] || !given["from-task"] || *fromProject <= 0 {
			fmt.Fprintln(os.Stderr, "error: --from-project <id> and --from-task <task> go together")
			os.Exit(1)
		}
		if given["start"] || given["end"] || given["notes"] {
			fmt.Fprintln(os.Stderr, "error: --start/--end/--notes apply to one entry (--id), not a whole task")
			os.Exit(1)
		}
		// Check the pairing exists, and that --invoiced/--paid would be
		// accepted, before resolveProject, which may create a client and
		// project that a rejected edit would leave behind.
		// EditTaskEntries checks the billing rules again in its transaction.
		entries, err := taskEntries(database, *fromProject, *fromTask)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error listing entries: %v\n", err)
			os.Exit(1)
		}
		if len(entries) == 0 {
			fmt.Fprintf(os.Stderr, "error: no entries for project %d with task %q\n", *fromProject, *fromTask)
			os.Exit(1)
		}
		if setInvoiced != nil || setPaid != nil {
			for _, e := range entries {
				if err := model.ApplyBilling(e, setInvoiced, setPaid); err != nil {
					billingErr(err)
				}
			}
		}
		toProject := *fromProject
		if id := resolveProject(); id > 0 {
			toProject = id
		}
		toTask := *fromTask
		if *task != "" {
			toTask = *task
		}
		n, err := database.EditTaskEntries(*fromProject, *fromTask, toProject, toTask, setInvoiced, setPaid)
		if err != nil {
			billingErr(err)
		}
		if n == 0 { // deleted by another process since taskEntries
			fmt.Fprintf(os.Stderr, "error: no entries for project %d with task %q\n", *fromProject, *fromTask)
			os.Exit(1)
		}
		if *jsonOut {
			all, err := database.ListEntries(toProject, "", "", true)
			if err != nil {
				fmt.Fprintf(os.Stderr, "error listing entries: %v\n", err)
				os.Exit(1)
			}
			out := []entryOutput{}
			for _, e := range all {
				if e.Task == toTask {
					out = append(out, toEntryOutput(e))
				}
			}
			printJSON(out)
			return
		}
		fmt.Printf("updated %s\n", plural(n, "entry", "entries"))
		return
	}

	var target *model.Entry
	if *entryID > 0 {
		entries, err := database.ListEntries(0, "", "", true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error listing entries: %v\n", err)
			os.Exit(1)
		}
		for _, e := range entries {
			if e.ID == *entryID {
				target = e
				break
			}
		}
		if target == nil {
			fmt.Fprintf(os.Stderr, "error: entry %d not found\n", *entryID)
			os.Exit(1)
		}
	} else {
		entry, err := database.GetRunningEntry()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading running entry: %v\n", err)
			os.Exit(1)
		}
		if entry == nil {
			fmt.Fprintln(os.Stderr, "error: no timer is running -- pass --id <entry> to edit a specific one")
			os.Exit(1)
		}
		target = entry
	}

	if *task != "" {
		target.Task = *task
	}
	if given["notes"] {
		target.Notes = *notes
	}

	// Same rules as the TUI's own edit form (validateTimerForm): end not
	// before start. Also nothing in the future -- a time tracker records
	// time already spent.
	now := clock.Now()
	if given["start"] {
		t, err := model.ParseEditTime(*start)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: --start: %v\n", err)
			os.Exit(1)
		}
		target.StartTime = t
	}
	if given["end"] {
		t, err := model.ParseEditTime(*end)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: --end: %v\n", err)
			os.Exit(1)
		}
		target.EndTime = &t
	}
	if target.StartTime.After(now) || (target.EndTime != nil && target.EndTime.After(now)) {
		fmt.Fprintln(os.Stderr, "error: times can't be in the future")
		os.Exit(1)
	}
	if target.EndTime != nil && target.EndTime.Before(target.StartTime) {
		fmt.Fprintln(os.Stderr, "error: end time must not be before the start time")
		os.Exit(1)
	}
	// After --end, so an entry stopped by this same edit can be invoiced.
	// UpdateEntry below writes the result with everything else, once.
	// Only when given: older versions could store paid without invoiced,
	// and such an entry must stay editable for its other fields.
	if setInvoiced != nil || setPaid != nil {
		if err := model.ApplyBilling(target, setInvoiced, setPaid); err != nil {
			billingErr(err)
		}
	}
	// Only now: resolveProject may create a client and project, which a
	// rejected edit would otherwise leave behind.
	if id := resolveProject(); id > 0 {
		target.ProjectID = id
	}

	if err := database.UpdateEntry(target); err != nil {
		fmt.Fprintf(os.Stderr, "error updating entry: %v\n", err)
		os.Exit(1)
	}
	if *jsonOut {
		// Re-read it: a new --client-name/--project-name changed
		// ProjectID, but target.Project still holds the old project,
		// client and rate.
		all, err := database.ListEntries(target.ProjectID, "", "", true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading the entry back: %v\n", err)
			os.Exit(1)
		}
		var saved *model.Entry
		for _, e := range all {
			if e.ID == target.ID {
				saved = e
				break
			}
		}
		if saved == nil { // deleted by another process just now
			fmt.Fprintf(os.Stderr, "error: entry %d was saved, then deleted before it could be printed\n", target.ID)
			os.Exit(1)
		}
		printJSON(toEntryOutput(saved))
	}
}

// isBool reports whether s is a value Go's flag package reads as a bool
// (true, false, 1, 0, t, f, TRUE and so on).
func isBool(s string) bool {
	_, err := strconv.ParseBool(s)
	return err == nil
}

// toEntryOutput is one entry in the shape "entries -json" prints.
func toEntryOutput(e *model.Entry) entryOutput {
	rate := status.HourlyRate(e)
	o := entryOutput{
		ID: e.ID, ProjectID: e.ProjectID, Task: e.Task,
		StartTime:       e.StartTime.Format(time.RFC3339),
		DurationSeconds: int64(e.Duration() / time.Second),
		HourlyRate:      rate,
		Earned:          status.Cents(e.Earnings(rate)),
		Invoiced:        e.Invoiced, Paid: e.Paid, Notes: e.Notes,
	}
	if e.Project != nil {
		o.ProjectName = e.Project.Name
		o.ClientID = e.Project.ClientID
		if e.Project.Client != nil {
			o.ClientName = e.Project.Client.Name
		}
	}
	if e.EndTime != nil {
		o.EndTime = e.EndTime.Format(time.RFC3339)
	}
	return o
}

// printJSON prints v, an output struct or a slice of them, as one line.
// Marshal fails only on a non-finite number (a client rate so large the
// earnings overflow), which exits with an error rather than a panic.
func printJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error encoding JSON: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(b))
}

// runDelete permanently removes entries: by default the running one, for
// discarding an accidental start without leaving a stray short entry
// behind (stop would keep it); --id for one specific entry; or --project
// with --task for every entry of that pairing (one "tasks" row, running
// entry included -- see db.DeleteTaskEntries). No confirmation prompt
// here: callers (the bar-widget plugin) confirm before invoking it.
// -json prints the deleted entries, as they were just before, in the
// shape "entries -json" prints.
func runDelete(args []string) {
	fs := flag.NewFlagSet("delete", flag.ExitOnError)
	entryID := fs.Int64("id", 0, "entry ID to delete (default: the currently-running entry)")
	projectID := fs.Int64("project", 0, "with --task: delete every entry of this project+task")
	task := fs.String("task", "", "with --project: the task description, matched exactly")
	jsonOut := fs.Bool("json", false, "print the deleted entries as JSON, in a list like 'entries -json'")
	fs.Parse(args)

	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })

	if given["id"] && *entryID <= 0 {
		fmt.Fprintln(os.Stderr, "error: --id must be a positive entry ID")
		os.Exit(1)
	}
	if given["project"] || given["task"] {
		if given["id"] {
			fmt.Fprintln(os.Stderr, "error: use either --id or --project/--task, not both")
			os.Exit(1)
		}
		// Both are required: a blank task is a real pairing, so a missing
		// --task must not silently mean "delete the blank-task entries".
		if !given["project"] || !given["task"] || *projectID <= 0 {
			fmt.Fprintln(os.Stderr, "error: --project <id> and --task <task> go together")
			os.Exit(1)
		}
		database := openDBOrExit()
		defer database.Close()
		var before []*model.Entry
		if *jsonOut {
			var err error
			if before, err = taskEntries(database, *projectID, *task); err != nil {
				fmt.Fprintf(os.Stderr, "error reading entries: %v\n", err)
				os.Exit(1)
			}
		}
		n, err := database.DeleteTaskEntries(*projectID, *task)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error deleting entries: %v\n", err)
			os.Exit(1)
		}
		if n == 0 {
			fmt.Fprintf(os.Stderr, "error: no entries for project %d with task %q\n", *projectID, *task)
			os.Exit(1)
		}
		if *jsonOut {
			printEntryList(before)
			return
		}
		fmt.Printf("deleted %s\n", plural(n, "entry", "entries"))
		return
	}

	database := openDBOrExit()
	defer database.Close()

	id := *entryID
	if !given["id"] {
		entry, err := database.GetRunningEntry()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading running entry: %v\n", err)
			os.Exit(1)
		}
		if entry == nil {
			fmt.Fprintln(os.Stderr, "error: no timer is running -- pass --id <entry> to delete a specific one")
			os.Exit(1)
		}
		id = entry.ID
	}

	var before *model.Entry
	if *jsonOut {
		var err error
		if before, err = database.GetEntry(id); err != nil {
			fmt.Fprintf(os.Stderr, "error reading entry: %v\n", err)
			os.Exit(1)
		}
	}
	if err := database.DeleteEntry(id); err != nil {
		fmt.Fprintf(os.Stderr, "error deleting entry: %v\n", err)
		os.Exit(1)
	}
	if *jsonOut && before != nil {
		printEntryList([]*model.Entry{before})
	}
}

// printEntryList prints entries as JSON in the shape "entries -json"
// prints.
func printEntryList(entries []*model.Entry) {
	out := make([]entryOutput, len(entries))
	for i, e := range entries {
		out[i] = toEntryOutput(e)
	}
	printJSON(out)
}

// taskEntries returns one (project, task) pairing's entries, the
// running one included.
func taskEntries(database *db.DB, projectID int64, task string) ([]*model.Entry, error) {
	all, err := database.ListEntries(projectID, "", "", true)
	if err != nil {
		return nil, err
	}
	var out []*model.Entry
	for _, e := range all {
		if e.Task == task {
			out = append(out, e)
		}
	}
	return out, nil
}

// runWatch runs until killed, printing a line to stdout each time an
// external process (another notch invocation, or the aliasOS/Omarchy
// bar-widget plugin) writes to the database -- see internal/db.Watch.
// Built for a consumer with no persistent SQLite connection of its own
// (the plugin: Quickshell/QML has no SQLite binding, so it can only shell
// out) that would otherwise have to poll by spawning short-lived notch CLI
// calls -- each of those touches the same WAL/shm files a real write does,
// so a bare filesystem watch can't tell a plugin's own read-only refresh
// apart from someone else's write, and ends up re-triggering itself. Run
// this once as a single long-lived background process instead: it's
// db.Watch's PRAGMA data_version check, made over this process's one
// persistent connection, that actually filters those out, the same way it
// does for the TUI's own in-process watch.
func runWatch(args []string) {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	fs.Parse(args)

	database := openDBOrExit()
	defer database.Close()

	ch := db.Watch(database)
	if ch == nil {
		fmt.Fprintln(os.Stderr, "error: could not start filesystem watch")
		os.Exit(1)
	}

	for range ch {
		fmt.Println("changed")
	}
}

// pseudoVersion matches the versions Go synthesizes for a commit that
// isn't at a tag: "v0.0.0-20260901231814-8e1a4ff10cc0",
// "v0.7.2-0.20260901231814-8e1a4ff10cc0" after a release tag, or
// "v0.8.0-rc.1.0.20260901231814-8e1a4ff10cc0" after a pre-release one.
// "go install ...@main" downloads one of those, which isn't a release, so
// it's reported as "dev" rather than compared against GitHub. (Local
// builds, dirty or not, are already "dev" because they have no go.sum
// hash; see resolveVersion.)
var pseudoVersion = regexp.MustCompile(`[-.]\d{14}-[0-9a-f]{12}$`)

// currentVersion is the running binary's version: the goreleaser-stamped
// one if present, else the module version Go recorded for a module it
// fetched ("go install ...@vX.Y.Z"), else "dev" for any local build.
func currentVersion() string {
	bi, _ := debug.ReadBuildInfo() // nil when unavailable
	return resolveVersion(version, bi)
}

// resolveVersion is currentVersion's logic, split out so tests can feed it
// build info. Since Go 1.24, "go build" in a checkout also stamps a module
// version, taken from the VCS tag, so a clean checkout of v0.10.0 would
// otherwise claim to be the v0.10.0 release (and "notch upgrade" would call
// it up to date). Only a module Go downloaded has a go.sum hash in
// bi.Main.Sum, so that's the signal that the version names a published
// release rather than a checkout.
func resolveVersion(stamped string, bi *debug.BuildInfo) string {
	if stamped != "dev" {
		return stamped
	}
	if bi == nil {
		return "dev"
	}
	m := bi.Main
	if m.Sum == "" || m.Version == "" || m.Version == "(devel)" || pseudoVersion.MatchString(m.Version) {
		return "dev"
	}
	return m.Version
}

// buildDetails is the "(commit, date)" part of the version line. Stamped
// builds use goreleaser's values; local builds fall back to the VCS info Go
// embeds, marking a checkout with uncommitted changes as dirty.
func buildDetails() []string {
	var out []string
	if commit != "" {
		out = append(out, commit)
	}
	if date != "" {
		out = append(out, date)
	}
	if len(out) > 0 {
		return out
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	var rev, when string
	dirty := false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			when = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev != "" {
		if dirty {
			rev += "-dirty"
		}
		out = append(out, rev)
	}
	if len(when) >= 10 {
		out = append(out, when[:10])
	}
	return out
}

// buildSource names where this binary came from: "release" for a
// goreleaser-stamped build, "go install" for a tagged release Go
// downloaded ("go install ...@vX.Y.Z"), and "dev" for anything else: a
// build of a checkout, or "go install ...@main" (a pseudo-version).
// Only "release" builds are guaranteed to have a matching GitHub asset for
// "notch upgrade" to swap in.
func buildSource() string {
	switch {
	case version != "dev":
		return "release"
	case currentVersion() != "dev":
		return "go install"
	default:
		return "dev"
	}
}

func versionString() string {
	v := currentVersion()
	if update.Comparable(v) && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	s := "notch " + v
	if extra := buildDetails(); len(extra) > 0 {
		s += " (" + strings.Join(extra, ", ") + ")"
	}
	return s + " " + runtime.GOOS + "/" + runtime.GOARCH
}

// versionOutput is the JSON shape for "version --json": everything the
// one-line form shows plus the Go toolchain and how the binary was built,
// for bug reports and scripts that gate on a minimum version.
type versionOutput struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Source  string `json:"source"`
}

// runVersion prints the installed version: the same one-liner as -v by
// default, or the full build details as JSON with -json.
func runVersion(args []string) {
	fs := flag.NewFlagSet("version", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output version, commit, date, Go version and build source as JSON")
	fs.Parse(args)

	if !*jsonOut {
		fmt.Println(versionString())
		return
	}

	out := versionOutput{
		Version: strings.TrimPrefix(currentVersion(), "v"),
		Go:      runtime.Version(),
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Source:  buildSource(),
	}
	if details := buildDetails(); len(details) > 0 {
		out.Commit = details[0]
		if len(details) > 1 {
			out.Date = details[1]
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(os.Stderr, "error encoding version: %v\n", err)
		os.Exit(1)
	}
}

// runUpgrade checks GitHub for a newer release and, unless -check is given,
// downloads it and replaces the running executable in place. Local
// builds ("dev") have no version to compare against, so they only upgrade
// with -force -- otherwise a developer's working binary would be clobbered
// by whatever happens to be the latest tag. "update" is accepted as an
// alias since that was the command's original name.
func runUpgrade(args []string) {
	fs := flag.NewFlagSet("upgrade", flag.ExitOnError)
	check := fs.Bool("check", false, "only report whether an update is available; don't install")
	force := fs.Bool("force", false, "install the latest release even if it isn't newer than this build")
	fs.Parse(args)

	ctx := context.Background()
	client := &update.Client{}

	rel, err := client.Latest(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error checking for updates: %v\n", err)
		os.Exit(1)
	}

	cur := currentVersion()
	switch {
	case !update.Comparable(cur):
		fmt.Printf("notch %s is a local build; latest release is %s.\n", cur, rel.Tag)
		if !*force {
			if !*check {
				fmt.Println("Run 'notch upgrade -force' to replace it with the latest release.")
			}
			return
		}
	case update.IsNewer(cur, rel.Tag):
		fmt.Printf("update available: notch v%s -> %s\n", strings.TrimPrefix(cur, "v"), rel.Tag)
	default:
		fmt.Printf("notch v%s is up to date.\n", strings.TrimPrefix(cur, "v"))
		if !*force {
			return
		}
	}
	if *check {
		return
	}

	exe, err := update.ExecutablePath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error locating executable: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Installing %s to %s...\n", rel.Tag, exe)
	if err := client.Apply(ctx, rel, runtime.GOOS, runtime.GOARCH, exe); err != nil {
		fmt.Fprintf(os.Stderr, "error installing update: %v\n", err)
		if os.IsPermission(err) || strings.Contains(err.Error(), "permission denied") {
			fmt.Fprintf(os.Stderr, "hint: %s isn't writable by you -- try 'sudo notch upgrade'\n", filepath.Dir(exe))
		}
		os.Exit(1)
	}
	fmt.Printf("Updated notch to %s.\n", rel.Tag)
}

// openDBOrExit opens the notch database or exits the process, for
// subcommands (projects/start/stop) that follow the same
// resolve-then-open-then-exit-on-error shape runStatus already uses.
func openDBOrExit() *db.DB {
	dbPath, err := resolveDBPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error resolving DB path: %v\n", err)
		os.Exit(1)
	}
	database, err := db.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error opening database: %v\n", err)
		os.Exit(1)
	}
	return database
}

// resolveDBPath returns the path to the SQLite database file.
// It uses $NOTCH_DB if set, otherwise ~/.local/share/notch/notch.db
func resolveDBPath() (string, error) {
	if v := os.Getenv("NOTCH_DB"); v != "" {
		return v, nil
	}

	dataDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	dir := filepath.Join(dataDir, ".local", "share", "notch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create data dir: %w", err)
	}

	return filepath.Join(dir, "notch.db"), nil
}

// runSeed fills the database at NOTCH_DB with the sample clients,
// projects and entries the render tests draw, for demos and agent test
// runs. It needs NOTCH_DB set, so it never writes to the default (real)
// database even when that's still empty, and it refuses a database that
// already has clients or entries. The entries are placed around the
// current time (ALIAS_FAKE_NOW in a test run).
func runSeed(args []string) {
	fs := flag.NewFlagSet("seed", flag.ExitOnError)
	sample := fs.Bool("sample", false, "add the sample data (required: the only kind there is)")
	fs.Parse(args)
	rejectArgs(fs)
	if !*sample {
		exitf("error: pass --sample to add the sample clients, projects and entries")
	}
	if os.Getenv("NOTCH_DB") == "" {
		exitf("error: seed only writes to a database named by NOTCH_DB, never the default one: NOTCH_DB=/tmp/demo.db notch seed --sample")
	}

	database := openDBOrExit()
	defer database.Close()

	if err := database.SeedSample(clock.Now()); err != nil {
		exitf("error: %v", err)
	}
	fmt.Printf("added the sample data to %s\n", database.Path())
}

// runRender prints one frame of the TUI from the database at NOTCH_DB,
// for an agent to read instead of driving a terminal (see ui.Frame). With
// ALIAS_FAKE_NOW in a test run, the same database draws the same frame.
func runRender(args []string) {
	fs := flag.NewFlagSet("render", flag.ExitOnError)
	tabName := fs.String("tab", "timers", "timers, clients or reports")
	width := fs.Int("width", 120, "frame width in columns")
	height := fs.Int("height", 36, "frame height in rows")
	plain := fs.Bool("plain", false, "strip colour and style codes")
	fs.Parse(args)
	rejectArgs(fs)
	tab, ok := ui.TabByName[*tabName]
	if !ok {
		exitf("error: --tab %q: want timers, clients or reports", *tabName)
	}
	// Below the TUI's minimum it draws only a "too small" note, which an
	// agent could take for the tab.
	if *width < ui.MinWidth || *height < ui.MinHeight || *width > 1000 || *height > 1000 {
		exitf("error: --width must be %d to 1000 and --height %d to 1000 (the TUI's smallest size)", ui.MinWidth, ui.MinHeight)
	}

	database := openDBOrExit()
	defer database.Close()

	frame, err := ui.Frame(database, tab, *width, *height, nil)
	if err != nil {
		exitf("error: %v", err)
	}
	if *plain {
		frame = ui.PlainText(frame)
	}
	fmt.Println(frame)
}
