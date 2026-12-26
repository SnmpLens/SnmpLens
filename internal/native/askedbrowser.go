package native

import (
	"context"
	"errors"
	"net/url"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/openid"
)

// What a server has somebody say in their browser, at the provider of their company
// (design/server.md, "OpenID Connect"): the browser is opened, and what it comes back with is
// waited for, until it does or they give up.

const (
	// browserWait is how long it is waited for, which is how long a server does.
	browserWait = 10 * time.Minute
	// questionFresh is how old a question may be when the browser is opened on it: a window
	// stays locked for a night, and the provider says how long ago it asked.
	questionFresh = time.Minute
)

// errNotBack is a browser that never came back.
var errNotBack = errors.New("the browser did not come back")

// browserForm is the browser's part of what is asked.
type browserForm struct {
	copy, another, giveUp widget.Clickable
	// opens has the browser go as soon as there is somewhere to go to, and asking says that
	// the server was asked for another place.
	opens, asking bool
	since         time.Time // when it was asked
	// run is the one being waited for, got what it came back with, and failed why it did not.
	run    *browserRun
	got    *openid.Back
	failed error
}

type browserRun struct {
	stop context.CancelFunc
	url  string
}

// drop stops waiting for it.
func (b *browserForm) drop() {
	if b.run != nil {
		b.run.stop()
		b.run = nil
	}
}

// goes has the browser go somewhere, and waits for it.
func (u *ui) goes(b *browserForm, question string) {
	b.drop()
	tr := u.tr
	at, err := openid.Listen(question, openid.Words{Language: tr.Locale(), Title: tr.T("native.team.browser.pageTitle"), Text: tr.T("native.team.browser.pageText")})
	if b.failed = err; err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), browserWait)
	run := &browserRun{cancel, at.URL}
	b.run = run
	u.browse(at.URL)
	go func() {
		defer cancel()
		defer at.Close()
		back, err := at.Wait(ctx)
		u.m.post(func() {
			if b.run != run {
				return // given up, or something else is asked by now
			}
			if b.run = nil; err != nil {
				b.failed = errNotBack
				return
			}
			b.got = &back
			if u.raise != nil {
				u.raise()
			}
		})
	}()
}

// updateBrowser reads what there is to press while it is waited for.
func (u *ui) updateBrowser(gtx C, b *browserForm) {
	if b.giveUp.Clicked(gtx) {
		b.drop()
	}
	if b.copy.Clicked(gtx) && b.run != nil {
		u.copyAs(gtx, b.run.url, u.tr.T("native.team.browser.address"))
	}
}

// browserAnswer is askedAnswer, of what is said in a browser.
func (u *ui) browserAnswer(gtx C, f *askedForm) (team.Answer, bool) {
	b := &f.browser
	u.updateBrowser(gtx, b)
	if b.got != nil {
		a := team.Answer{Ticket: f.ask.Ticket, Back: b.got}
		b.got = nil
		return a, true
	}
	if f.send.Clicked(gtx) {
		if b.run != nil {
			u.browse(b.run.url)
		} else {
			b.opens, b.asking = true, false
		}
	}
	if !b.opens || b.asking {
		return team.Answer{}, false
	}
	if f.ask.Browser == "" || time.Since(b.since) > questionFresh {
		b.asking = true // which has it be asked again
		return team.Answer{Ticket: f.ask.Ticket}, true
	}
	b.opens = false
	u.goes(b, f.ask.Browser)
	return team.Answer{}, false
}

// browserHost is where a browser goes, for whoever is about to type their password there.
func browserHost(question string) string {
	at, err := url.Parse(question)
	if err != nil {
		return ""
	}
	return at.Host
}

// browserFields say where the browser goes, or that it is waited for. stranger says that
// nobody is known to be there yet, who may choose whom they come in as.
func (u *ui) browserFields(b *browserForm, question string, stranger, off bool) []layout.Widget {
	th, tr := u.th, u.tr
	if b.run == nil {
		if host := browserHost(question); host != "" {
			return []layout.Widget{u.sub(tr.T("native.team.browser.goesTo", "host", u.anon.shownHost(host)))}
		}
		return nil
	}
	buttons := []func(C) D{th.Button(&b.copy, kit.Tertiary, tr.T("native.team.browser.copy")).WithIcon("copy").Smaller().Layout}
	if stranger {
		buttons = append(buttons, th.Button(&b.another, kit.Tertiary, tr.T("native.team.browser.another")).WithIcon("users").Smaller().Off(off).Layout)
	} else {
		buttons = append(buttons, th.Button(&b.giveUp, kit.Tertiary, tr.T("native.team.browser.giveUp")).Smaller().Layout)
	}
	return []layout.Widget{
		th.Label(14, th.C.Text, tr.T("native.team.browser.waiting", "host", u.anon.shownHost(browserHost(question)))).Medium().Wrapped(4).Layout,
		func(gtx C) D { return kit.Flow(gtx, 6, buttons...) },
		u.sub(tr.T("native.team.browser.notRegistered")),
	}
}

func (u *ui) browserReason(err error) string {
	if errors.Is(err, errNotBack) {
		return u.tr.T("native.team.browser.notBack")
	}
	return err.Error()
}

// browserButton is the way in by the provider of a company, called so when that is known.
func (u *ui) browserButton(click *widget.Clickable, kind kit.ButtonKind, provider string) kit.ButtonStyle {
	label := u.tr.T("native.team.browser.signIn")
	if provider != "" && !u.anon.on {
		label = u.tr.T("native.team.browser.signInAt", "provider", provider)
	}
	return u.th.Button(click, kind, label).WithIcon("globe")
}
