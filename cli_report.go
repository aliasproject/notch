package main

// The "report" command (ALI-2613): a date range's totals, hours by day and
// rows by client and project, for scripts and the bar panel.
// internal/report does the work, which the TUI's Reports tab and its CSV
// export use too (ALI-2618).

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/aliasproject/notch/internal/clock"
	"github.com/aliasproject/notch/internal/report"
)

func runReport(args []string) {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	preset := fs.String("range", "", "today, week, month, year or all (default month, unless --from/--to)")
	from := fs.String("from", "", "first local start date, YYYY-MM-DD")
	to := fs.String("to", "", "last local start date, YYYY-MM-DD")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	csvOut := fs.Bool("csv", false, "print one CSV row per entry, for invoicing")
	fs.Parse(args)
	rejectArgs(fs)
	given := givenFlags(fs)

	if *jsonOut && *csvOut {
		exitf("error: use either -json or --csv, not both")
	}
	if given["range"] && (given["from"] || given["to"]) {
		exitf("error: use either --range or --from/--to, not both")
	}
	var r report.Range
	var err error
	if given["from"] || given["to"] {
		r, err = report.ParseRange(*from, *to)
	} else {
		name := *preset
		if !given["range"] {
			name = "month" // the TUI's Reports tab opens on this month too
		}
		r, err = report.Preset(name, clock.Now())
	}
	if err != nil {
		exitf("error: %v", err)
	}

	database := openDBOrExit()
	defer database.Close()
	all, err := database.ListEntries(0, "", "", false)
	if err != nil {
		exitf("error listing entries: %v", err)
	}

	if *csvOut {
		if err := report.WriteCSV(os.Stdout, report.Entries(all, r)); err != nil {
			exitf("error writing CSV: %v", err)
		}
		return
	}
	rep := report.Build(all, r)
	if *jsonOut {
		printJSON(rep)
		return
	}
	printReport(rep)
}

// printReport prints the report as tab-separated lines: the range, the
// totals, then each client and its indented projects.
func printReport(rep report.Report) {
	flat := strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")
	span := "all time"
	if rep.From != "" || rep.To != "" {
		span = orDots(rep.From) + " – " + orDots(rep.To)
	}
	fmt.Printf("range\t%s\n", span)
	fmt.Printf("hours\t%s\t%s\n", formatSeconds(rep.Seconds), plural(int64(rep.Entries), "entry", "entries"))
	fmt.Printf("earned\t$%.2f\tavg $%.2f/h\n", rep.Earned, rep.AverageRate)
	fmt.Printf("outstanding\t$%.2f\n", rep.Outstanding)
	fmt.Printf("unbilled\t$%.2f\t%s\n", rep.Unbilled, plural(int64(rep.UnbilledEntries), "entry", "entries"))
	row := func(indent, name string, c report.Counts) {
		fmt.Printf("%s%s\t%s\t%d/%d invoiced\t%d/%d paid\t$%.2f\n", indent, flat.Replace(name),
			formatSeconds(c.Seconds), c.Invoiced, c.Entries, c.Paid, c.Entries, c.Earned)
	}
	for _, c := range rep.Clients {
		row("", c.Name, c.Counts)
		for _, p := range c.Projects {
			row("  ", p.Name, p.Counts)
		}
	}
}

func orDots(s string) string {
	if s == "" {
		return "…"
	}
	return s
}
