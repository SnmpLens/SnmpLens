package native

import (
	"strconv"

	"gioui.org/layout"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
)

// The editor's tabs, as SimulatorModal.svelte draws them.

// simProblemKeys are the problems deviceProblems names, by their key under
// simulator.problem.
var simProblemKeys = map[string]string{
	"nameRequired": "simulator.problem.nameRequired", "port": "simulator.problem.port",
	"versionRequired": "simulator.problem.versionRequired", "communityRequired": "simulator.problem.communityRequired",
	"userRequired": "simulator.problem.userRequired", "passphraseShort": "simulator.problem.passphraseShort",
	"userDuplicate": "simulator.problem.userDuplicate", "hostRequired": "simulator.problem.hostRequired",
	"trapUser": "simulator.problem.trapUser", "trapNeedsV3": "simulator.problem.trapNeedsV3",
	"engineId": "simulator.problem.engineId", "every": "simulator.problem.every",
	"writeSameAsRead": "simulator.problem.writeSameAsRead", "paramRange": "simulator.problem.paramRange",
	"overrideOid": "simulator.problem.overrideOid", "overrideAgent": "simulator.problem.overrideAgent",
	"overrideDuplicate": "simulator.problem.overrideDuplicate", "overrideNumber": "simulator.problem.overrideNumber",
}

// problemAt is the problem shown at a field, said in the window's language.
func (u *ui) problemAt(at string, args ...any) layout.Widget {
	e := u.sim.editor
	return func(gtx C) D {
		p, ok := e.problems[at]
		if !ok {
			return D{}
		}
		return u.th.Label(12, u.th.C.Bad, u.tr.T(simProblemKeys[p], args...)).Wrapped(4).Layout(gtx)
	}
}

// withProblem is a field and its problem under it.
func (u *ui) withProblem(w layout.Widget, at string, args ...any) layout.Widget {
	return func(gtx C) D { return u.rows(gtx, 4, w, u.problemAt(at, args...)) }
}

func (u *ui) simEditorBody(gtx C) D {
	e := u.sim.editor
	th, tr := u.th, u.tr
	c := th.C
	flagged := e.problems.tabs()
	tabs := make([]kit.Tab, len(simTabs))
	for i, t := range simTabs {
		tabs[i] = kit.Tab{Label: tr.T(t.key)}
		if flagged[t.id] {
			tabs[i].Badge, tabs[i].BadgeState = "!", kit.StateBad
		}
	}
	title := tr.T("simulator.newTitle")
	if e.id != "" {
		title = tr.T("simulator.editTitle")
	}
	var parts []layout.Widget
	switch e.tabID() {
	case "identity":
		parts = u.simIdentity()
	case "access":
		parts = u.simAccess()
	case "traps":
		parts = u.simTraps()
	case "data":
		parts = u.simData()
	case "faults":
		parts = u.simFaultsTab()
	}
	head := []layout.Widget{
		th.Label(16, c.Text, title).Bold().Layout,
		th.Tabs(&e.tab, tabs).Layout,
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 20, Right: 20, Top: 12, Bottom: 4}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 10, head...) })
		}),
		layout.Flexed(1, func(gtx C) D {
			return material.List(th.Material(), &e.list).Layout(gtx, len(parts), func(gtx C, i int) D {
				return layout.Inset{Left: 20, Right: 20, Top: 8, Bottom: 8}.Layout(gtx, parts[i])
			})
		}),
	)
}

func (u *ui) simEditorActions(gtx C) D {
	e := u.sim.editor
	th, tr := u.th, u.tr
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			if e.saveErr == "" {
				return D{Size: gtx.Constraints.Min}
			}
			return th.Label(12, th.C.Bad, e.saveErr).Wrapped(3).Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&e.save, kit.Primary, tr.T("common.save")).Off(e.saving || len(e.problems) > 0).Layout),
	)
}

func (u *ui) sectionTitle(s string) layout.Widget {
	return u.th.Label(14, u.th.C.Text, s).Bold().Layout
}

func (u *ui) simIdentity() []layout.Widget {
	e := u.sim.editor
	th, tr := u.th, u.tr
	c := th.C
	var parts []layout.Widget
	if e.id == "" {
		parts = append(parts, u.pickerView)
	} else {
		m := u.modelOf(e.model)
		category := "other"
		if m != nil {
			category = m.Category
		}
		parts = append(parts, u.sectionTitle(tr.T("simulator.field.model")), func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.modelIcon(gtx, category, e.model, 34) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(14, c.Text, u.modelName(m, e.model)).Medium().Layout),
			)
		})
	}
	parts = append(parts,
		func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("simulator.field.name"), u.withProblem(th.Field(&e.name, "").Layout, "name"), ""),
				func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						layout.Flexed(2, u.fld(tr.T("simulator.field.address"), th.Field(&e.address, "").Code().Layout, "")),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, u.fld(tr.T("simulator.field.port"), u.withProblem(th.Field(&e.port, "").Code().Layout, "port"), "")),
					)
				},
			)
		},
		u.iconNote("shield-check", tr.T("simulator.loopbackHint")),
		func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("simulator.field.location"), th.Field(&e.location, tr.T("simulator.field.modelDefault")).Layout, ""),
				u.fld(tr.T("simulator.field.contact"), th.Field(&e.contact, tr.T("simulator.field.modelDefault")).Layout, ""),
			)
		},
		th.Checkbox(&e.autoStart, tr.T("simulator.field.autoStart")).Layout,
	)
	if e.id != "" && e.engineID != "" {
		parts = append(parts, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(th.Label(12, c.Muted, tr.T("simulator.field.engineId")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Code(12, c.Text, e.engineID).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Label(12, c.Muted, tr.T("simulator.engineBoots", "count", e.engineBoots)).Layout),
			)
		}, u.iconNote("key-round", tr.T("simulator.engineHint")))
	}
	return parts
}

func (u *ui) simAccess() []layout.Widget {
	e := u.sim.editor
	th, tr := u.th, u.tr
	versions := make([]func(C) D, len(simVersions))
	for i, v := range simVersions {
		versions[i] = th.Checkbox(&e.versions[i], v).Layout
	}
	parts := []layout.Widget{
		u.fld(tr.T("simulator.field.versions"), u.withProblem(func(gtx C) D { return kit.Flow(gtx, 16, versions...) }, "versions"), ""),
	}
	if e.versions[0].Value || e.versions[1].Value {
		parts = append(parts, func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("simulator.field.community"), u.withProblem(th.Field(&e.community, "").Layout, "community"), ""),
				u.fld(tr.T("simulator.field.writeCommunity"),
					u.withProblem(th.Field(&e.writeComm, tr.T("simulator.field.writeCommunityNone")).Layout, "writeCommunity"), ""),
			)
		})
	}
	if e.versions[2].Value {
		parts = append(parts, u.sectionTitle(tr.T("simulator.field.v3")))
		for i, f := range e.users {
			at := "users." + strconv.Itoa(i) + "."
			probs := map[string]problem{}
			for _, field := range []string{"user", "authPass", "privPass"} {
				if p, ok := e.problems[at+field]; ok {
					probs[field] = problem{text: tr.T(simProblemKeys[p]), bad: true}
				}
			}
			n, many := i+1, len(e.users) > 1
			parts = append(parts, func(gtx C) D {
				return th.Card(gtx, 12, func(gtx C) D {
					return u.rows(gtx, 10,
						func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, th.Label(13, th.C.Text, tr.T("simulator.userN", "n", n)).Medium().Layout),
								layout.Rigid(func(gtx C) D {
									if !many {
										return D{}
									}
									return th.IconButton(&f.remove, "trash-2").Layout(gtx)
								}),
							)
						},
						func(gtx C) D { return u.usmLayout(gtx, &f.usm, probs) },
						th.Checkbox(&f.write, tr.T("simulator.field.userWrite")).Layout,
					)
				})
			})
		}
		parts = append(parts,
			u.problemAt("noUser"),
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Button(&e.addUser, kit.Tertiary, tr.T("simulator.addUser")).WithIcon("plus").Smaller().Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, func(gtx C) D {
						if len(e.users) < 2 {
							return D{}
						}
						return th.Label(12, th.C.Muted, tr.T("simulator.firstUserTarget")).Wrapped(3).Layout(gtx)
					}),
				)
			},
		)
	}
	parts = append(parts, u.iconNote("pencil", tr.T("simulator.writeHint")))
	return parts
}

func (u *ui) simTraps() []layout.Widget {
	e := u.sim.editor
	th, tr := u.th, u.tr
	c := th.C
	names := e.userNames()
	parts := []layout.Widget{u.iconNote("radio", tr.T("simulator.traps.hint"))}
	for i, t := range e.dests {
		at := "destinations." + strconv.Itoa(i) + "."
		n := i + 1
		v := simVersions[t.version.Selected]
		parts = append(parts, func(gtx C) D {
			return th.Card(gtx, 12, func(gtx C) D {
				var who layout.Widget
				if v == "v3" {
					who = u.fld(tr.T("simulator.traps.user"), u.withProblem(th.Select(&t.user, names...).Layout, at+"user"), "")
				} else {
					who = u.fld(tr.T("simulator.traps.community"), u.withProblem(th.Field(&t.community, "").Layout, at+"community"), "")
				}
				rows := []layout.Widget{
					func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, th.Label(13, c.Text, tr.T("simulator.traps.destinationN", "n", n)).Medium().Layout),
							layout.Rigid(th.IconButton(&t.remove, "trash-2").Layout),
						)
					},
					func(gtx C) D {
						return layout.Flex{}.Layout(gtx,
							layout.Flexed(3, u.fld(tr.T("simulator.traps.host"), u.withProblem(th.Field(&t.host, "").Code().Layout, at+"host"), "")),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Flexed(1.4, u.fld(tr.T("simulator.traps.port"), u.withProblem(th.Field(&t.port, "").Code().Layout, at+"port"), "")),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Flexed(1.4, u.fld(tr.T("simulator.traps.version"), th.Select(&t.version, simVersions...).Layout, "")),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Flexed(3, who),
						)
					},
					func(gtx C) D {
						if v == "v1" {
							return layout.Flex{}.Layout(gtx, layout.Rigid(func(gtx C) D {
								gtx = gtx.Disabled()
								return th.Checkbox(&t.inform, tr.T("simulator.traps.inform")).Layout(gtx)
							}))
						}
						return th.Checkbox(&t.inform, tr.T("simulator.traps.inform")).Layout(gtx)
					},
				}
				if v == "v3" && t.inform.Value {
					rows = append(rows, u.fld(tr.T("simulator.traps.engineId"), func(gtx C) D {
						return u.rows(gtx, 4,
							func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(1, th.Field(&t.engineID, tr.T("simulator.traps.engineIdPlaceholder")).Code().Layout),
									layout.Rigid(layout.Spacer{Width: 8}.Layout),
									layout.Rigid(th.Button(&t.useListener, kit.Tertiary, tr.T("simulator.traps.useListener")).Smaller().Layout),
								)
							},
							u.sub(tr.T("simulator.traps.engineIdHint")),
							u.problemAt(at+"engineId"),
						)
					}, ""))
				}
				return u.rows(gtx, 10, rows...)
			})
		})
	}
	parts = append(parts, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Button(&e.addDest, kit.Tertiary, tr.T("simulator.traps.addDestination")).WithIcon("plus").Smaller().
				Off(len(e.dests) >= simMaxDests).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Label(12, c.Muted, tr.T("simulator.traps.newDestinationNote")).Wrapped(3).Layout),
		)
	})
	if len(e.dests) == 0 {
		return parts
	}
	parts = append(parts,
		th.Checkbox(&e.onStart, tr.T("simulator.traps.onStart")).Layout,
		th.Checkbox(&e.onAuthFail, tr.T("simulator.traps.onAuthFailure")).Layout,
	)
	notes := notificationsOf(u.sim.models, e.model)
	opts := []string{tr.T("simulator.traps.any")}
	for _, n := range notes {
		opts = append(opts, n.Name)
	}
	for i, s := range e.schedules {
		at := "schedules." + strconv.Itoa(i) + ".every"
		parts = append(parts, func(gtx C) D {
			return u.rows(gtx, 4,
				func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Select(&s.notification, opts...).Wide(200).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Label(13, c.TextLight, tr.T("simulator.traps.every")).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Field(&s.every, "").Wide(80).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Label(13, c.TextLight, tr.T("simulator.traps.seconds")).Layout),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, th.Checkbox(&s.irregular, tr.T("simulator.traps.irregular")).Layout),
						layout.Rigid(th.IconButton(&s.remove, "trash-2").Layout),
					)
				},
				u.problemAt(at),
			)
		})
	}
	parts = append(parts, th.Button(&e.addSchedule, kit.Tertiary, tr.T("simulator.traps.addSchedule")).WithIcon("plus").Smaller().
		Off(len(e.schedules) >= simMaxSchedules).Layout)
	return parts
}

func (u *ui) simData() []layout.Widget {
	e := u.sim.editor
	th, tr := u.th, u.tr
	c := th.C
	var parts []layout.Widget
	m := u.modelOf(e.model)
	if m != nil && len(m.Params) > 0 {
		parts = append(parts, u.sectionTitle(tr.T("simulator.data.params")))
		var cells []layout.Widget
		for _, p := range m.Params {
			ed := e.param(p.Name)
			cells = append(cells, u.fld(u.paramName(p.Name), func(gtx C) D {
				return u.rows(gtx, 4,
					th.Field(ed, strconv.Itoa(p.Default)).Wide(120).Layout,
					u.sub(tr.T("simulator.data.range", "min", p.Min, "max", p.Max, "default", p.Default)),
					u.problemAt("params."+p.Name, "min", p.Min, "max", p.Max),
				)
			}, ""))
		}
		parts = append(parts, func(gtx C) D { return u.formGrid(gtx, cells...) })
	}
	parts = append(parts, u.sectionTitle(tr.T("simulator.data.overrides")), u.iconNote("pencil", tr.T("simulator.data.overridesHint")))
	for i, o := range e.overrides {
		at := "overrides." + strconv.Itoa(i) + "."
		parts = append(parts, func(gtx C) D {
			return u.rows(gtx, 4,
				func(gtx C) D {
					children := []layout.FlexChild{
						layout.Flexed(2, th.Field(&o.oid, "1.3.6.1.2.1.1.1.0").Code().Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Select(&o.typ, simOverrideTypes...).Wide(150).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(2, th.Field(&o.value, "").Code().Layout),
					}
					if simOverrideTypes[o.typ.Selected] == "OctetString" {
						children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(th.Checkbox(&o.hex, "hex").Layout))
					}
					children = append(children, layout.Rigid(layout.Spacer{Width: 4}.Layout),
						layout.Rigid(th.IconButton(&o.remove, "trash-2").Layout))
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
				},
				u.problemAt(at+"oid"),
				u.problemAt(at+"value"),
			)
		})
	}
	parts = append(parts,
		th.Button(&e.addOverride, kit.Tertiary, tr.T("simulator.data.addOverride")).WithIcon("plus").Smaller().
			Off(len(e.overrides) >= simMaxOverrides).Layout,
		u.sectionTitle(tr.T("simulator.data.preview")),
		u.sub(tr.T("simulator.data.previewHint")),
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Field(&e.previewFilter, tr.T("simulator.data.filterPlaceholder")).Code().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Checkbox(&e.previewDynamic, tr.T("simulator.data.dynamicOnly")).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.IconButton(&e.previewRefresh, "refresh-cw").Off(e.previewBusy).Layout),
				layout.Rigid(func(gtx C) D {
					if e.preview == nil {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, th.Label(12, c.Muted,
						tr.T("simulator.data.previewCount", "shown", len(e.preview.Rows), "total", e.preview.Total)).Layout)
				}),
			)
		},
	)
	if e.previewErr != "" {
		parts = append(parts, th.Label(12, c.Bad, e.previewErr).Wrapped(4).Layout)
	}
	switch {
	case e.preview != nil && len(e.preview.Rows) > 0:
		parts = append(parts, u.previewTable)
	case e.preview != nil:
		parts = append(parts, th.Label(13, c.Muted, tr.T("simulator.data.previewEmpty")).Layout)
	}
	return parts
}

// simBehaviourKeys are the behaviours a preview row may have.
var simBehaviourKeys = map[string]string{
	"static": "simulator.data.behaviour.static", "counter": "simulator.data.behaviour.counter",
	"gauge": "simulator.data.behaviour.gauge", "uptime": "simulator.data.behaviour.uptime",
	"clock": "simulator.data.behaviour.clock", "derived": "simulator.data.behaviour.derived",
}

func (u *ui) previewTable(gtx C) D {
	e := u.sim.editor
	th, tr := u.th, u.tr
	rows := e.preview.Rows
	gtx.Constraints.Max.Y = gtx.Dp(340)
	gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
	return th.Table(&e.previewTable, kit.TableModel{
		Columns: []kit.TableColumn{
			{Title: tr.T("simulator.data.column.oid"), Width: 160, Grow: 1, Mono: true},
			{Title: tr.T("simulator.data.column.name"), Width: 160, Grow: 1},
			{Title: tr.T("simulator.data.column.type"), Width: 100},
			{Title: tr.T("simulator.data.column.behaviour"), Width: 90},
			{Title: tr.T("simulator.data.column.value"), Width: 170, Grow: 1, Mono: true},
		},
		Rows: len(rows), Version: e.previewVersion,
		Key: func(i int) any { return rows[i].OID },
		Text: func(i, col int) string {
			r := rows[i]
			switch col {
			case 0:
				return r.OID
			case 1:
				return r.Name
			case 2:
				return r.Type
			case 3:
				if k, ok := simBehaviourKeys[r.Behaviour]; ok {
					return tr.T(k)
				}
				return r.Behaviour
			}
			return r.Value
		},
	}).Layout(gtx)
}

func (u *ui) simFaultsTab() []layout.Widget {
	d := &u.sim
	e := d.editor
	if _, ok := d.device(e.id); !ok {
		return []layout.Widget{u.iconNote("zap", u.tr.T("simulator.faults.saveFirst"))}
	}
	return []layout.Widget{func(gtx C) D { return u.faultsLayout(gtx, &e.faults, d.busy[e.id], false) }}
}
