package native

import (
	"image"
	"strings"
	"sync"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/logs"
)

// hearing gives the windows to a screen reader, while one runs (internal/native/a11y).
// With none, which is nearly always, nothing is worked out and nothing is said.
type hearing struct {
	// begin joins the system's screen readers, and draw has the windows drawn again.
	begin func(do func(a11y.Deed)) (a11y.Bridge, error)
	draw  func()

	mu     sync.Mutex
	on     bool
	bridge a11y.Bridge
	views  map[string]*heardView
	deeds  []a11y.Deed
}

// mainWindow is the name of the application's window here, beside those of sidewindow.go.
const mainWindow = "main"

// heardView is a window as it was last told of. Its reader is its loop's alone.
type heardView struct {
	reader a11y.Reader
	page   *a11y.Page
	told   []string
	at     time.Time
	// late is the drawing asked for to say what came too soon after the last.
	late *time.Timer
}

// turn is told that a screen reader started or stopped.
func (h *hearing) turn(on bool) {
	h.mu.Lock()
	if on == h.on {
		h.mu.Unlock()
		return
	}
	h.on = on
	old := h.bridge
	h.bridge, h.views, h.deeds = nil, nil, nil
	h.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if on {
		b, err := h.begin(h.asked)
		if err != nil {
			logs.Warnf("a screen reader runs, and cannot be given the window: %v", err)
			h.mu.Lock()
			h.on = false
			h.mu.Unlock()
			return
		}
		h.mu.Lock()
		h.bridge, h.views = b, map[string]*heardView{}
		h.mu.Unlock()
	}
	h.draw()
}

// asked is told, on a goroutine of the system's, what somebody does through their reader.
func (h *hearing) asked(d a11y.Deed) {
	h.mu.Lock()
	h.deeds = append(h.deeds, d)
	h.mu.Unlock()
	h.draw()
}

// heeds has the components of a window say what they are, when somebody is told, and does
// what was asked of it since its last frame. Before anything of the frame is laid out.
func (h *hearing) heeds(gtx C, window string, th *kit.Theme) {
	h.mu.Lock()
	defer h.mu.Unlock()
	th.Hear(h.bridge != nil)
	v := h.views[window]
	if v == nil || v.page == nil {
		return
	}
	left := h.deeds[:0:0]
	for _, d := range h.deeds {
		n := v.page.Node(d.Node)
		if n == nil {
			left = append(left, d) // another window's, or of nothing that is there
			continue
		}
		switch d.Kind {
		case a11y.Press:
			n.Press()
		case a11y.Focus:
			if n.Takes() {
				gtx.Execute(key.FocusCmd{Tag: n.Handler()})
			}
		case a11y.Put:
			if s, ok := n.Handler().(*kit.Slider); ok {
				s.Put(d.To)
			}
		}
	}
	h.deeds = left[:min(len(left), 16)]
}

// drew tells what a window shows, once its frame was given to Gio: at most every
// a11y.Rate, and what comes sooner a moment later.
func (h *hearing) drew(window, title string, src input.Source, said []a11y.Said, told []string, size image.Point, front bool) {
	h.mu.Lock()
	b := h.bridge
	if b == nil {
		h.mu.Unlock()
		return
	}
	v := h.views[window]
	if v == nil {
		v = &heardView{}
		h.views[window] = v
	}
	h.mu.Unlock()
	v.told = append(v.told, told...)
	if wait := a11y.Rate - time.Since(v.at); wait > 0 {
		if v.late == nil {
			v.late = time.AfterFunc(wait, h.draw)
		}
		return
	}
	if v.late != nil {
		v.late.Stop()
		v.late = nil
	}
	r := a11y.Router(src)
	if r == nil {
		return
	}
	page := v.reader.Read(r, src, said, title, size)
	page.Told, v.told, v.at = v.told, nil, time.Now()
	h.mu.Lock()
	v.page = page
	h.mu.Unlock()
	b.Show(window, page, front)
}

// gone is a window that was closed.
func (h *hearing) gone(window string) {
	h.mu.Lock()
	b := h.bridge
	delete(h.views, window)
	h.mu.Unlock()
	if b != nil {
		b.Gone(window)
	}
}

// toldAtMost is how many devices are read out by themselves: the others are in the page.
const toldAtMost = 5

// inBrief is s on one line, as far as anybody would listen to it.
func inBrief(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160]) + "…"
	}
	return s
}

// resultTold is what an operation found, in a sentence: a value a device, or how many.
func (u *ui) resultTold(s *opShown) string {
	var said []string
	for i, c := range s.cards {
		if i == toldAtMost {
			said = append(said, u.tr.T("native.results.everyDevice", "count", len(s.cards)))
			break
		}
		what := c.value
		switch {
		case c.res.Error != "":
			what = c.res.Error
		case c.walk:
			what = u.tr.T("native.results.values", "count", len(c.walked))
		case i == 0 && c.name != "":
			what = c.name + " = " + what
		}
		said = append(said, u.anon.shownAs(c.res.Target, c.label)+": "+inBrief(what))
	}
	return strings.Join(said, ". ")
}

// called is w called by a message, where its picture is not enough to know it by.
func (u *ui) called(key string, w layout.Widget) layout.Widget {
	return u.th.Is(a11y.Said{Name: u.tr.T(key)}, w)
}

// glyphName is what a button with a picture and no word is called, for whoever does not
// see it. Where a page means something else by the picture, it says so (kit.Theme.Named).
func (u *ui) glyphName(icon string) string {
	switch icon {
	case "x":
		return u.tr.T("common.close")
	case "trash-2":
		return u.tr.T("common.delete")
	case "pencil":
		return u.tr.T("common.edit")
	case "copy":
		return u.tr.T("common.copy")
	case "plus":
		return u.tr.T("common.add")
	case "check":
		return u.tr.T("common.save")
	case "download":
		return u.tr.T("common.export")
	case "refresh-cw":
		return u.tr.T("debug.refresh")
	case "undo-2":
		return u.tr.T("mibEditor.undo")
	case "redo-2":
		return u.tr.T("mibEditor.redo")
	case "ellipsis":
		return u.tr.T("native.heard.more")
	case "chevron-left":
		return u.tr.T("native.heard.back")
	case "chevron-right", "chevron-down":
		return u.tr.T("common.next")
	case "chevron-up":
		return u.tr.T("common.previous")
	case "move-horizontal":
		return u.tr.T("native.heard.width")
	case "move-vertical":
		return u.tr.T("native.heard.height")
	case "square":
		return u.tr.T("common.stop")
	case "arrow-up":
		return u.tr.T("native.assistant.send")
	case "message-square":
		return u.tr.T("native.assistant.ask")
	case "stethoscope", "plug", "send":
		return u.tr.T("common.test")
	case "settings":
		return u.tr.T("native.map.bar.moreTip")
	case sheetIcon:
		return u.tr.T("native.targets.sheet")
	case "maximize":
		return u.tr.T("monitor.fullscreen")
	case "check-square":
		return u.tr.T("native.heard.tickAll")
	}
	return ""
}
