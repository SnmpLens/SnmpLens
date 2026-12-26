package native

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/fido"
)

// What a security key answers to a server (team.Ask): it is waited for on a goroutine, until
// somebody touches it or gives up.

// keySource is the security keys of this computer.
type keySource interface {
	UsesKeys() bool
	UseKey(ctx context.Context, ask team.Ask, name string) (*fido.Answer, error)
}

// keyWait is how long a key is waited for.
const keyWait = time.Minute

// keyForm is the key's part of what is asked.
type keyForm struct {
	touch, giveUp, byApp, byKey widget.Clickable
	// added says that it is a key which is added, and not an application.
	added bool
	// used says that one was waited for since this was asked.
	used bool
	// run is the one being waited for, got what it answered, and failed why it did not.
	run    *keyRun
	got    *fido.Answer
	failed error
}

type keyRun struct{ stop context.CancelFunc }

// drop stops waiting for one.
func (k *keyForm) drop() {
	if k.run != nil {
		k.run.stop()
		k.run = nil
	}
}

// takesKey says that a key may answer, on this computer.
func (u *ui) takesKey(ask *team.Ask) bool {
	return len(ask.Question) > 0 && (ask.For == team.AsksFactor || slices.Contains(ask.With, accounts.ByKey)) && u.app.UsesKeys()
}

// readyForKey says that all but the key was given.
func (f *askedForm) readyForKey() bool {
	return f.key.run == nil && (f.ask.For != team.AsksAgain || strings.TrimSpace(f.now.Text()) != "")
}

// waitForKey has a key answer what is asked of whoever has this name.
func (u *ui) waitForKey(f *askedForm, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), keyWait)
	run, ask, src := &keyRun{cancel}, f.ask, u.app
	f.key.run, f.key.used, f.key.failed = run, true, nil
	go func() {
		defer cancel()
		got, err := src.UseKey(ctx, *ask, name)
		u.m.post(func() {
			if f.key.run != run {
				return // given up, or something else is asked by now
			}
			if f.key.run = nil; err != nil {
				f.key.failed, f.focus = err, true
				return
			}
			f.key.got = got
		})
	}()
}

// keyWords are why a key did not answer.
var keyWords = []struct {
	err error
	say message
}{
	{fido.ErrNone, message{key: "native.team.key.none"}},
	{fido.ErrShut, message{key: "native.team.key.shut"}},
	{fido.ErrStranger, message{key: "native.team.key.stranger"}},
	{fido.ErrAlready, message{key: "native.team.key.already"}},
	{fido.ErrWantsPIN, message{key: "native.team.key.pin"}},
	{fido.ErrNotTouched, message{key: "native.team.key.notTouched"}},
	{fido.ErrNotHere, message{key: "native.team.asked.writtenOnly"}},
}

func (u *ui) keyReason(err error) string {
	for _, w := range keyWords {
		if errors.Is(err, w.err) {
			return u.say(w.say)
		}
	}
	return u.tr.T("native.team.key.failed", "error", err.Error())
}

// keyRow is the way to use a key, or what to do with it once it is waited for.
func (u *ui) keyRow(f *askedForm, off bool) layout.Widget {
	th, tr := u.th, u.tr
	if f.key.run == nil {
		return func(gtx C) D {
			return kit.Flow(gtx, 10, th.Button(&f.key.touch, kit.Secondary, tr.T("native.team.asked.useKey")).WithIcon("key-round").Off(off || !f.readyForKey()).Layout)
		}
	}
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Label(14, th.C.Text, tr.T("native.team.asked.keyTouch")).Medium().Wrapped(4).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Button(&f.key.giveUp, kit.Secondary, tr.T("common.cancel")).Smaller().Layout))
	}
}

// secondHint says what may be given beside the password.
func (u *ui) secondHint(f *askedForm) string {
	switch {
	case !slices.Contains(f.ask.With, accounts.ByKey), !u.takesKey(f.ask) && slices.Contains(f.ask.With, accounts.ByCode):
		return u.tr.T("native.team.asked.codeHint")
	case !u.takesKey(f.ask):
		return u.tr.T("native.team.asked.writtenOnly")
	case slices.Contains(f.ask.With, accounts.ByCode):
		return u.tr.T("native.team.asked.keyOrCode")
	}
	return u.tr.T("native.team.asked.keyOrWritten")
}
