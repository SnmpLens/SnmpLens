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
	"SnmpLens/pkg/openid"
)

// The provider people sign in at by their browser, from where the server is: to look at it, to
// say whether it answers, and to do without it on the day it lets nobody in.

func (c *serverCommand) provider(book people, _ string) error {
	p, err := book.Provider()
	if err != nil {
		return err
	}
	if p.Issuer == "" {
		fmt.Fprintln(c.out, "Nobody signs in by their browser: the server has no provider.")
		return nil
	}
	on := "People sign in by their browser at"
	if !p.On {
		on = "Nobody signs in by their browser, which is switched off:"
	}
	fmt.Fprintf(c.out, "%s %s, which knows this server as %s.\n", on, p.Issuer, p.Client)
	if len(p.Gives) == 0 {
		fmt.Fprintln(c.out, "Nothing it says of them gives anything.")
		return nil
	}
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CLAIM\tVALUE\tCALLED\tGIVES")
	for _, g := range p.Gives {
		claim := g.Claim
		if claim == "" {
			claim = "(everybody it lets in)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", claim, g.Value, g.Name, strings.TrimPrefix(server.AboutAccount("", g.Rights), ": "))
	}
	return w.Flush()
}

func (c *serverCommand) providerCheck(book people, _ string) error {
	p, err := book.Provider()
	if err != nil {
		return err
	}
	if p.Issuer == "" {
		return errors.New("the server has no provider: one is set in Settings > Server > Browser sign-in, in the window of an administrator")
	}
	store, err := book.at.Secrets(book.db)
	if err != nil {
		return err
	}
	book.KeepsIn(store)
	secret, err := book.SecretFor(p.Config, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), answersWithin)
	defer cancel()
	t, err := server.TryProvider(ctx, &openid.Provider{Config: p.Config, Secret: secret, Wants: p.Claims()})
	if wrote := book.wrote("provider.try", p.Issuer); err == nil {
		err = wrote
	}
	if err != nil {
		return err
	}
	if x := t.Certificate; x != nil {
		return fmt.Errorf("nobody this server trusts has signed the certificate of %s, of %s, signed by %s and good until %s. Its fingerprint: %s. Settings > Server > Browser sign-in has it trusted, once it is compared", x.At, x.Subject, x.Issuer, x.Until.Local().Format(time.DateOnly), x.Fingerprint)
	}
	fmt.Fprintf(c.out, "It answers, and people sign in at %s. It is asked for %s.\n", t.Host, strings.Join(t.Scopes, ", "))
	if !t.Renews {
		fmt.Fprintln(c.out, "It gives nothing to look a sign-in up again by: people sign in again every day, and somebody taken away there may stay here for a day.")
	}
	return nil
}

func (c *serverCommand) providerOff(book people, _ string) error {
	p, err := book.Provider()
	if err != nil {
		return err
	}
	if !p.On {
		fmt.Fprintln(c.out, "Nobody signs in by their browser already.")
		return nil
	}
	if err := book.SetProvider(func(p accounts.Provider) (accounts.Provider, error) { p.On = false; return p, nil }, nil); err != nil {
		return err
	}
	if err := book.wrote("provider.change", "on false"); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Nobody signs in by their browser any more, and whoever did is signed out. The accounts of this server go on, and what is kept of the provider stays, for the day it is on again.")
	return nil
}
