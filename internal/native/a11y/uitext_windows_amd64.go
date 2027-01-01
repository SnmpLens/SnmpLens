package a11y

import (
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What is typed in a field is read a character, a word or a line at a time, by parts of it
// that a reader holds and moves (ITextRangeProvider). Where the caret is, is an empty one.

// part is the part of a text an object is, as the text is now.
func (o *object) part(n *Node) stretch {
	var all []rune
	if n != nil && n.Typed != nil {
		all = []rune(n.Typed.Text)
	}
	from := min(max(int(o.from), 0), len(all))
	return stretch{all, from, min(max(int(o.to), from), len(all))}
}

func (o *object) keep(s stretch) { o.from, o.to = int32(s.from), int32(s.to) }

// otherPart is the object of a part that is given by its interface.
func otherPart(s *slot) *object {
	if s == nil {
		return nil
	}
	return s.object()
}

func fillText(set func(face int, rest ...uintptr), no uintptr) {
	// answer gives a part of the text of a node, from and to being of it.
	answer := func(s *slot, out *uintptr, of func(t Typed, n int) (from, to int)) uintptr {
		*out = 0
		o, n, _ := s.node()
		if n == nil {
			return isGone
		}
		if n.Typed == nil {
			return cannotBeDone
		}
		from, to := of(*n.Typed, len([]rune(n.Typed.Text)))
		*out = newSpan(o.hwnd, o.id, from, to).face(fTextRange)
		return done
	}
	several := func(of func(t Typed, n int) (from, to int)) uintptr {
		return windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			var one uintptr
			if r := answer(s, &one, of); r != done {
				*out = 0
				return r
			}
			*out = arrayOf(vtUnknown, []uintptr{one})
			return done
		})
	}
	all := func(_ Typed, n int) (int, int) { return 0, n }
	set(fText,
		several(func(t Typed, _ int) (int, int) {
			if t.End > t.Start {
				return t.Start, t.End
			}
			return t.Caret, t.Caret
		}),
		several(all), // GetVisibleRanges
		windows.NewCallback(func(_ *slot, _ uintptr, out *uintptr) uintptr { *out = 0; return badArgument }),
		windows.NewCallback(func(s *slot, _ uintptr, out *uintptr) uintptr { return answer(s, out, all) }), // RangeFromPoint
		windows.NewCallback(func(s *slot, out *uintptr) uintptr { return answer(s, out, all) }),
		asks(func(*Node, shown) int32 { return 1 }), // one selection at most
	)

	moved := func(s *slot, out *int32, by func(p *stretch) int) uintptr {
		o, n, _ := s.node()
		if n == nil {
			return isGone
		}
		p := o.part(n)
		went := by(&p)
		o.keep(p)
		if out != nil {
			*out = int32(went)
		}
		return done
	}
	// end is where an end of a part is.
	end := func(p stretch, which int32) int {
		if which != 0 {
			return p.to
		}
		return p.from
	}
	set(fTextRange,
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			o := s.object()
			*out = newSpan(o.hwnd, o.id, int(o.from), int(o.to)).face(fTextRange)
			return done
		}),
		windows.NewCallback(func(s, with *slot, out *int32) uintptr {
			o, k := s.object(), otherPart(with)
			if k == nil {
				return badArgument
			}
			*out = truth(o.hwnd == k.hwnd && o.id == k.id && o.from == k.from && o.to == k.to)
			return done
		}),
		windows.NewCallback(func(s *slot, mine int32, with *slot, its int32, out *int32) uintptr {
			o, n, _ := s.node()
			k := otherPart(with)
			if k == nil || k.id != o.id {
				return badArgument
			}
			*out = int32(end(o.part(n), mine) - end(k.part(n), its))
			return done
		}),
		windows.NewCallback(func(s *slot, by unit) uintptr {
			return moved(s, nil, func(p *stretch) int { p.expand(by); return 0 })
		}),
		windows.NewCallback(func(_ *slot, _ int32, _ uintptr, _ int32, out *uintptr) uintptr { *out = 0; return done }), // FindAttribute
		windows.NewCallback(func(s *slot, what *uint16, back, loose int32, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			p := o.part(n)
			if from, to, ok := found(p, windows.UTF16PtrToString(what), back != 0, loose != 0); ok {
				*out = newSpan(o.hwnd, o.id, from, to).face(fTextRange)
			}
			return done
		}),
		windows.NewCallback(func(s *slot, which int32, out *variant) uintptr {
			*out = variant{}
			_, n, _ := s.node()
			if n == nil {
				return isGone
			}
			if which == 40015 { // whether it is only to be read
				*out = yes(n.State&(Fixed|Off) != 0).variant()
				return done
			}
			var none uintptr
			if r, _, _ := notSupported.Call(uintptr(unsafe.Pointer(&none))); r == 0 {
				out.vt, out.is = vtUnknown, uint64(none)
			}
			return done
		}),
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			var box []float64
			if o.to > o.from {
				b := boxOf(onScreen(o.hwnd, n.Box))
				box = b[:]
			}
			*out = arrayOf(vtDouble, box)
			return done
		}),
		windows.NewCallback(func(s *slot, out *uintptr) uintptr {
			o := s.object()
			*out = newObject(o.hwnd, o.id).face(fSimple)
			return done
		}),
		windows.NewCallback(func(s *slot, most int32, out *uintptr) uintptr {
			*out = 0
			o, n, _ := s.node()
			if n == nil {
				return isGone
			}
			p := o.part(n)
			*out = newBSTR(atMost(string(p.all[p.from:p.to]), int(most)))
			return done
		}),
		windows.NewCallback(func(s *slot, by unit, count int32, out *int32) uintptr {
			return moved(s, out, func(p *stretch) int { return p.move(by, int(count)) })
		}),
		windows.NewCallback(func(s *slot, which int32, by unit, count int32, out *int32) uintptr {
			return moved(s, out, func(p *stretch) int { return p.moveEnd(which != 0, by, int(count)) })
		}),
		windows.NewCallback(func(s *slot, which int32, with *slot, its int32) uintptr {
			k := otherPart(with)
			if k == nil {
				return badArgument
			}
			return moved(s, nil, func(p *stretch) int {
				at := k.to
				if its == 0 {
					at = k.from
				}
				p.put(which != 0, min(int(at), len(p.all)))
				return 0
			})
		}),
		no, no, no, // Select, AddToSelection, RemoveFromSelection
		windows.NewCallback(func(_ *slot, _ int32) uintptr { return done }), // ScrollIntoView
		windows.NewCallback(func(_ *slot, out *uintptr) uintptr { *out = arrayOf(vtUnknown, []uintptr(nil)); return done }),
	)
}

// found is where a text is in a part, the first or the last time.
func found(p stretch, what string, back, loose bool) (from, to int, ok bool) {
	in := string(p.all[p.from:p.to])
	if loose {
		in, what = strings.ToLower(in), strings.ToLower(what)
	}
	at := strings.Index(in, what)
	if back {
		at = strings.LastIndex(in, what)
	}
	if at < 0 || what == "" {
		return 0, 0, false
	}
	from = p.from + len([]rune(in[:at]))
	return from, min(from+len([]rune(what)), p.to), true
}

// atMost is s cut to as many of Windows' characters, all of it under 0.
func atMost(s string, most int) string {
	if most < 0 {
		return s
	}
	n := 0
	for i, r := range s {
		if n += utf16.RuneLen(r); n > most {
			return s[:i]
		}
	}
	return s
}
