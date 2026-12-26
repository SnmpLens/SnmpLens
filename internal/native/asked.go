package native

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"rsc.io/qr"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
)

// What a server asks of somebody beside a name and a password (team.Ask): in the door of a
// window that works on it, in the page of one that is about to, before what matters
// (sure.go) and in the page where a second factor is added (ownsecurity.go).

// askedForm is what is asked, and what is answered so far.
type askedForm struct {
	ask *team.Ask
	// now is their password once more, is and again another one, twice.
	now, is, again widget.Editor
	// code is what an application says, and called what they call it.
	code, called widget.Editor
	// kept says that the codes were written down.
	kept                        widget.Bool
	copySecret, copyCodes, send widget.Clickable
	tried                       bool
	// focus has the first field hold the keyboard at the next frame.
	focus bool
	qr    qrShown
	key   keyForm
	// browser is what is said in one, and stranger says that nobody is known to be there yet.
	browser  browserForm
	stranger bool
}

// asks has the form be about this, as it was when the last answer was not one.
func (f *askedForm) asks(ask *team.Ask) {
	if f.ask == ask {
		return
	}
	f.key.drop()
	f.browser.drop()
	if f.ask == nil || ask == nil || f.ask.For != ask.For {
		*f = askedForm{focus: ask != nil}
		for _, ed := range []*widget.Editor{&f.now, &f.is, &f.again} {
			secret(ed, "")
			ed.Submit = true
		}
		single(&f.code, "")
		single(&f.called, "")
		f.code.Submit, f.called.Submit, f.code.MaxLen, f.called.MaxLen = true, true, 32, 64
	} else if f.ask != nil {
		f.code.SetText("") // which is good once
		// The fields were off while a key was waited for, and lost the keyboard.
		f.focus, f.key.used = f.key.used, false
	}
	b := &f.browser
	b.opens, b.asking, b.since = b.opens && ask != nil && ask.Browser != "", false, time.Now()
	f.ask, f.tried = ask, false
}

// asksBrowser is asks, of somebody who pressed the button that opens their browser.
func (f *askedForm) asksBrowser(ask *team.Ask) {
	if f.asks(ask); ask != nil && ask.For == team.AsksBrowser {
		f.browser.opens, f.stranger = ask.Browser != "", true
	}
}

// needsSecond says that a second factor is asked with the password.
func (f *askedForm) needsSecond() bool { return len(f.ask.With) > 0 }

// fields are those there are to fill.
func (f *askedForm) fields() []*widget.Editor {
	switch f.ask.For {
	case team.AsksPassword:
		return []*widget.Editor{&f.is, &f.again}
	case team.AsksAgain:
		if f.needsSecond() {
			return []*widget.Editor{&f.now, &f.code}
		}
		return []*widget.Editor{&f.now}
	case team.AsksFactor:
		if f.key.added {
			return nil
		}
		return []*widget.Editor{&f.code}
	case team.AsksCode:
		return []*widget.Editor{&f.code}
	}
	return nil
}

// whole says that there is something to answer: nothing while a key is waited for.
func (f *askedForm) whole() bool {
	if f.key.run != nil {
		return false
	}
	if f.ask.For == team.AsksKept {
		return f.kept.Value
	}
	return !slices.ContainsFunc(f.fields(), func(ed *widget.Editor) bool { return strings.TrimSpace(ed.Text()) == "" })
}

// problem is why there is nothing to answer yet, for the account of this name.
func (f *askedForm) problem(name string) message {
	if f.ask.For != team.AsksPassword {
		return message{}
	}
	if m := passwordProblem(accounts.Rules{Length: f.ask.Least}, f.is.Text(), name); m.key != "" {
		return m
	}
	if f.is.Text() != f.again.Text() {
		return message{key: "native.server.passwordDiffers"}
	}
	return message{}
}

// answer is what was answered in this frame, false for nothing.
func (u *ui) askedAnswer(gtx C, f *askedForm, name string) (team.Answer, bool) {
	if f.ask == nil {
		return team.Answer{}, false
	}
	if f.ask.For == team.AsksBrowser {
		return u.browserAnswer(gtx, f)
	}
	name = cmpOr(f.ask.Name, name)
	if f.copySecret.Clicked(gtx) {
		u.copyAs(gtx, f.ask.Secret, u.tr.T("native.team.asked.secret"))
	}
	if f.copyCodes.Clicked(gtx) {
		u.copyAs(gtx, strings.Join(f.ask.Codes, "\n"), u.tr.T("native.team.asked.codes"))
	}
	if f.key.got != nil {
		a := f.answer()
		a.Code, a.Key, f.key.got = "", f.key.got, nil
		return a, true
	}
	k := &f.key
	if k.giveUp.Clicked(gtx) {
		k.drop()
		f.focus = true // which a field that is off gave up
	}
	if app, key := k.byApp.Clicked(gtx), k.byKey.Clicked(gtx); k.run == nil && (app || key) {
		k.added, k.failed, f.focus = key, nil, app
	}
	touch := k.touch.Clicked(gtx)
	fields := f.fields()
	if f.focus && len(fields) > 0 {
		gtx.Execute(key.FocusCmd{Tag: fields[0]})
	}
	f.focus = false
	enter := submitted(gtx, append(fields, &f.called)...)
	send := f.send.Clicked(gtx)
	// Enter with no code typed is for the key, which takes the place of one.
	if u.takesKey(f.ask) && f.readyForKey() && (touch || (enter || send) && (k.added || f.ask.For != team.AsksFactor && strings.TrimSpace(f.code.Text()) == "")) {
		u.waitForKey(f, name)
		return team.Answer{}, false
	}
	if !send && !enter || !f.whole() {
		return team.Answer{}, false
	}
	if f.tried = true; f.problem(name).key != "" {
		return team.Answer{}, false
	}
	k.failed = nil
	return f.answer(), true
}

// answer is what was filled.
func (f *askedForm) answer() team.Answer {
	a := team.Answer{Ticket: f.ask.Ticket}
	switch f.ask.For {
	case team.AsksPassword:
		a.New = f.is.Text()
	case team.AsksAgain:
		a.Again = f.now.Text()
		if f.needsSecond() {
			a.Code = strings.TrimSpace(f.code.Text())
		}
	case team.AsksCode:
		a.Code = strings.TrimSpace(f.code.Text())
	case team.AsksFactor:
		a.Code, a.Name = strings.TrimSpace(f.code.Text()), strings.TrimSpace(f.called.Text())
	}
	return a
}

// askedTitles name what is asked.
var askedTitles = map[string]message{
	team.AsksPassword: {key: "native.team.asked.title"},
	team.AsksAgain:    {key: "native.team.asked.againTitle"},
	team.AsksCode:     {key: "native.team.asked.codeTitle"},
	team.AsksFactor:   {key: "native.team.asked.factorTitle"},
	team.AsksKept:     {key: "native.team.asked.keptTitle"},
	team.AsksBrowser:  {key: "native.team.browser.title"},
}

func (u *ui) askedTitle(ask *team.Ask) string {
	if u.team.now.Locked && asksWho(ask) {
		return u.tr.T("native.team.asked.lockedTitle")
	}
	return u.say(askedTitles[ask.For])
}

// asksWho says that somebody who is signed in is asked who they are, with nothing said yet.
func asksWho(ask *team.Ask) bool {
	return ask != nil && (ask.For == team.AsksAgain || ask.For == team.AsksBrowser)
}

// passwordWhy says why somebody has to choose another password.
var passwordWhy = map[string]message{
	accounts.DueGiven: {key: "native.team.asked.given"},
	accounts.DueOld:   {key: "native.team.asked.old"},
	accounts.DueWeak:  {key: "native.team.asked.weak"},
}

// passwordProblem is why a password that is typed cannot be one, with nothing for one that
// can.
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
	name = cmpOr(f.ask.Name, name)
	wrong := ""
	if p := f.problem(name); f.tried && p.key != "" {
		wrong = u.say(p)
	} else if f.key.failed != nil {
		wrong = sentence(u.keyReason(f.key.failed))
	} else if f.browser.failed != nil {
		wrong = sentence(u.browserReason(f.browser.failed))
	} else if f.key.run != nil || f.browser.run != nil {
		// What was wrong with the last answer is over.
	} else if refused != nil && !team.OneMore.Is(refused) && !team.SayAgain.Is(refused) {
		wrong = sentence(u.reason(refused))
	}
	off = off || f.key.run != nil
	says := func(text string) layout.Widget { return th.Label(14, th.C.TextLight, text).Wrapped(8).Layout }
	field := func(label string, ed *widget.Editor) layout.Widget {
		return func(gtx C) D { return u.labelled(gtx, label, th.Field(ed, "").Off(off).Layout) }
	}
	code := func(gtx C) D {
		return u.labelled(gtx, tr.T("native.team.asked.code"), th.Field(&f.code, "").Code().Wide(220).Off(off).Layout)
	}
	problemRow := u.problemLine(problem{text: wrong, bad: true})
	var rows []layout.Widget
	switch f.ask.For {
	case team.AsksPassword:
		why := passwordWhy[f.ask.Why]
		if why.key == "" {
			why = passwordWhy[accounts.DueGiven]
		}
		rows = []layout.Widget{says(u.say(why)), field(tr.T("native.server.passwordNew"), &f.is), field(tr.T("native.server.passwordAgain"), &f.again),
			problemRow, u.sub(tr.T("native.team.asked.passwordHint", "count", f.ask.Least))}
	case team.AsksAgain:
		why := tr.T("native.team.asked.again")
		if u.team.now.Locked {
			why = tr.T("native.team.asked.locked", "user", u.anon.shownSecret(cmpOr(u.team.now.Name, u.team.now.User)))
		}
		rows = []layout.Widget{says(why), field(tr.T("native.team.password"), &f.now)}
		if f.needsSecond() {
			if rows = append(rows, code, u.sub(u.secondHint(f))); u.takesKey(f.ask) {
				rows = append(rows, u.keyRow(f, off))
			}
		}
		rows = append(rows, problemRow)
	case team.AsksBrowser:
		why := tr.T("native.team.browser.again")
		if f.stranger {
			why = tr.T("native.team.browser.stranger")
		} else if u.team.now.Locked {
			why = tr.T("native.team.browser.locked", "user", u.anon.shownSecret(cmpOr(u.team.now.Name, u.team.now.User)))
		}
		rows = append(append([]layout.Widget{says(why)}, u.browserFields(&f.browser, f.ask.Browser, f.stranger, off)...), problemRow)
	case team.AsksCode:
		rows = []layout.Widget{says(u.secondHint(f))}
		if u.takesKey(f.ask) {
			rows = append(rows, u.keyRow(f, off))
		}
		rows = append(rows, code, problemRow)
	case team.AsksFactor:
		var which layout.Widget = func(C) D { return D{} }
		if u.takesKey(f.ask) {
			which = func(gtx C) D {
				return kit.Flow(gtx, 10, th.Button(&f.key.byApp, kit.Secondary, tr.T("native.team.asked.byApp")).On(!f.key.added).Off(off).Layout,
					th.Button(&f.key.byKey, kit.Secondary, tr.T("native.team.asked.byKey")).WithIcon("key-round").On(f.key.added).Off(off).Layout)
			}
		}
		if f.key.added {
			rows = []layout.Widget{which, says(tr.T("native.team.asked.factorKey")), field(tr.T("native.team.asked.calledKey"), &f.called)}
			if f.key.run != nil {
				rows = append(rows, u.keyRow(f, off))
			}
			rows = append(rows, problemRow)
			break
		}
		rows = []layout.Widget{which, says(tr.T("native.team.asked.factor")),
			func(gtx C) D { return u.qrView(gtx, f) },
			u.sub(tr.T("native.team.asked.secretHint")), u.toCopy(&f.copySecret, inFours(f.ask.Secret)),
			field(tr.T("native.team.asked.called"), &f.called), code, problemRow}
	case team.AsksKept:
		rows = []layout.Widget{says(tr.T("native.team.asked.kept")), u.toCopy(&f.copyCodes, strings.Join(f.ask.Codes, "\n")),
			th.Checkbox(&f.kept, tr.T("native.team.asked.keptBox")).Off(off).Layout}
	}
	return u.rows(gtx, 12, rows...)
}

func (u *ui) askedButton(f *askedForm) kit.ButtonStyle {
	if f.ask.For == team.AsksFactor && f.key.added {
		return u.th.Button(&f.send, kit.Primary, u.tr.T("native.team.asked.useKey")).WithIcon("key-round").Off(!f.whole())
	}
	if f.ask.For == team.AsksBrowser {
		if f.browser.run != nil {
			return u.th.Button(&f.send, kit.Secondary, u.tr.T("native.team.browser.openAgain")).WithIcon("globe")
		}
		return u.th.Button(&f.send, kit.Primary, u.tr.T("native.team.browser.open")).WithIcon("globe").Off(f.browser.opens)
	}
	return u.th.Button(&f.send, kit.Primary, u.tr.T("native.team.asked.goOn")).Off(!f.whole())
}

// inFours is a secret as somebody types it into their telephone.
func inFours(s string) string {
	var out strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
	}
	return out.String()
}

// --- What a telephone reads ---

// qrShown is a code as it was drawn last, by what it says and the size of its squares.
type qrShown struct {
	text  string
	size  int
	image paint.ImageOp
	side  int
}

// qrMargin is how many squares of white a reader needs around one.
const qrMargin = 4

// draw makes the picture of text, each of its squares px pixels wide.
func (q *qrShown) draw(text string, px int) bool {
	if q.text == text && q.size == px {
		return q.side > 0
	}
	q.text, q.size, q.side = text, px, 0
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return false // it is typed in, then
	}
	q.side = (code.Size + 2*qrMargin) * px
	img := image.NewRGBA(image.Rect(0, 0, q.side, q.side))
	for y := range q.side {
		for x := range q.side {
			c := color.RGBA{255, 255, 255, 255}
			if code.Black(x/px-qrMargin, y/px-qrMargin) {
				c = color.RGBA{0, 0, 0, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	q.image = paint.NewImageOp(img)
	return true
}

// qrView is black on white whatever the theme: some telephones read nothing else.
func (u *ui) qrView(gtx C, f *askedForm) D {
	if !f.qr.draw(f.ask.Address, max(2, gtx.Dp(4))) {
		return D{}
	}
	size := image.Pt(f.qr.side, f.qr.side)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6)).Push(gtx.Ops).Pop()
	f.qr.image.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return D{Size: size}
}
