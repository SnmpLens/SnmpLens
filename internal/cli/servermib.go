package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/datadir"
)

// The MIBs a server gives to every window, from its own computer.

func (c *serverCommand) mibList(book people, _ string) error {
	list, err := book.at.Mibs(book.db, c.files)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "FILE\tMODULE\tLOADED\tBYTES\tBY\tON")
	for _, f := range list {
		by := f.By
		if by == "" {
			by = "with SnmpLens"
		}
		fmt.Fprintf(w, "%s\t%s\t%t\t%d\t%s\t%s\n", f.Name, f.Module, !f.Off, f.Size, by, f.At.Local().Format(time.DateTime))
	}
	return w.Flush()
}

func (c *serverCommand) mibAdd(string) error {
	p, err := c.where()
	if err != nil {
		return err
	}
	// As whoever runs this, and what follows as the server's own account.
	found := app.MibsIn(c.files, c.words)
	if err := datadir.ActAsOwner(p.Dir); err != nil {
		return err
	}
	book, err := peopleOf(p)
	if err != nil {
		return err
	}
	defer book.db.Close()
	results, err := p.AddMibs(book.db, c.files, found)
	if err != nil {
		return err
	}
	return c.added(results)
}

// added says what became of the files that were given: each that was to be a MIB and is not
// there, and how many for the others.
func (c *serverCommand) added(results []app.MibImportResult) error {
	became := map[string]int{}
	failed := 0
	for _, r := range results {
		if r.Outcome != app.ImportOutcomeError {
			became[r.Outcome]++
			continue
		}
		fmt.Fprintf(c.out, "%s: %s\n", r.FileName, r.Error)
		if r.Reason != app.ImportErrorBundled { // which archives of MIBs often have
			failed++
		}
	}
	var said []string
	for _, o := range []struct{ outcome, one, more string }{
		{app.ImportOutcomeImported, "1 MIB is new", "%d MIBs are new"},
		{app.ImportOutcomeReplaced, "1 takes the place of another version", "%d take the place of another version"},
		{app.ImportOutcomePresent, "1 was there already", "%d were there already"},
		{app.ImportOutcomeSetAside, "1 file is another version of one of them", "%d files are other versions of these"},
		{app.ImportOutcomeIgnored, "1 file is no MIB", "%d files are no MIBs"},
	} {
		switch n := became[o.outcome]; {
		case n == 1:
			said = append(said, o.one)
		case n > 1:
			said = append(said, fmt.Sprintf(o.more, n))
		}
	}
	if len(said) > 0 {
		fmt.Fprintln(c.out, strings.Join(said, ", ")+".")
	}
	if failed > 0 {
		return fmt.Errorf("%d of the files could not be added", failed)
	}
	return nil
}

func (c *serverCommand) mibRemove(book people, name string) error {
	file, err := book.at.RemoveMib(book.db, c.files, name)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s is taken away.\n", file)
	return nil
}
