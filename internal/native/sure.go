package native

import (
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// A server is not content with a window that is open: it asks who is there again before what
// matters, and once nobody touched the window for as long as its administrators say. Here are
// both, as the window sees them; the server holds it to them whatever is here
// (internal/server/presence.go).

// sureForm is the question asked before what matters.
type sureForm struct {
	open    bool
	dlg     kit.Dialog
	asked   askedForm
	busy    bool
	refused error
	cancel  widget.Clickable
	// again does what was refused once it was answered, and given what becomes of it when it
	// is not.
	again, given func()
}

// surely does something a server may ask first who is there for. do runs on a goroutine, and
// then on the window's, with why it was not done: what the server asked, when the person
// would rather not say.
func (u *ui) surely(do func() error, then func(error)) {
	go func() {
		err := do()
		u.m.post(func() {
			ask := team.AskOf(err)
			if !asksWho(ask) {
				then(err)
				return
			}
			u.sureGivenUp()
			u.sure = sureForm{open: true, refused: err, again: func() { u.surely(do, then) }, given: func() { then(team.SayAgain) }}
			u.sure.asked.asks(ask)
		})
	}()
}

func (u *ui) sureGivenUp() {
	if s := &u.sure; s.open {
		s.asked.key.drop()
		s.asked.browser.drop()
		given := s.given
		u.sure = sureForm{}
		given()
	}
}

func (u *ui) updateSure(gtx C) {
	s := &u.sure
	if !s.open {
		return
	}
	if s.cancel.Clicked(gtx) || s.dlg.Dismissed(gtx) || !u.team.now.Joined {
		u.sureGivenUp()
		return
	}
	a, ok := u.askedAnswer(gtx, &s.asked, u.team.now.Name)
	if !ok || s.busy {
		return
	}
	s.busy = true
	src, form := u.app, s.asked.ask
	go func() {
		err := src.Prove(a)
		u.m.post(func() {
			if s := &u.sure; !s.open || s.asked.ask != form {
				return
			} else if s.busy = false; err != nil {
				s.refused = err
				s.asked.code.SetText("") // it is good once
				if next := team.AskOf(err); next != nil {
					s.asked.asks(next)
				} else {
					s.asked.browser.opens = false // nor is there anywhere to go to
				}
				return
			}
			again := u.sure.again
			u.sure = sureForm{}
			again()
		})
	}()
}

func (u *ui) sureOverlay(gtx C) {
	s := &u.sure
	if !s.open {
		return
	}
	th, tr := u.th, u.tr
	th.Dialog(&s.dlg, u.askedTitle(s.asked.ask)).WithIcon("key-round").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.askedFields(gtx, &s.asked, u.team.now.Name, s.refused, s.busy) })
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&s.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(u.askedButton(&s.asked).Off(s.busy || !s.asked.whole()).Layout))
		})
}

// --- A window nobody is at ---

// idleWatch is what the window knows of how long it may be left alone.
type idleWatch struct {
	// minutes is what the server said last, 0 for as long as they like, told when it was
	// last told that somebody is here, and of the connection it was said on.
	minutes int
	told    time.Time
	of      time.Time
	asking  bool
}

// tellEvery is how often the server is told that somebody is here, while they are.
const tellEvery = 30 * time.Second

// watchIdle locks the window once it was left alone for as long as the server lets it be, and
// tells the server when it was not. It is read before anything is drawn: a window that was
// hidden meanwhile is not to show for a moment what it had.
func (u *ui) watchIdle(gtx C) {
	w, s := &u.team.idle, u.team.now
	if !s.Joined || !u.team.begun || s.Locked {
		*w = idleWatch{asking: w.asking}
		u.th.Use(gtx.Now)
		return
	}
	last := u.th.LastUse()
	if last.IsZero() {
		last = gtx.Now
		u.th.Use(last)
	}
	if w.minutes > 0 {
		due := last.Add(time.Duration(w.minutes) * time.Minute)
		if !gtx.Now.Before(due) {
			u.lockNow()
			return
		}
		gtx.Execute(op.InvalidateCmd{At: due})
	}
	if !s.Connected || w.asking || w.of.Equal(s.Since) && (!last.After(w.told) || gtx.Now.Sub(w.told) < tellEvery) {
		return
	}
	w.asking, w.told, w.of = true, gtx.Now, s.Since
	src := u.app
	go func() {
		minutes, err := src.Touched()
		u.m.post(func() {
			if w.asking = false; err == nil {
				w.minutes = minutes
			}
		})
	}()
}

// lockNow has nothing more be shown until somebody said who they are.
func (u *ui) lockNow() {
	if !u.team.now.Joined {
		return
	}
	u.app.LockServer()
	u.toasts = kit.Toasts{}
	u.sure.asked.key.drop()
	u.sure.asked.browser.drop()
	u.sure = sureForm{} // what it was asked for is not done
	u.teamRead()
}
