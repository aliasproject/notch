package main

// The "clients" and "projects" commands: list, add, edit and delete. The
// bar panel's Clients tab drives them (ALI-2612), so each of its actions
// is one command, and -json prints the result in the list's shape.

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/aliasproject/notch/internal/clock"
	"github.com/aliasproject/notch/internal/db"
	"github.com/aliasproject/notch/internal/model"
	"github.com/aliasproject/notch/internal/status"
)

// clientOutput is one client in "clients -json". MonthSeconds and
// MonthEarned cover this calendar month, Unbilled every date (see
// status.TotalsByProject); all three leave out the running timer, like
// "summary", and the amounts are rounded to cents once per client.
type clientOutput struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	HourlyRate   float64 `json:"hourlyRate"`
	MonthSeconds int64   `json:"monthSeconds"`
	MonthEarned  float64 `json:"monthEarned"`
	Unbilled     float64 `json:"unbilled"`
}

// projectOutput is one project in "projects -json". TotalSeconds is
// all-time finished time (a picker showing a live total adds the running
// entry's elapsed time itself); the month and unbilled fields are as in
// clientOutput.
type projectOutput struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	ClientID     int64   `json:"clientId"`
	ClientName   string  `json:"clientName"`
	TotalSeconds int64   `json:"totalSeconds"`
	MonthSeconds int64   `json:"monthSeconds"`
	MonthEarned  float64 `json:"monthEarned"`
	Unbilled     float64 `json:"unbilled"`
}

// deleteOutput is what "clients delete -json" and "projects delete -json"
// print: the ID deleted and what went with it.
type deleteOutput struct {
	ID       int64 `json:"id"`
	Projects int64 `json:"projects"`
	Entries  int64 `json:"entries"`
}

func runClients(args []string) {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			runClientAdd(args[1:])
			return
		case "edit":
			runClientEdit(args[1:])
			return
		case "delete":
			runClientDelete(args[1:])
			return
		}
	}
	fs := flag.NewFlagSet("clients", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output as JSON")
	fs.Parse(args)
	rejectSubcommand(fs, "clients")

	database := openDBOrExit()
	defer database.Close()
	if *jsonOut {
		printJSON(clientOutputs(database))
		return
	}
	// The text listing has no totals, so skip loading every entry.
	clients, err := database.ListClients()
	if err != nil {
		exitf("error listing clients: %v", err)
	}
	for _, c := range clients {
		fmt.Printf("%d\t%s\n", c.ID, c.Name)
	}
}

func runProjects(args []string) {
	if len(args) > 0 {
		switch args[0] {
		case "add":
			runProjectAdd(args[1:])
			return
		case "edit":
			runProjectEdit(args[1:])
			return
		case "delete":
			runProjectDelete(args[1:])
			return
		}
	}
	fs := flag.NewFlagSet("projects", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "output as JSON")
	fs.Parse(args)
	rejectSubcommand(fs, "projects")

	database := openDBOrExit()
	defer database.Close()
	out := projectOutputs(database, *jsonOut)
	if *jsonOut {
		printJSON(out)
		return
	}
	for _, p := range out {
		fmt.Printf("%d\t%s › %s\t%s\n", p.ID, p.ClientName, p.Name, formatSeconds(p.TotalSeconds))
	}
}

func runClientAdd(args []string) {
	fs := flag.NewFlagSet("clients add", flag.ExitOnError)
	name := fs.String("name", "", "client name (required)")
	rate := fs.String("rate", "0", "hourly rate, a number like 85 or 92.50 (0 to 1000000)")
	jsonOut := fs.Bool("json", false, "print the new client as JSON")
	fs.Parse(args)
	rejectArgs(fs)

	n := checkName(*name, "--name")
	r := checkRate(*rate)

	database := openDBOrExit()
	defer database.Close()
	c, err := database.CreateClient(n, r)
	if err != nil {
		exitClientSave(err, n)
	}
	if *jsonOut {
		printJSON(findClient(database, c.ID))
		return
	}
	fmt.Printf("added client %d: %s ($%.2f/hr)\n", c.ID, c.Name, c.HourlyRate)
}

func runClientEdit(args []string) {
	fs := flag.NewFlagSet("clients edit", flag.ExitOnError)
	id := fs.Int64("id", 0, "client ID (required)")
	name := fs.String("name", "", "new name")
	rate := fs.String("rate", "", "new hourly rate, a number like 85 or 92.50 (0 to 1000000)")
	jsonOut := fs.Bool("json", false, "print the edited client as JSON")
	fs.Parse(args)
	rejectArgs(fs)
	given := givenFlags(fs)

	checkID(*id, given["id"], "--id", "client")
	if !given["name"] && !given["rate"] {
		exitf("error: nothing to change -- pass --name and/or --rate")
	}

	database := openDBOrExit()
	defer database.Close()
	c, err := database.GetClient(*id)
	if err != nil {
		exitLookup(err, "client", *id)
	}
	if given["name"] {
		c.Name = checkName(*name, "--name")
	}
	if given["rate"] {
		c.HourlyRate = checkRate(*rate)
	}
	if err := database.UpdateClient(c); err != nil {
		exitClientSave(err, c.Name)
	}
	if *jsonOut {
		printJSON(findClient(database, c.ID))
		return
	}
	fmt.Printf("updated client %d: %s ($%.2f/hr)\n", c.ID, c.Name, c.HourlyRate)
}

func runClientDelete(args []string) {
	fs := flag.NewFlagSet("clients delete", flag.ExitOnError)
	id := fs.Int64("id", 0, "client ID (required)")
	yes := fs.Bool("yes", false, "also delete the client's tracked entries")
	jsonOut := fs.Bool("json", false, "print what was deleted as JSON")
	fs.Parse(args)
	rejectArgs(fs)
	checkID(*id, givenFlags(fs)["id"], "--id", "client")

	database := openDBOrExit()
	defer database.Close()
	c, err := database.GetClient(*id)
	if err != nil {
		exitLookup(err, "client", *id)
	}
	impact, err := database.DeleteClientChecked(*id, *yes)
	switch {
	case errors.Is(err, db.ErrHasEntries):
		exitf("error: deleting client %d (%s) also deletes %s across %s%s -- pass --yes to delete them",
			c.ID, c.Name, plural(impact.Entries, "entry", "entries"),
			plural(impact.Projects, "project", "projects"), runningNote(impact))
	case err != nil:
		exitDelete(err, "client", *id)
	}
	if *jsonOut {
		printJSON(deleteOutput{ID: c.ID, Projects: impact.Projects, Entries: impact.Entries})
		return
	}
	fmt.Printf("deleted client %d (%s) with %s and %s\n", c.ID, c.Name,
		plural(impact.Projects, "project", "projects"), plural(impact.Entries, "entry", "entries"))
}

func runProjectAdd(args []string) {
	fs := flag.NewFlagSet("projects add", flag.ExitOnError)
	clientID := fs.Int64("client", 0, "client ID (required)")
	name := fs.String("name", "", "project name (required)")
	jsonOut := fs.Bool("json", false, "print the new project as JSON")
	fs.Parse(args)
	rejectArgs(fs)
	checkID(*clientID, givenFlags(fs)["client"], "--client", "client")
	n := checkName(*name, "--name")

	database := openDBOrExit()
	defer database.Close()
	c, err := database.GetClient(*clientID)
	if err != nil {
		exitLookup(err, "client", *clientID)
	}
	p, err := database.CreateProject(c.ID, n)
	if err != nil {
		exitProjectSave(err, n, c.Name)
	}
	if *jsonOut {
		printJSON(findProject(database, p.ID))
		return
	}
	fmt.Printf("added project %d: %s › %s\n", p.ID, c.Name, p.Name)
}

func runProjectEdit(args []string) {
	fs := flag.NewFlagSet("projects edit", flag.ExitOnError)
	id := fs.Int64("id", 0, "project ID (required)")
	name := fs.String("name", "", "new name")
	clientID := fs.Int64("client", 0, "move the project, and its entries, to this client ID")
	jsonOut := fs.Bool("json", false, "print the edited project as JSON")
	fs.Parse(args)
	rejectArgs(fs)
	given := givenFlags(fs)

	checkID(*id, given["id"], "--id", "project")
	if !given["name"] && !given["client"] {
		exitf("error: nothing to change -- pass --name and/or --client")
	}
	if given["client"] {
		checkID(*clientID, true, "--client", "client")
	}

	database := openDBOrExit()
	defer database.Close()
	p, err := database.GetProject(*id)
	if err != nil {
		exitLookup(err, "project", *id)
	}
	if given["name"] {
		p.Name = checkName(*name, "--name")
	}
	clientName := p.Client.Name
	if given["client"] {
		c, err := database.GetClient(*clientID)
		if err != nil {
			exitLookup(err, "client", *clientID)
		}
		p.ClientID, clientName = c.ID, c.Name
	}
	if err := database.UpdateProject(p); err != nil {
		exitProjectSave(err, p.Name, clientName)
	}
	if *jsonOut {
		printJSON(findProject(database, p.ID))
		return
	}
	fmt.Printf("updated project %d: %s › %s\n", p.ID, clientName, p.Name)
}

func runProjectDelete(args []string) {
	fs := flag.NewFlagSet("projects delete", flag.ExitOnError)
	id := fs.Int64("id", 0, "project ID (required)")
	yes := fs.Bool("yes", false, "also delete the project's tracked entries")
	jsonOut := fs.Bool("json", false, "print what was deleted as JSON")
	fs.Parse(args)
	rejectArgs(fs)
	checkID(*id, givenFlags(fs)["id"], "--id", "project")

	database := openDBOrExit()
	defer database.Close()
	p, err := database.GetProject(*id)
	if err != nil {
		exitLookup(err, "project", *id)
	}
	impact, err := database.DeleteProjectChecked(*id, *yes)
	switch {
	case errors.Is(err, db.ErrHasEntries):
		exitf("error: deleting project %d (%s › %s) also deletes %s%s -- pass --yes to delete them",
			p.ID, p.Client.Name, p.Name, plural(impact.Entries, "entry", "entries"), runningNote(impact))
	case err != nil:
		exitDelete(err, "project", *id)
	}
	if *jsonOut {
		printJSON(deleteOutput{ID: p.ID, Entries: impact.Entries})
		return
	}
	fmt.Printf("deleted project %d (%s › %s) with %s\n", p.ID, p.Client.Name, p.Name,
		plural(impact.Entries, "entry", "entries"))
}

// projectTotals loads this month's and every finished entry and totals
// them per project ID.
func projectTotals(database *db.DB) map[int64]*status.Totals {
	now := clock.Now()
	month, err := database.ListFinishedEntriesOverlapping(status.StartOfMonth(now), now)
	if err != nil {
		exitf("error listing entries: %v", err)
	}
	all, err := database.ListEntries(0, "", "", false)
	if err != nil {
		exitf("error listing entries: %v", err)
	}
	return status.TotalsByProject(month, all, now)
}

// clientOutputs lists every client with its totals, the sum of its
// projects', rounded once.
func clientOutputs(database *db.DB) []clientOutput {
	clients, err := database.ListClients()
	if err != nil {
		exitf("error listing clients: %v", err)
	}
	projects, err := database.ListProjects(0)
	if err != nil {
		exitf("error listing projects: %v", err)
	}
	byProject := projectTotals(database)
	byClient := map[int64]*status.Totals{}
	for _, p := range projects {
		if t := byProject[p.ID]; t != nil {
			if byClient[p.ClientID] == nil {
				byClient[p.ClientID] = &status.Totals{}
			}
			byClient[p.ClientID].Add(*t)
		}
	}
	out := make([]clientOutput, len(clients))
	for i, c := range clients {
		o := clientOutput{ID: c.ID, Name: c.Name, HourlyRate: model.UsableRate(c.HourlyRate)}
		if t := byClient[c.ID]; t != nil {
			o.MonthSeconds, o.MonthEarned, o.Unbilled = t.MonthSeconds, status.Cents(t.MonthEarned), status.Cents(t.Unbilled)
		}
		out[i] = o
	}
	return out
}

// projectOutputs lists every project with its all-time total, and with
// month and unbilled too if withMonth (the text listing doesn't show them,
// so it skips loading every entry).
func projectOutputs(database *db.DB, withMonth bool) []projectOutput {
	projects, err := database.ListProjects(0)
	if err != nil {
		exitf("error listing projects: %v", err)
	}
	report, err := database.ReportByProject("", "")
	if err != nil {
		exitf("error reading project totals: %v", err)
	}
	totalSeconds := make(map[int64]int64, len(report))
	for _, r := range report {
		totalSeconds[r.ProjectID] = int64(r.TotalHours * 3600)
	}
	byProject := map[int64]*status.Totals{}
	if withMonth {
		byProject = projectTotals(database)
	}
	out := make([]projectOutput, len(projects))
	for i, p := range projects {
		o := projectOutput{ID: p.ID, Name: p.Name, ClientID: p.ClientID, TotalSeconds: totalSeconds[p.ID]}
		if p.Client != nil {
			o.ClientName = p.Client.Name
		}
		if t := byProject[p.ID]; t != nil {
			o.MonthSeconds, o.MonthEarned, o.Unbilled = t.MonthSeconds, status.Cents(t.MonthEarned), status.Cents(t.Unbilled)
		}
		out[i] = o
	}
	return out
}

// findClient returns the listing's entry for one client, just saved.
func findClient(database *db.DB, id int64) clientOutput {
	for _, c := range clientOutputs(database) {
		if c.ID == id {
			return c
		}
	}
	exitf("error: client %d was deleted before it could be shown", id)
	return clientOutput{}
}

// findProject returns the listing's entry for one project, just saved.
func findProject(database *db.DB, id int64) projectOutput {
	for _, p := range projectOutputs(database, true) {
		if p.ID == id {
			return p
		}
	}
	exitf("error: project %d was deleted before it could be shown", id)
	return projectOutput{}
}

// checkName trims a client or project name and rejects an empty one, or
// one with a tab or line break, which would break the tab-separated text
// output.
func checkName(s, flagName string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		exitf("error: %s can't be empty", flagName)
	}
	if strings.IndexFunc(s, isLineBreakOrControl) >= 0 {
		exitf("error: %s can't contain tabs or line breaks", flagName)
	}
	return s
}

// isLineBreakOrControl reports a control character (tab, newline and the
// like) or a Unicode line or paragraph separator, U+2028 and U+2029.
func isLineBreakOrControl(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

func checkRate(s string) float64 {
	r, err := model.ParseRate(s)
	if err != nil {
		exitf("error: --rate %q: %v", s, err)
	}
	return r
}

// checkID requires flagName, naming a positive client or project ID.
func checkID(id int64, given bool, flagName, what string) {
	if !given {
		exitf("error: %s <%s ID> is required", flagName, what)
	}
	if id <= 0 {
		exitf("error: %s must be a positive %s ID", flagName, what)
	}
}

func exitLookup(err error, what string, id int64) {
	if errors.Is(err, db.ErrNotFound) {
		exitf("error: no %s with ID %d", what, id)
	}
	exitf("error reading %s %d: %v", what, id, err)
}

// exitDelete reports a failed delete; ErrNotFound means another process
// deleted it first.
func exitDelete(err error, what string, id int64) {
	if errors.Is(err, db.ErrNotFound) {
		exitf("error: no %s with ID %d", what, id)
	}
	exitf("error deleting %s %d: %v", what, id, err)
}

func exitClientSave(err error, name string) {
	if errors.Is(err, db.ErrNotFound) {
		exitf("error: the client was deleted while being edited")
	}
	if errors.Is(err, db.ErrClientNameTaken) {
		exitf("error: a client named %q already exists", name)
	}
	exitf("error saving client: %v", err)
}

func exitProjectSave(err error, name, clientName string) {
	if errors.Is(err, db.ErrNotFound) {
		exitf("error: the project was deleted while being edited")
	}
	if errors.Is(err, db.ErrProjectNameTaken) {
		exitf("error: %s already has a project named %q", clientName, name)
	}
	exitf("error saving project: %v", err)
}

func runningNote(i db.DeleteImpact) string {
	if i.Running {
		return ", including the running timer"
	}
	return ""
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// givenFlags reports which flags were set on the command line.
func givenFlags(fs *flag.FlagSet) map[string]bool {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	return given
}

// rejectArgs exits on a leftover argument. Go's flag package stops at the
// first non-flag, so "--yes true" or an unquoted name with a space would
// otherwise silently drop every flag after it.
func rejectArgs(fs *flag.FlagSet) {
	if fs.NArg() == 0 {
		return
	}
	if a := fs.Arg(0); isBool(a) {
		exitf("error: unexpected argument %q -- write true/false flags with an =, like --yes=%s", a, a)
	} else {
		exitf("error: unexpected argument %q -- quote values with spaces", fs.Arg(0))
	}
}

// rejectSubcommand exits on a leftover argument to a listing, which is
// most likely a misspelt subcommand.
func rejectSubcommand(fs *flag.FlagSet, cmd string) {
	if fs.NArg() > 0 {
		exitf("error: unknown %s command %q -- use add, edit or delete, or no command to list them", cmd, fs.Arg(0))
	}
}

func exitf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}
