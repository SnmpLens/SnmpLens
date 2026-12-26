package native

import (
	"slices"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
)

// What coming in to the server takes, as its administrators set it: a page of the Server
// section, written as a whole by its own button.

// rulesForm is a draft of the rules.
type rulesForm struct {
	// of are the rules it was filled with, nil before it was.
	of                    *accounts.Rules
	length, expires, whom kit.Select
	tries, lock           kit.Select
	second, stay, idle    kit.Select
	known, secondToo      widget.Bool
	save, back            widget.Clickable
	saving                bool
	failed                string
}

// What there is to choose from. A value that is none of them, which the command line or a
// newer window set, is offered with them.
var (
	ruleLengths = []int{12, 14, 15, 16, 20, 24}
	ruleExpires = []int{90, 180, 365, 730}
	ruleTries   = []int{3, 5, 10, 20, 50, 100}
	ruleLocks   = []int{5, 15, 30, 60, 240, 0}
	ruleStays   = []int{1, 7, 14, 30, 60, 90}
	ruleIdles   = []int{0, 5, 10, 15, 30, 60, 240}
	ruleWho     = []accounts.Who{accounts.OfNobody, accounts.OfAdmins, accounts.OfAll}
	whoNames    = map[accounts.Who]message{
		accounts.OfNobody: {key: "native.server.rules.nobody"},
		accounts.OfAdmins: {key: "native.server.rules.admins"},
		accounts.OfAll:    {key: "native.server.rules.everybody"},
	}
)

// with has a value among those there are to choose from.
func with(list []int, is int) []int {
	if slices.Contains(list, is) {
		return list
	}
	return append(slices.Clone(list), is)
}

func (f *rulesForm) fill(r accounts.Rules) {
	f.of = &r
	at := func(s *kit.Select, list []int, is int) { s.Selected = slices.Index(with(list, is), is) }
	at(&f.length, ruleLengths, r.Length)
	at(&f.expires, ruleExpires, r.Expires)
	at(&f.tries, ruleTries, r.Tries)
	at(&f.lock, ruleLocks, r.LockMinutes)
	at(&f.stay, ruleStays, r.StayDays)
	at(&f.idle, ruleIdles, r.IdleMinutes)
	f.whom.Selected, f.second.Selected = max(0, slices.Index(ruleWho, r.Of)), max(0, slices.Index(ruleWho, r.Second))
	f.known.Value, f.secondToo.Value = r.Known, r.SecondToo
}

// rules are what the form says.
func (f *rulesForm) rules() accounts.Rules {
	is := func(s *kit.Select, list []int, was int) int { return with(list, was)[s.Selected] }
	return accounts.Rules{
		Length: is(&f.length, ruleLengths, f.of.Length), Expires: is(&f.expires, ruleExpires, f.of.Expires), Of: ruleWho[f.whom.Selected],
		Tries: is(&f.tries, ruleTries, f.of.Tries), LockMinutes: is(&f.lock, ruleLocks, f.of.LockMinutes),
		Second: ruleWho[f.second.Selected], Known: f.known.Value, SecondToo: f.secondToo.Value,
		StayDays: is(&f.stay, ruleStays, f.of.StayDays), IdleMinutes: is(&f.idle, ruleIdles, f.of.IdleMinutes),
	}
}

func (u *ui) updateRules(gtx C) {
	f := &u.settings.server
	r := &f.signIn
	if f.rules == nil {
		return
	}
	if r.of == nil {
		r.fill(*f.rules)
	}
	if r.back.Clicked(gtx) {
		r.fill(*r.of)
	}
	if !r.save.Clicked(gtx) || r.saving {
		return
	}
	was, is := *r.of, r.rules()
	if was == is {
		return
	}
	r.saving, r.failed = true, ""
	gen, src := f.gen, u.app
	u.surely(func() error { return src.SetSignInRules(was, is) }, func(err error) {
		if f.gen != gen {
			return
		}
		if r.saving = false; err != nil {
			r.failed = sentence(u.reason(err))
			return
		}
		f.rules = &is
		r.fill(is)
	})
}

func (u *ui) rulesPage(gtx C) D {
	f := &u.settings.server
	r := &f.signIn
	th, tr := u.th, u.tr
	if r.of == nil {
		return u.sub(tr.T("common.loading"))(gtx)
	}
	off := r.saving || u.away()
	who := make([]string, len(ruleWho))
	for i, w := range ruleWho {
		who[i] = u.say(whoNames[w])
	}
	expires := slices.Clone(who)
	expires[0] = tr.T("native.server.rules.nobodys") // which nobody would do by themselves
	counted := func(list []int, is int, say func(int) string) []string {
		list = with(list, is)
		out := make([]string, len(list))
		for i, n := range list {
			out[i] = say(n)
		}
		return out
	}
	choice := func(label string, s *kit.Select, names []string) layout.Widget {
		return func(gtx C) D { return u.labelled(gtx, label, th.Select(s, names...).Wide(230).Off(off).Layout) }
	}
	days := func(n int) string { return tr.T("native.server.rules.days", "count", n) }
	minutes := func(n int) string {
		if n%60 == 0 && n > 0 {
			return tr.T("native.server.rules.hours", "count", n/60)
		}
		return tr.T("native.server.rules.minutes", "count", n)
	}
	orNever := func(zero string) func(int) string {
		return func(n int) string {
			if n == 0 {
				return zero
			}
			return minutes(n)
		}
	}
	side := func(list ...layout.Widget) layout.Widget {
		return func(gtx C) D { return u.formGrid(gtx, list...) }
	}
	is := r.rules()
	var warn []layout.Widget
	if (is.Second != r.of.Second || is.SecondToo && !r.of.SecondToo) && is.Second != accounts.OfNobody {
		warn = append(warn, u.note(tr.T("native.server.rules.secondWarn"), true))
	}
	return u.rows(gtx, 24,
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.rules.second"), tr.T("native.server.rules.secondHint"),
				append([]layout.Widget{choice(tr.T("native.server.rules.secondOf"), &r.second, who),
					func(gtx C) D {
						return u.rows(gtx, 4, th.Checkbox(&r.secondToo, tr.T("native.server.rules.secondToo")).Off(off || is.Second == accounts.OfNobody).Layout,
							func(gtx C) D {
								return layout.Inset{Left: 26}.Layout(gtx, u.sub(tr.T("native.server.rules.secondTooHint")))
							})
					}}, warn...)...)
		},
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.rules.known"), tr.T("native.server.rules.knownHint"),
				th.Checkbox(&r.known, tr.T("native.server.rules.knownBox")).Off(off).Layout)
		},
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.rules.passwords"), tr.T("native.server.rules.passwordsHint"),
				side(choice(tr.T("native.server.rules.length"), &r.length, counted(ruleLengths, r.of.Length, func(n int) string { return tr.T("native.server.rules.characters", "count", n) }))),
				side(choice(tr.T("native.server.rules.expiresOf"), &r.whom, expires), choice(tr.T("native.server.rules.expires"), &r.expires, counted(ruleExpires, r.of.Expires, days))))
		},
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.rules.tries"), tr.T("native.server.rules.triesHint"),
				side(choice(tr.T("native.server.rules.triesAfter"), &r.tries, counted(ruleTries, r.of.Tries, func(n int) string { return tr.T("native.server.rules.triesCount", "count", n) })),
					choice(tr.T("native.server.rules.lockFor"), &r.lock, counted(ruleLocks, r.of.LockMinutes, orNever(tr.T("native.server.rules.untilOpened"))))))
		},
		func(gtx C) D {
			return u.block(gtx, tr.T("native.server.rules.stay"), tr.T("native.server.rules.stayHint"),
				side(choice(tr.T("native.server.rules.stayFor"), &r.stay, counted(ruleStays, r.of.StayDays, days)),
					choice(tr.T("native.server.rules.idle"), &r.idle, counted(ruleIdles, r.of.IdleMinutes, orNever(tr.T("native.server.rules.never"))))))
		},
		func(gtx C) D {
			return u.rows(gtx, 10, u.problemLine(problem{text: r.failed, bad: true}), func(gtx C) D {
				same := is == *r.of
				return kit.Flow(gtx, 10, th.Button(&r.back, kit.Secondary, tr.T("native.server.rules.asTheyWere")).Off(off || same).Layout,
					th.Button(&r.save, kit.Primary, tr.T("native.server.rules.apply")).Off(off || same).Layout)
			})
		})
}
