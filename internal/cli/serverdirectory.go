package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/server"
	"SnmpLens/pkg/directory"
)

// The directory a server asks who people are, from where the server is: to look at it, to say
// why somebody does not come in, and to do without it on the day it lets in nobody.

func (c *serverCommand) directory(book people, _ string) error {
	d, err := book.Directory()
	if err != nil {
		return err
	}
	if len(d.Addresses) == 0 {
		fmt.Fprintln(c.out, "Nobody comes in by a directory: the server has none.")
		return nil
	}
	on := "People come in by the directory of"
	if !d.On {
		on = "Nobody comes in by the directory, which is switched off:"
	}
	fmt.Fprintf(c.out, "%s %s, read by %s.\n", on, strings.Join(d.Addresses, ", "), d.Reader)
	if d.Base != "" {
		fmt.Fprintf(c.out, "It is %s, and its people are in %s.\n", kindOf(d.Kind), d.Base)
	}
	if len(d.Gives) == 0 {
		fmt.Fprintln(c.out, "None of its groups gives anything.")
		return nil
	}
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "GROUP\tGIVES")
	for _, g := range d.Gives {
		fmt.Fprintf(w, "%s\t%s\n", g.Name, server.AboutAccount(g.DN, g.Rights))
	}
	return w.Flush()
}

func kindOf(k directory.Kind) string {
	if k == directory.ActiveDirectory {
		return "an Active Directory"
	}
	return "an LDAP directory"
}

func (c *serverCommand) directoryCheck(book people, name string) error {
	d, err := book.Directory()
	if err != nil {
		return err
	}
	if len(d.Addresses) == 0 {
		return errors.New("the server has no directory: one is set in Settings > Server > Directory, in the window of an administrator")
	}
	store, err := book.at.Secrets(book.db)
	if err != nil {
		return err
	}
	book.KeepsIn(store)
	ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
	defer cancel()
	t, err := server.TryDirectory(ctx, book.Book, d, "", name)
	if wrote := book.wrote("directory.try", name); err == nil {
		err = wrote
	}
	if x := t.Certificate; err == nil && x != nil {
		return fmt.Errorf("nobody this server trusts has signed the certificate of %s, of %s, signed by %s and good until %s. Its fingerprint: %s. Settings > Server > Directory has it trusted, once it is compared", x.At, x.Subject, x.Issuer, x.Until.Local().Format(time.DateOnly), x.Fingerprint)
	}
	if t.By != "" {
		fmt.Fprintf(c.out, "%s answers: it is %s, and its people are in %s.\n", t.By, kindOf(t.Is.Kind), t.Is.Base)
	}
	if err != nil || t.Somebody == nil {
		return err
	}
	p := t.Somebody
	fmt.Fprintf(c.out, "%s is %s.\n", p.Name, p.DN)
	switch {
	case p.Ours:
		return fmt.Errorf("%w: its own password is asked for", accounts.ErrOurs)
	case p.Closed != "":
		return &directory.ClosedError{Why: p.Closed}
	case len(p.Groups) == 0:
		return accounts.ErrNoGroup
	}
	fmt.Fprintf(c.out, "By %s: %s\n", strings.Join(p.Groups, ", "), server.AboutAccount(p.Name, p.Rights))
	if a, err := book.Get(p.Name); err == nil && a.Disabled {
		return errors.New("their account is switched off here")
	}
	return nil
}

func (c *serverCommand) directoryOff(book people, _ string) error {
	d, err := book.Directory()
	if err != nil {
		return err
	}
	if !d.On {
		fmt.Fprintln(c.out, "Nobody comes in by a directory already.")
		return nil
	}
	if err := book.SetDirectory(func(d accounts.Directory) (accounts.Directory, error) { d.On = false; return d, nil }, ""); err != nil {
		return err
	}
	if err := book.wrote("directory.change", "on false"); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Nobody comes in by the directory any more, and whoever did is signed out. The accounts of this server go on, and what is kept of the directory stays, for the day it is on again.")
	return nil
}
