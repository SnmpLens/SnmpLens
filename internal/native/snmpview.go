package native

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// snmpSection draws the section, in SnmpSettings.svelte's order.
func (u *ui) snmpSection(gtx C, f frame) D {
	s := &u.settings.snmp
	th := u.th
	if !s.read {
		return th.Label(13, th.C.Muted, "…").Layout(gtx)
	}
	if s.locked != nil {
		return u.credBanner(gtx)
	}
	return u.rows(gtx, 22,
		u.credBanner,
		u.versionsBlock(f),
		u.snmpDefaults,
		u.profileList,
		u.snmpTestBlock,
	)
}

// credBanner says, where the credentials are typed, what they are sealed
// with — naming the backend rather than saying "encrypted", since what that
// buys differs per platform — or that they cannot be.
func (u *ui) credBanner(gtx C) D {
	s := &u.settings.snmp
	th, tr := u.th, u.tr
	state, glyph, text := kit.StateGood, "shield-check", tr.T("settings.snmp.credStored", "backend", s.key.Backend)
	if u.team.now.Joined {
		text = tr.T("native.snmp.sealedThere", "backend", s.key.Backend)
	}
	switch {
	case !s.key.Available:
		state, glyph, text = kit.StateWarn, "triangle-alert", tr.T("settings.snmp.credNoStore")
	case s.locked != nil:
		state, glyph, text = kit.StateBad, "circle-x", tr.T("settings.snmp.credLocked", "backend", s.key.Backend)
	case s.key.Backend == "":
		return D{}
	}
	col := th.C.Kind(state)
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 1, Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 14, col) })
			}),
			layout.Flexed(1, th.Label(12, th.C.Text, text).Wrapped(6).Layout),
		)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Wash(col, 0.14), r, gtx.Dp(6))
	kit.Fill(gtx, col, image.Rect(0, 0, gtx.Dp(3), dims.Size.Y), 0)
	call.Add(gtx.Ops)
	return dims
}

// snmpDefaults is the default identifiers: the community, and the SNMPv3
// user with whether the trap listener hears it.
func (u *ui) snmpDefaults(gtx C) D {
	s := &u.settings.snmp
	th, tr := u.th, u.tr
	return u.block(gtx, tr.T("profiles.defaultTitle"), tr.T("profiles.defaultHint"),
		func(gtx C) D {
			return th.Section(gtx, tr.T("settings.snmp.v1v2cTitle"), "", func(gtx C) D {
				u.anon.anonMask(&s.community.Editor)
				return u.labelled(gtx, tr.T("settings.snmp.community"), u.credentialField(&s.community, "").Layout)
			})
		},
		func(gtx C) D {
			return th.Section(gtx, tr.T("settings.snmp.v3Title"), "", func(gtx C) D {
				return u.rows(gtx, 14,
					func(gtx C) D { return u.usmLayout(gtx, &s.v3, nil) },
					u.acceptTraps(&s.acceptDef, tr.T("profiles.acceptTrapsDefaultHint")),
				)
			})
		},
	)
}

// acceptTraps is TrapAcceptToggle.svelte: the box, and what unticking it
// means here.
func (u *ui) acceptTraps(b *widget.Bool, hint string) layout.Widget {
	return func(gtx C) D {
		return u.rows(gtx, 2,
			u.th.Checkbox(b, u.tr.T("profiles.acceptTraps")).Layout,
			func(gtx C) D {
				return layout.Inset{Left: 26}.Layout(gtx, u.sub(hint))
			},
		)
	}
}

// usmLayout is UsmFields.svelte: two columns, a protocol and its passphrase
// faded while the security level does not use them, and the context across.
func (u *ui) usmLayout(gtx C, f *usmFields, probs map[string]problem) D {
	th, tr := u.th, u.tr
	// A user name is an identifier as a community is: hidden with it.
	u.anon.anonMask(&f.user)
	level := app.SecLevels[f.level.Selected]
	noAuth, noPriv := !app.UsesAuth(level), !app.UsesPriv(level)
	cell := func(label string, w layout.Widget, field string) layout.Widget {
		return func(gtx C) D {
			return u.labelled(gtx, label, func(gtx C) D {
				return u.rows(gtx, 4, w, u.problemLine(probs[field]))
			})
		}
	}
	return u.rows(gtx, 15,
		func(gtx C) D {
			return u.formGrid(gtx,
				cell(tr.T("settings.snmp.username"), th.Field(&f.user, "").Layout, "user"),
				cell(tr.T("settings.snmp.securityLevel"), th.Select(&f.level, app.SecLevels...).Layout, ""),
				cell(tr.T("settings.snmp.authProtocol"), th.Select(&f.auth, labelsOf(app.AuthProtocols)...).Off(noAuth).Layout, "authProto"),
				cell(tr.T("settings.snmp.authPassword"), u.credentialField(&f.authPass, "").Off(noAuth).Layout, "authPass"),
				cell(tr.T("settings.snmp.privProtocol"), th.Select(&f.priv, labelsOf(app.PrivProtocols)...).Off(noPriv).Layout, "privProto"),
				cell(tr.T("settings.snmp.privPassword"), u.credentialField(&f.privPass, "").Off(noPriv).Layout, "privPass"),
			)
		},
		cell(tr.T("settings.snmp.contextName"), th.Field(&f.context, tr.T("settings.snmp.contextPlaceholder")).Layout, ""),
	)
}

// problemLine is a field's message: an error in the error colour, a warning
// in the warning one.
func (u *ui) problemLine(p problem) layout.Widget {
	return func(gtx C) D {
		if p.text == "" {
			return D{}
		}
		col := u.th.C.Warn
		if p.bad {
			col = u.th.C.Bad
		}
		return u.th.Label(12, col, p.text).Wrapped(4).Layout(gtx)
	}
}

// profileList is the credential profiles: a row each, and the two ways to
// add one.
func (u *ui) profileList(gtx C) D {
	s := &u.settings.snmp
	th, tr := u.th, u.tr
	rows := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "key-round", 15, th.C.Text) })
				}),
				layout.Flexed(1, th.Label(15, th.C.Text, tr.T("profiles.title")).Medium().Layout),
				layout.Rigid(func(gtx C) D {
					return kit.Flow(gtx, 8,
						th.Button(&s.addCommunity, kit.Secondary, "+ "+tr.T("profiles.addCommunity")).Smaller().Layout,
						th.Button(&s.addUsm, kit.Secondary, "+ "+tr.T("profiles.addUsm")).Smaller().Layout,
					)
				}),
			)
		},
		u.sub(tr.T("profiles.hint")),
	}
	if len(s.profiles) == 0 {
		rows = append(rows, th.Label(13, th.C.Muted, tr.T("profiles.empty")).Wrapped(4).Layout)
	}
	for _, r := range s.profiles {
		rows = append(rows, func(gtx C) D { return u.profileRowView(gtx, r) })
	}
	return u.rows(gtx, 8, rows...)
}

// summary is a profile in a few words: whether it has a community, or its
// user, level and protocols.
func (u *ui) summary(p app.CredentialProfile) string {
	if p.Version != "v3" {
		if p.Community != "" {
			return u.tr.T("profiles.summaryCommunity")
		}
		return u.tr.T("profiles.summaryNoCommunity")
	}
	parts := []string{}
	for _, s := range []string{u.anon.shownSecret(p.V3.User), p.V3.SecLevel} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if app.UsesAuth(p.V3.SecLevel) {
		parts = append(parts, protocolLabels[p.V3.AuthProto])
	}
	if app.UsesPriv(p.V3.SecLevel) {
		parts = append(parts, protocolLabels[p.V3.PrivProto])
	}
	return strings.Join(parts, " · ")
}

// weak says whether a profile uses MD5 or DES.
func weak(p app.CredentialProfile) bool {
	v := p.V3
	return p.Version == "v3" && ((app.UsesAuth(v.SecLevel) && v.AuthProto == "MD5") || (app.UsesPriv(v.SecLevel) && v.PrivProto == "DES"))
}

func (u *ui) profileRowView(gtx C, r *profileRow) D {
	s := &u.settings.snmp
	th, tr := u.th, u.tr
	used := len(s.usage(r.p.ID))
	return th.Card(gtx, 10, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		line := func(gtx C) D {
			version := th.C.Muted
			if r.p.Version == "v3" {
				version = th.C.Accent
			}
			off := s.versionsOff().Has(r.p.Version)
			usage, usageCol := tr.T("profiles.unused"), th.C.Muted
			if used > 0 {
				usage, usageCol = tr.T("profiles.usedBy", "count", used), th.C.TextLight
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return th.Tag(gtx, version, r.p.Version) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.Label(13, th.C.Text, r.p.Name).Bold().Layout),
						layout.Rigid(th.Code(12, th.C.Muted, u.summary(r.p)).Layout),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if !off {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return th.Tag(gtx, th.C.Warn, tr.T("native.versions.tag")) })
				}),
				layout.Rigid(func(gtx C) D {
					if !weak(r.p) {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return th.Tag(gtx, th.C.Warn, tr.T("profiles.weak")) })
				}),
				layout.Rigid(func(gtx C) D {
					// Only a v3 user is accepted or refused by the trap
					// listener: the community of a v1 or v2c trap is not
					// checked.
					if r.p.Version != "v3" {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx,
						th.Button(&r.traps, kit.Secondary, tr.T("profiles.trapsChip")).WithIcon("radio").Smaller().On(r.p.AcceptTraps).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 10, Right: 6}.Layout(gtx, th.Label(12, usageCol, usage).Layout)
				}),
				layout.Rigid(th.IconButton(&r.edit, "pencil").Layout),
				layout.Rigid(th.IconButton(&r.dup, "copy").Layout),
				layout.Rigid(th.IconButton(&r.del, "trash-2").Layout),
			)
		}
		if s.pendingDelete != r.p.ID {
			return line(gtx)
		}
		return u.rows(gtx, 8, line, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(12, th.C.Text, tr.T("profiles.deleteConfirm", "name", r.p.Name, "count", used)).Wrapped(4).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&s.deleteYes, kit.Danger, tr.T("common.delete")).Smaller().Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Button(&s.deleteNo, kit.Secondary, tr.T("common.cancel")).Smaller().Layout),
			)
		})
	})
}

// snmpTestBlock is the section's connection test: a target, the
// identifiers, the version when they are the defaults, and what came back.
func (u *ui) snmpTestBlock(gtx C) D {
	s := &u.settings.snmp
	t := &s.test
	th, tr := u.th, u.tr
	identities := []string{tr.T("profiles.useDefault")}
	for _, r := range s.profiles {
		identities = append(identities, r.p.Name+" · "+r.p.Version)
	}
	return th.Section(gtx, tr.T("settings.snmp.testTitle"), "plug", func(gtx C) D {
		return u.rows(gtx, 12,
			func(gtx C) D {
				return u.labelled(gtx, tr.T("settings.snmp.testTarget"), th.Field(&t.target, tr.T("settings.snmp.testTargetPlaceholder")).Layout)
			},
			func(gtx C) D {
				return layout.Flex{Alignment: layout.End}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return u.labelled(gtx, tr.T("profiles.identifiers"), th.Select(&t.identity, identities...).Layout)
					}),
					layout.Rigid(func(gtx C) D {
						if t.identity.Selected != 0 {
							return D{}
						}
						return layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Max.X = gtx.Dp(100)
							return u.labelled(gtx, tr.T("settings.snmp.testVersion"), th.Select(&t.version, app.ProfileVersions...).Without(u.barred(s.versionsOff(), app.ProfileVersions)).Layout)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(u.testButton(&t.button, &t.run, strings.TrimSpace(t.target.Text()) == "")),
				)
			},
			u.testAnswer(&t.run),
		)
	})
}

func (u *ui) testButton(b *widget.Clickable, run *snmpRun, empty bool) layout.Widget {
	label, glyph := u.tr.T("settings.snmp.testButton"), "plug"
	if run.testing {
		label, glyph = u.tr.T("settings.snmp.testing"), "loader-circle"
	}
	return u.th.Button(b, kit.Secondary, label).WithIcon(glyph).Off(run.testing || empty).Layout
}

// testAnswer is what the last test found: sysDescr, or the error.
func (u *ui) testAnswer(run *snmpRun) layout.Widget {
	return func(gtx C) D {
		if !run.shown {
			return D{}
		}
		th := u.th
		state, glyph := kit.StateGood, "circle-check"
		if run.failed {
			state, glyph = kit.StateBad, "circle-x"
		}
		col := th.C.Kind(state)
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 1, Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 14, col) })
			}),
			layout.Flexed(1, th.Label(12, th.C.Text, u.testAnswerText(run)).Wrapped(6).Layout),
		)
	}
}

// profileEditorDialog draws the editor over the settings.
func (u *ui) profileEditorDialog(gtx C) {
	s := &u.settings.snmp
	e := &s.editor
	th, tr := u.th, u.tr
	title := tr.T("profiles.editorNew")
	if !e.isNew {
		title = tr.T("profiles.editorEdit", "name", e.name.Text())
	}
	probs := u.problems(s.check(), e.tried)
	th.Dialog(&e.dlg, title).WithIcon("key-round").Wide(640).Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &e.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.editorBody(gtx, probs) })
			})
		},
		func(gtx C) D { return u.editorActions(gtx) },
	)
}

func (u *ui) editorBody(gtx C, probs map[string]problem) D {
	s := &u.settings.snmp
	e := &s.editor
	th, tr := u.th, u.tr
	version, off := app.ProfileVersions[e.version.Selected], s.versionsOff()
	v3, refused := version == "v3", problem{}
	if off.Has(version) {
		refused.text = tr.T("native.versions.profileOff", "version", "SNMP"+version)
	}
	return u.rows(gtx, 16,
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return u.labelled(gtx, tr.T("profiles.name"), func(gtx C) D {
						return u.rows(gtx, 4, th.Field(&e.name, tr.T("profiles.namePlaceholder")).Wrong(probs["name"].bad).Layout, u.problemLine(probs["name"]))
					})
				}),
				layout.Rigid(layout.Spacer{Width: 16}.Layout),
				layout.Rigid(func(gtx C) D {
					return u.labelled(gtx, tr.T("profiles.version"), u.versionChoice(&e.version, app.ProfileVersions, off))
				}),
			)
		},
		u.problemLine(refused),
		func(gtx C) D {
			if !v3 {
				return u.labelled(gtx, tr.T("profiles.community"), func(gtx C) D {
					u.anon.anonMask(&e.community.Editor)
					return u.rows(gtx, 4, u.credentialField(&e.community, "").Wrong(probs["community"].bad).Layout, u.problemLine(probs["community"]))
				})
			}
			return th.Section(gtx, tr.T("profiles.usm"), "", func(gtx C) D {
				return u.rows(gtx, 14,
					func(gtx C) D { return u.usmLayout(gtx, &e.v3, probs) },
					u.acceptTraps(&e.acceptTraps, tr.T("profiles.acceptTrapsHint")),
				)
			})
		},
		u.editorTargets,
		func(gtx C) D {
			return th.Section(gtx, tr.T("profiles.test"), "plug", func(gtx C) D {
				return u.rows(gtx, 10,
					func(gtx C) D {
						return layout.Flex{Alignment: layout.End}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								return u.labelled(gtx, tr.T("profiles.testPick"), th.Field(&e.target, tr.T("settings.snmp.testTargetPlaceholder")).Layout)
							}),
							layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Rigid(u.testButton(&e.test, &e.run, strings.TrimSpace(e.target.Text()) == "")),
						)
					},
					u.testAnswer(&e.run),
				)
			})
		},
	)
}

// editorTargets is the targets the profile is given: a box each, what a
// target has now beside it, and a filter once there are more than six.
func (u *ui) editorTargets(gtx C) D {
	s := &u.settings.snmp
	e := &s.editor
	th, tr := u.th, u.tr
	ticked := 0
	for _, b := range e.ticked {
		if b.Value {
			ticked++
		}
	}
	legend := tr.T("profiles.targets") + " · " + strconv.Itoa(ticked)
	return th.Section(gtx, legend, "target", func(gtx C) D {
		rows := []layout.Widget{u.sub(tr.T("profiles.targetsHint"))}
		if len(s.targets) == 0 {
			rows = append(rows, th.Label(13, th.C.Muted, tr.T("profiles.noTargets")).Layout)
			return u.rows(gtx, 8, rows...)
		}
		if len(s.targets) > 6 {
			rows = append(rows, th.Field(&e.filter, tr.T("profiles.targetsFilter")).WithIcon("search").Layout)
		}
		q := strings.ToLower(strings.TrimSpace(e.filter.Text()))
		for _, t := range s.targets {
			if q != "" && !strings.Contains(strings.ToLower(t.Address), q) && !strings.Contains(strings.ToLower(t.Label), q) {
				continue
			}
			rows = append(rows, func(gtx C) D { return u.targetTick(gtx, t) })
		}
		return u.rows(gtx, 6, rows...)
	})
}

func (u *ui) targetTick(gtx C, t app.Target) D {
	s := &u.settings.snmp
	e := &s.editor
	th, tr := u.th, u.tr
	note := ""
	if other := s.assigned[t.Address]; other != "" && other != e.id {
		if r := s.find(other); r != nil {
			note = tr.T("profiles.targetOther", "name", r.p.Name)
		}
	} else if other == "" && s.book != nil && s.book.OwnIdentifiers(t.Address) {
		note = tr.T("profiles.targetOwn")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(th.Checkbox(e.tick(t.Address), u.anon.shownAddr(t.Address)).Layout),
		layout.Rigid(func(gtx C) D {
			// A label names the site as plainly as the address.
			if t.Label == "" || u.anon.on {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, th.Label(12, th.C.Muted, t.Label).Layout)
		}),
		layout.Flexed(1, func(gtx C) D {
			if note == "" {
				return D{}
			}
			return layout.Inset{Left: 10}.Layout(gtx, th.Label(11, th.C.Warn, note).Layout)
		}),
	)
}

// editorActions are Delete, with the question it asks, then Cancel and
// Apply.
func (u *ui) editorActions(gtx C) D {
	s := &u.settings.snmp
	e := &s.editor
	th, tr := u.th, u.tr
	left := func(gtx C) D {
		switch {
		case e.isNew:
			return D{}
		case e.confirming:
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(12, th.C.Text, tr.T("profiles.deleteConfirm", "name", e.name.Text(), "count", len(s.usage(e.id)))).Wrapped(3).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&e.delYes, kit.Danger, tr.T("common.delete")).Layout),
			)
		}
		return th.Button(&e.del, kit.Secondary, tr.T("common.delete")).WithIcon("trash-2").Layout(gtx)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, left),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 420 {
				return D{}
			}
			return layout.Inset{Right: 12}.Layout(gtx, th.Label(12, th.C.Muted, tr.T("profiles.applyHint")).Layout)
		}),
		layout.Rigid(th.Button(&e.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
		layout.Rigid(th.Button(&e.apply, kit.Primary, tr.T("profiles.apply")).Layout),
	)
}

// testAnswerText is what the test found as drawn: sysDescr names the device's
// model, and is masked in Anonymous Mode as the webview masks it.
func (u *ui) testAnswerText(run *snmpRun) string {
	if run.failed || !u.anon.on {
		return run.answer
	}
	return "sysDescr: " + maskSysDescr(cmpOr(run.descr, "OK"))
}
