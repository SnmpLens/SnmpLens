package native

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
)

// finderOverlay draws the MIB finder over the window, wherever it was
// opened from, and reads what was done in it.
func (u *ui) finderOverlay(gtx C) {
	fd := &u.finder
	u.updateFinder(gtx)
	if !fd.open {
		return
	}
	th, tr := u.th, u.tr
	th.Dialog(&fd.dlg, tr.T("mibFinder.title")).WithIcon("package").Wide(680).Fitted().Layout(gtx,
		func(gtx C) D {
			parts := u.finderParts()
			return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
				return material.List(th.Material(), &fd.list).Layout(gtx, len(parts), func(gtx C, i int) D {
					return layout.Inset{Left: 18, Right: 18, Top: 4, Bottom: 4}.Layout(gtx, parts[i])
				})
			})
		},
		func(gtx C) D {
			busy := fd.fetching != ""
			asked := (fd.finding != nil && fd.finding.OID != "") || strings.TrimSpace(fd.input.Text()) != ""
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&fd.library, kit.Secondary, tr.T("mibFinder.openInLibrary")).WithIcon("layers").Smaller().Off(busy || !asked).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&fd.close, kit.Primary, tr.T("common.close")).Smaller().Off(busy).Layout),
			)
		})
}

// finderParts is the dialog's body, one part a line: the question, what
// the last fetch did, its import, then the answer.
func (u *ui) finderParts() []func(C) D {
	fd := &u.finder
	th, tr := u.th, u.tr
	c := th.C
	text := func(s string) layout.Widget { return th.Label(13, c.Text, s).Wrapped(8).Layout }
	muted := func(s string) layout.Widget { return th.Label(12, c.Muted, s).Wrapped(6).Layout }
	mono := func(s string) layout.Widget { return th.Code(12, c.Muted, s).Wrapped(4).Layout }

	var parts []func(C) D
	parts = append(parts, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Field(&fd.input, "1.3.6.1.4.1.9.9.109.1.1.1.1.8.1").Code().Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Button(&fd.find, kit.Primary, tr.T("mibFinder.find")).WithIcon("search").Off(!u.finderCanFind()).Layout),
		)
	})
	parts = append(parts, muted(tr.T("mibFinder.local")))
	if fd.failure != "" {
		parts = append(parts, u.line(kit.StateBad, text(fd.failure)))
	}
	if fd.searching {
		parts = append(parts, muted(tr.T("mibFinder.searching")))
	}
	if o := fd.outcome; o != nil {
		if o.kind == findProblem {
			p := o.problem
			parts = append(parts, u.line(kit.StateBad,
				text(tr.T(fetchProblemKey(p.Reason), "module", p.Module)),
				mono(p.Source+": "+p.Path+" — "+p.Detail),
				text(tr.T("mibFinder.nothingImported"))))
		} else {
			state, said := kit.StateGood, tr.T("mibFinder.nowNamed", "name", o.named)
			if o.kind != findDeeper {
				state, said = kit.StateWarn, tr.T("mibFinder.stillNamed", "name", cmpOr(o.named, "—"))
			}
			parts = append(parts, u.line(state, text(tr.T("mibFinder.fetched", "count", o.count, "module", o.module)+" "+said)))
			if len(o.missing) > 0 {
				parts = append(parts, muted(tr.T("mibFinder.missing", "modules", strings.Join(o.missing, ", "))))
			}
		}
	}
	if r := fd.report; r != nil && r.report != nil {
		parts = append(parts, u.importReportParts(r, *r.report)...)
	}
	f := fd.finding
	if f == nil || fd.searching {
		return parts
	}
	named := tr.T("mibFinder.notNamed")
	if f.Named != "" {
		named = tr.T("mibFinder.named", "name", f.Named, "at", f.At)
	}
	parts = append(parts, func(gtx C) D {
		return layout.Inset{Top: 6}.Layout(gtx, th.Label(14, c.Text, named).Wrapped(4).Layout)
	})
	switch {
	case f.Asked == 0:
		parts = append(parts, u.line(kit.StateWarn,
			text(tr.T("mibFinder.allOff")),
			th.Button(&fd.allOff, kit.Secondary, tr.T("mibFinder.openSettings")).Smaller().Layout))
	case len(f.Candidates) == 0:
		if fd.outcome == nil || fd.outcome.kind == findSame {
			parts = append(parts, muted(tr.T("mibFinder.none")))
		}
	default:
		for _, cand := range f.Candidates {
			parts = append(parts, func(gtx C) D {
				edge := c.Border
				if cand.Deepest {
					edge = c.Accent
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return u.framed(gtx, edge, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							main := []func(C) D{th.Label(13, c.Text, cand.Module).Bold().Layout}
							if cand.Deepest {
								main = append(main, th.Badge(tr.T("mibFinder.likeliest")).Layout)
							}
							main = append(main, th.Label(12, c.Muted, cand.SourceName).Layout)
							detail := []func(C) D{th.Code(11, c.Muted, tr.T("mibFinder.startsAt", "oid", cand.Subtree)).Layout}
							if len(cand.Also) > 0 {
								detail = append(detail, th.Label(11, c.Muted, tr.T("mibFinder.also", "sources", strings.Join(cand.Also, ", "))).Layout)
							}
							if cand.Errors > 0 {
								detail = append(detail, th.Label(11, c.Warn, tr.T("mibFinder.errors", "count", cand.Errors)).Layout)
							}
							return u.rows(gtx, 3,
								func(gtx C) D { return kit.Flow(gtx, 8, main...) },
								func(gtx C) D { return kit.Flow(gtx, 12, detail...) },
							)
						}),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Rigid(func(gtx C) D {
							key := candidateKey(cand)
							if cand.InLibrary {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(th.Label(12, c.Muted, tr.T("mibFinder.inLibrary")).Layout),
									layout.Rigid(layout.Spacer{Width: 8}.Layout),
									layout.Rigid(th.Button(clickOf(fd.settings, key), kit.Secondary, tr.T("mibFinder.openSettings")).Smaller().Layout),
								)
							}
							label := tr.T("mibFinder.fetch")
							if fd.fetching == key {
								label = tr.T("mibFinder.fetching")
							}
							click := clickOf(fd.fetch, key)
							return u.forMibs(click, th.Button(click, kit.Primary, label).WithIcon("download").Smaller().Off(fd.fetching != ""))(gtx)
						}),
					)
				})
			})
		}
	}
	built := f.IndexBuilt
	if len(built) > 10 {
		built = built[:10]
	}
	parts = append(parts, func(gtx C) D {
		return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, c.Muted, tr.T("mibFinder.indexOf", "date", built)).Layout)
	})
	return parts
}
