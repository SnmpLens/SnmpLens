package native

import (
	"slices"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// rightsForm is what somebody may do, as a form: an account's, or what a group of a directory
// gives (accountsview.go, directoryview.go).
type rightsForm struct {
	role          kit.Choice
	writes, agent widget.Bool
	mibs, always  widget.Bool // always is what an administrator may anyway
	// some says that they see the groups ticked and not the others.
	some   kit.Choice
	groups []app.TargetGroup
	ticked map[string]*widget.Bool
}

func (f *rightsForm) fill(r accounts.Rights, groups []app.TargetGroup) {
	f.groups, f.ticked = slices.Clone(groups), map[string]*widget.Bool{}
	f.role.Selected = max(0, slices.Index(accounts.Roles, r.Role))
	f.writes.Value, f.agent.Value, f.mibs.Value, f.always.Value = r.Writes, r.Agent, r.Mibs, true
	if len(r.Groups) > 0 {
		f.some.Selected = 1
	}
	for _, id := range r.Groups {
		if !slices.ContainsFunc(f.groups, func(g app.TargetGroup) bool { return g.ID == id }) {
			// One that is no more: they see nothing by it, and it is shown so that
			// taking it away is somebody's choice.
			f.groups = append(f.groups, app.TargetGroup{ID: id, Name: id})
		}
	}
	for _, g := range f.groups {
		f.ticked[g.ID] = &widget.Bool{Value: slices.Contains(r.Groups, g.ID)}
	}
}

func (f *rightsForm) isRole() accounts.Role { return accounts.Roles[f.role.Selected] }

// rights are what the form says.
func (f *rightsForm) rights() accounts.Rights {
	r := accounts.Rights{Role: f.isRole(), Writes: f.writes.Value, Mibs: f.mibs.Value, Agent: f.agent.Value}
	if r.Role != accounts.Admin && f.some.Selected == 1 {
		for _, g := range f.groups {
			if f.ticked[g.ID].Value {
				r.Groups = append(r.Groups, g.ID)
			}
		}
	}
	return r
}

// problem is what is wrong with it.
func (f *rightsForm) problem() message {
	if r := f.rights(); f.some.Selected == 1 && r.Role != accounts.Admin && len(r.Groups) == 0 {
		return message{key: "native.server.noGroup"}
	}
	return message{}
}

func (f *rightsForm) update(gtx C) {
	f.role.Update(gtx)
	f.some.Update(gtx)
}

// rightsFields are its fields, off for what is only shown: what one person may do, or
// whoever is in a group.
func (u *ui) rightsFields(f *rightsForm, wrong problem, ofGroup, off bool) []layout.Widget {
	th, tr := u.th, u.tr
	box := func(b *widget.Bool, label, hint string, off bool) layout.Widget {
		return func(gtx C) D {
			return u.rows(gtx, 4, th.Checkbox(b, label).Off(off).Layout,
				func(gtx C) D { return layout.Inset{Left: 26}.Layout(gtx, u.sub(hint)) })
		}
	}
	may, sees := tr.T("native.server.role"), tr.T("native.server.seesWhat")
	if ofGroup {
		may, sees = tr.T("native.server.directory.theyMay"), tr.T("native.server.directory.theySee")
	}
	admin := f.isRole() == accounts.Admin
	mibs := &f.mibs
	if admin {
		mibs = &f.always
	}
	rows := []layout.Widget{
		func(gtx C) D {
			names := make([]string, len(accounts.Roles))
			for i, r := range accounts.Roles {
				names[i] = u.say(roleNames[r])
			}
			return u.labelled(gtx, may, func(gtx C) D {
				return u.rows(gtx, 6, th.Segmented(&f.role, names...).Stretched().Off(off).Layout, u.sub(u.say(roleHints[f.isRole()])))
			})
		},
		box(&f.writes, tr.T("native.server.mayWrite"), tr.T("native.server.mayWriteHint"), off),
		box(mibs, tr.T("native.server.mayMibs"), tr.T("native.server.mayMibsHint"), off || admin),
		box(&f.agent, tr.T("native.server.mayAgent"), tr.T("native.server.mayAgentHint"), off),
	}
	if admin {
		return rows
	}
	return append(rows, func(gtx C) D {
		return u.labelled(gtx, sees, func(gtx C) D {
			rows := []layout.Widget{th.Segmented(&f.some, tr.T("native.server.everyTarget"), tr.T("native.server.someGroups")).Off(off).Layout}
			if f.some.Selected == 1 {
				boxes := make([]func(C) D, len(f.groups))
				for i, g := range f.groups {
					boxes[i] = th.Checkbox(f.ticked[g.ID], g.Name).Off(off).Layout
				}
				rows = append(rows, func(gtx C) D { return kit.Flow(gtx, 16, boxes...) }, u.problemLine(wrong), u.sub(tr.T("native.server.groupsHint")))
			}
			return u.rows(gtx, 10, rows...)
		})
	})
}

// rightsTags are what somebody may do in a few words.
func (u *ui) rightsTags(r accounts.Rights) []func(C) D {
	th := u.th
	tag := func(s string) func(C) D { return func(gtx C) D { return th.Tag(gtx, th.C.Accent, s) } }
	tags := []func(C) D{tag(u.say(roleWords[r.Role]))}
	if r.Writes {
		tags = append(tags, func(gtx C) D { return th.Tag(gtx, th.C.Warn, "SET") })
	}
	if r.Mibs && r.Role != accounts.Admin {
		tags = append(tags, tag("MIB"))
	}
	if r.Agent {
		tags = append(tags, tag(u.tr.T("native.server.agentTag")))
	}
	return tags
}
