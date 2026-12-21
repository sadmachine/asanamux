package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/sadmachine/asanamux/internal/status"
	"github.com/sadmachine/asanamux/internal/ui"
)

// staleStatus is how old status.json gets before the table warns that no
// sidebar is publishing it. The sidebar rewrites it at least every minute.
const staleStatus = 2 * time.Minute

// runStatus prints the status the sidebar published, as a table or JSON,
// optionally only for the tickets named.
func runStatus(args []string, dir string, now time.Time, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print status.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	f, ok, err := status.Read(dir)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("no status yet; open asanamux")
	}
	if ids := fs.Args(); len(ids) > 0 {
		f.Tickets = slices.DeleteFunc(f.Tickets, func(t status.Ticket) bool { return !slices.Contains(ids, t.ID) })
	}
	if *asJSON {
		b, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "%s\n", b)
		return err
	}
	if old := now.Sub(f.UpdatedAt); old > staleStatus {
		fmt.Fprintf(stdout, "asanamux sidebar is not running; status from %s ago\n", ui.Age(old))
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "GROUP\tAGE\tID\tTITLE\tREASON")
	for _, t := range f.Tickets {
		age := "-"
		if !t.Since.IsZero() {
			age = ui.Age(now.Sub(t.Since))
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.Group, age, ui.ShortID(t.ID), clip(t.Title, 40), t.Reason)
	}
	return w.Flush()
}

// clip cuts s to n runes, ending it with … when cut.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
