// Package native is SnmpLens drawn by SnmpLens itself, with Gio, without a
// webview: `SnmpLens ui`. It runs the very application the webview window runs
// (internal/app) in the same process, and is its Desktop.
//
// design/native-ui.md says how it came to be, and why the webview window is still
// beside it.
package native

import (
	"context"
	"errors"
	"image"
	"io/fs"
	"log"
	"os"
	"runtime"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/i18n"
	"SnmpLens/internal/windowid"
	"SnmpLens/internal/windowpref"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/updater"

	gioapp "gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

const title = "SnmpLens"

// Run opens the window and runs the application in it until it is closed or
// the application quits. It does not return: Gio's main loop owns the main
// thread, which macOS requires of anything drawing.
//
// locales holds the webview's translations (frontend/src/i18n/*.json), which
// this window speaks too.
func Run(opts app.Options, locales fs.FS) error {
	// What the desktop matches the window against its desktop file by: the
	// Wayland app_id and X11's WM_CLASS, the name the webview window goes by.
	gioapp.ID = windowid.Name()

	a, life := app.New(opts)
	ws := newWindows()
	show := ws.show
	activateWindow.Store(&show)
	open := func() gioWindow {
		w := new(gioapp.Window)
		w.Option(gioapp.Title(title), gioapp.Size(unit.Dp(1280), unit.Dp(860)), gioapp.Decorated(false))
		return w
	}

	m := newModel(ws.invalidate)
	m.teamOf, m.windowed = life.Team, ws.open
	m.desk.out = systemNotifier(opts.TrayPNG)
	tr, err := i18n.Load(locales, i18n.Choose(life.Locale(), i18n.System()))
	if err != nil {
		// Embedded in the executable: this is a broken build.
		return err
	}
	n := &names{}
	src := appOf{a, life}
	u := newUI(m, n, updater.Version, tr, src, locales)
	u.docs.pages = opts.Docs
	u.wear(src.GeneralSettings())
	u.mib.loading = true // until those the person switched on have been, below
	life.TeamWords(u.refusal)
	if runtime.GOOS != "js" { // a page has one canvas
		u.raise = func() { go ws.show() }
		for _, s := range []sideLaid{
			{&u.aside.sideWindow, "map", image.Pt(1200, 820), u.asideFrame, u.attachMap, u.aside.mode},
			{&u.docs.sideWindow, "documentation", image.Pt(1040, 800), u.docsFrame, u.docs.end, func(bool) {}},
		} {
			s.begin = func(title string) { ws.openSide(u, title, s) }
			s.raise = u.raise // never while a frame is laid out: the other window waits for it
			s.wake = ws.invalidate
		}
	}

	u.hearing.begin = func(do func(a11y.Deed)) (a11y.Bridge, error) { return a11y.Connect(title, updater.Version, do) }
	u.hearing.draw = ws.invalidate
	if stop, err := a11y.Watch(u.hearing.turn); err != nil {
		logs.Debugf("asking whether a screen reader runs: %v", err)
	} else {
		defer stop()
	}

	release, err := life.Claim()
	if err != nil {
		// The window opens all the same, to say so: started from a menu,
		// there is no terminal to read a message in.
		u.shut = true
		if errors.Is(err, app.ErrOtherWindow) {
			m.setStatus(message{key: "native.otherWindow"})
		} else {
			m.setStatus(message{text: err.Error()})
		}
		go func() {
			w := open()
			ws.set(w)
			_ = loop(w.(*gioapp.Window), u)
			os.Exit(1)
		}()
		gioapp.Main()
		return nil
	}
	m.assist.became = life.OfferBecame
	life.TakeOffers(u.takeOffer)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		life.Start(ctx, desktop{ws: ws, m: m})
		// The tray speaks the window's language, as the webview tells it.
		a.TraySetLabels(tr.T("tray.show"), tr.T("tray.quit"))
		m.desk.setDetails(func(oid string) string {
			// oidLabel: the vendor the registry gives, or the name a MIB does.
			d := a.GetOidDetails(oid)
			return cmpOr(d.Vendor, d.Name)
		})
		// A release newer than this copy is looked for at start when the
		// settings ask for it, as the webview looks.
		if life.GeneralSettings().AutoCheckUpdates && !life.Team().Joined { // which the server says, once it is there
			u.checkForUpdate()
		}
		// What is this computer's is there whatever becomes of a server, and Go
		// judges the MIBs with the rules muted here.
		if docs, err := a.StateLoad(); err != nil {
			log.Printf("native: reading the interface's documents: %v", err)
		} else {
			u.adoptOwn(docs)
		}
		go func() {
			// The MIBs the person switched on, from the folders they added, as the
			// webview loads them: the names this window shows are that window's.
			resp := life.LoadMibs()
			loaded, _ := countLoads(resp.Diagnostics)
			m.post(func() {
				u.mib.loading = false
				u.mibsLoaded(resp)
			})
			m.setMibs(loaded)
			n.ready(life.NameOIDs, a.ResolveOid)
			ws.invalidate()
		}()
		if m.awaitServer(ctx) {
			u.begin(src, ctx.Done())
		}
	}()

	go func() {
		err := ws.run(life.StartHidden(), life.HideOnClose, open, func(w gioWindow) error {
			m.freshHead()
			return loop(w.(*gioapp.Window), u)
		})
		if err != nil {
			log.Printf("native: %v", err)
		}
		life.Stop()
		release()
		cancel()
		os.Exit(0)
	}()
	gioapp.Main()
	return nil
}

// begin reads what the window draws once it can be read: at once when it works on its
// own, and when its server is there otherwise.
func (u *ui) begin(src appOf, stop <-chan struct{}) {
	m := u.m
	go m.watchHead(src, stop)
	chosen := src.Settings()
	m.post(func() { u.ops.autoGet.Value, u.ops.autoFill.Value = chosen.AutoGet, chosen.AutoFillSet })
	if docs, err := src.StateLoad(); err != nil {
		log.Printf("native: reading the interface's documents: %v", err)
	} else {
		u.adoptShared(docs)
	}
	u.loadRecent()
	// The first time this window is the one SnmpLens opens, it says what
	// it is and where the classic one is.
	if why := windowpref.Instead(src.Instead()); why != "" {
		ready := src.InterfaceGet().Ready
		m.post(func() { u.openInstead(why, ready) })
	} else if !src.Welcomed() {
		webview := src.InterfaceGet().Webview
		m.post(func() { u.welcome.open, u.welcome.webview = true, webview })
	}
	m.post(func() { u.team.begun = true })
	m.setSource(src)
}

// adoptDocuments takes what the window keeps of the interface's documents, read again
// after a restore.
func (u *ui) adoptDocuments(docs map[string]string) {
	u.adoptOwn(docs)
	u.adoptShared(docs)
}

// adoptOwn takes those that are this computer's, whether or not the window works on a
// server: the favourites, which way round a table is drawn, the saved queries, the
// machines to wake and the last scans.
func (u *ui) adoptOwn(docs map[string]string) {
	favs := readFavourites(docs[favouritesKey])
	transposed := docs[tableTransposedKey] == "true"
	queries := readQueries(docs[queriesKey])
	editor, sources := docs[mibViewKey] == "editor", docs[librarySourcesKey] == "true"
	sizes := readNativeLayout(docs[nativeLayoutKey])
	machines, scans := readWakeMachines(docs[wakeKey]), readScans(docs[scansKey])
	// Go judges every verdict with the muted rules, so it has them first.
	u.adoptMutedRules(docs[mutedRulesKey])
	u.m.post(func() {
		u.adoptLayout(sizes)
		u.network.tools.wake.list = machines
		u.network.tools.wake.version++
		u.network.ips.kept = scans
		u.lib.editor, u.lib.sourcesOn = editor, sources
		u.mib.favs, u.ops.transposed = favs, transposed
		u.ops.queries.list, u.ops.queries.rows = queries, make([]queryRow, len(queries))
	})
}

// adoptShared takes the network maps, which a team has together.
func (u *ui) adoptShared(docs map[string]string) {
	u.adoptTargetsSaid(docs[app.TargetsSaidKey])
	var written mapDocs
	for i, key := range mapDocKeys {
		written[i] = docs[key]
	}
	netmaps, seen := readAllMaps(written), readMapSeen(docs[mapSeenKey])
	u.m.post(func() {
		u.network.topo.adopt(netmaps, seen, written)
	})
}

// appOf is what the window asks of the application: the settings and the
// trap listener through the Lifecycle, the rest through the methods the
// renderer calls.
type appOf struct {
	*app.App
	*app.Lifecycle
}

// windowSource is what the window asks beyond the samples: the settings it
// shows and writes, and the actions its settings offer.
type windowSource interface {
	SetSnmpVersion(string) error
	GeneralSettings() app.GeneralSettings
	SaveGeneralSettings(was, is app.GeneralSettings) error
	MonitorCleanup(daysToKeep int) (int64, error)
	updateSource
	themeSource
	watchSource
	availabilitySource
	modelSource
	selfSource
	// StateSave writes one of the interface's documents: the favourites.
	StateSave(key, value string) error
	// KeptIn is where this computer keeps everything.
	KeptIn() string
	// StateRemove and SettingsForgetKey are the settings' Reset: the
	// document removed and the key its credentials are sealed with forgotten.
	StateRemove(key string) error
	SettingsForgetKey() error
	debugSource
	// TraySetLabels says the tray's menu in the window's language.
	TraySetLabels(show, quit string)
	interfaceSource
	targetSource
	serviceSource
	agentSource
	assistantSource
	snmpSource
	operationSource
	trapSource
	eventsSource
	incidentSource
	maintenanceSource
	historySource
	monitorSource
	networkSource
	mibSettingsSource
	presetSettingsSource
	notifySettingsSource
	ruleTesterSource
	backupSettingsSource
	teamSource
	sharedSource
	simulatorSource
	librarySource
	finderSource
	editorSource
	dashSource
	sheetSource
}

// loop draws the window until it is destroyed.
func loop(w *gioapp.Window, u *ui) error {
	// GNOME offers no server-side decorations, so Gio would draw a title bar
	// of its own, Material blue. The window draws one instead whenever the
	// platform does not, and it is the header (titleBar).
	var deco widget.Decorations
	platformDecorates, front := false, false

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case gioapp.DestroyEvent:
			u.hearing.gone(mainWindow)
			u.m.desk.setFocused(false)
			u.frames.Lock()
			u.editorClosing()
			u.keepMapsNow()
			u.keepLayoutNow()
			u.stopServingTime()
			u.view = nil
			u.frames.Unlock()
			return e.Err
		case gioapp.ViewEvent:
			// What a file dialog is made modal to.
			takeView(e)
			a11y.Attach(mainWindow, handleOf(e))
			u.frames.Lock()
			u.view = e
			u.frames.Unlock()
		case gioapp.ConfigEvent:
			// A trap is said on the desktop while the window is not in front.
			front = e.Config.Focused
			u.m.desk.setFocused(front)
			if e.Config.Focused && u.view != nil {
				takeView(u.view)
			}
			platformDecorates = e.Config.Decorated
			deco.Maximized = e.Config.Mode == gioapp.Maximized
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			if !platformDecorates {
				if a := deco.Update(gtx); a != 0 {
					w.Perform(a)
				}
			}
			u.frames.Lock()
			u.dress()
			u.deco = nil
			if !platformDecorates {
				u.deco = &deco
			}
			u.hearing.heeds(gtx, mainWindow, u.th)
			u.layout(gtx)
			said, told := u.th.Heard(), u.th.Told()
			u.frames.Unlock()
			e.Frame(gtx.Ops)
			u.hearing.drew(mainWindow, title, gtx.Source, said, told, e.Size, front)
		}
	}
}

// desktop is app.Desktop for a Gio window.
type desktop struct {
	ws *windows
	m  *model
}

var _ app.Desktop = desktop{}

func (d desktop) Emit(name string, data ...interface{}) { d.m.onEvent(name, data...) }
func (desktop) OpenFile(f app.FileDialog) (string, error) {
	return systemDialogs{}.OpenFile(f)
}
func (desktop) OpenFiles(f app.FileDialog) ([]string, error) {
	return systemDialogs{}.OpenFiles(f)
}
func (desktop) OpenDirectory(f app.FileDialog) (string, error) {
	return systemDialogs{}.OpenDirectory(f)
}
func (desktop) SaveFile(f app.FileDialog) (string, error) {
	return systemDialogs{}.SaveFile(f)
}
func (desktop) OpenURL(url string) { openURL(url) }
func (d desktop) Show()            { d.ws.show() }
func (d desktop) Hide()            { d.ws.perform(system.ActionMinimize) }
func (d desktop) Quit()            { d.ws.quit() }

// PreferDark is the desktop's preference as the application reads it, which
// this window follows while the settings' theme is "system".
func (d desktop) PreferDark(dark bool) { d.m.setDesktopDark(dark) }
