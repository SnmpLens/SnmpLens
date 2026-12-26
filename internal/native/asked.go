package native

import (
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// What a server asks for between a password that is right and coming in (team.Ask), in the
// door of a window that works on it and in the page of one that is about to.

// askedForm is what is asked, and what is answered so far.
type askedForm struct {
	ask       *team.Ask
	is, again widget.Editor
	tried     bool
	send      widget.Clickable
	// focus has the first field hold the keyboard at the next frame.
	focus bool
}

// asks has the form be about this, as it was when the last answer was not one.
func (f *askedForm) asks(ask *team.Ask) {
	if f.ask == ask {
		return
	}
	if f.ask == nil || ask == nil || f.ask.For != ask.For {
		*f = askedForm{focus: ask != nil}
		secret(&f.is, "")
		secret(&f.again, "")
		f.is.Submit, f.again.Submit = true, true
	}
	f.ask, f.tried = ask, false
}

// problem is why there is nothing to answer yet, for the account of this name.
func (f *askedForm) problem(name string) message {
	if m := passwordProblem(accounts.Rules{Length: f.ask.Least}, f.is.Text(), name); m.key != "" {
		return m
	}
	if f.is.Text() != f.again.Text() {
		return message{key: "native.server.passwordDiffers"}
	}
	return message{}
}

// answer is what was answered in this frame, false for nothing.
func (f *askedForm) answer(gtx C, name string) (team.Answer, bool) {
	if f.ask == nil {
		return team.Answer{}, false
	}
	if f.focus {
		f.focus = false
		gtx.Execute(key.FocusCmd{Tag: &f.is})
	}
	enter := submitted(gtx, &f.is, &f.again)
	if !f.send.Clicked(gtx) && !enter {
		return team.Answer{}, false
	}
	if f.tried = true; f.problem(name).key != "" {
		return team.Answer{}, false
	}
	return team.Answer{Ticket: f.ask.Ticket, New: f.is.Text()}, true
}

// passwordWhy says why somebody has to choose another password.
var passwordWhy = map[string]message{
	accounts.DueGiven: {key: "native.team.asked.given"},
	accounts.DueOld:   {key: "native.team.asked.old"},
	accounts.DueWeak:  {key: "native.team.asked.weak"},
}

// passwordWrong are why a password cannot be one, and passwordProblem says it of one that is
// typed, with nothing for one that can.
func passwordProblem(r accounts.Rules, password, name string) message {
	weak, _ := r.CheckPassword(password, name).(*accounts.WeakError)
	switch {
	case weak == nil:
		return message{}
	case weak.Code == accounts.TooShort:
		return message{key: "native.server.passwordShort", args: []any{"count", weak.Least}}
	}
	return refusals[weak.Code]
}

// askedFields are what there is to fill, with why the last answer was refused.
func (u *ui) askedFields(gtx C, f *askedForm, name string, refused error, off bool) D {
	th, tr := u.th, u.tr
	why := passwordWhy[f.ask.Why]
	if why.key == "" {
		why = passwordWhy[accounts.DueGiven]
	}
	wrong := ""
	if p := f.problem(name); f.tried && p.key != "" {
		wrong = u.say(p)
	} else if refused != nil && !team.OneMore.Is(refused) {
		wrong = sentence(u.reason(refused))
	}
	field := func(label string, ed *widget.Editor) layout.Widget {
		return func(gtx C) D { return u.labelled(gtx, label, th.Field(ed, "").Off(off).Layout) }
	}
	return u.rows(gtx, 12, th.Label(14, th.C.TextLight, u.say(why)).Wrapped(6).Layout,
		field(tr.T("native.server.passwordNew"), &f.is), field(tr.T("native.server.passwordAgain"), &f.again),
		u.problemLine(problem{text: wrong, bad: true}),
		u.sub(tr.T("native.team.asked.passwordHint", "count", f.ask.Least)))
}

func (u *ui) askedButton(f *askedForm) kit.ButtonStyle {
	return u.th.Button(&f.send, kit.Primary, u.tr.T("native.team.asked.goOn")).Off(f.is.Len() == 0 || f.again.Len() == 0)
}
