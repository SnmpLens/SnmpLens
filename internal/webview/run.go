package webview

import (
	"context"
	"io/fs"

	"SnmpLens/internal/app"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Options is what package main hands over: the files embedded in the binary.
type Options struct {
	// App is what the application itself is given.
	App app.Options
	// Assets is the built interface (frontend/dist).
	Assets fs.FS
	// WindowIcon is the Linux window's icon, 256 pixels square. Not the
	// tray's: GDK drops an icon too large for one X11 request without a word,
	// and the tray's 508x517 is — measured under Xwayland, the window then had
	// no _NET_WM_ICON at all.
	WindowIcon []byte
}

// Run starts SnmpLens in its webview window and returns once it has exited.
//
// What is bound to the renderer is App and nothing else: the lifecycle goes
// through the Lifecycle New returns, which Wails never sees.
func Run(opts Options) error {
	a, life := app.New(opts.App)

	// Before GTK starts, for X11's WM_CLASS (gtk_linux.go).
	setProgramName(programName())

	return wails.Run(&options.App{
		Title:  "SnmpLens",
		Width:  1024,
		Height: 768,
		// Zero on Windows and macOS; windowmax_linux.go says why not on Linux.
		MaxWidth:  windowMaxWidth,
		MaxHeight: windowMaxHeight,
		AssetServer: &assetserver.Options{
			Assets: opts.Assets,
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		Linux: &linux.Options{
			// What the desktop knows the window by (windowid.go).
			ProgramName: programName(),
			// The icon an X11 window shows where no desktop file names it.
			Icon: opts.WindowIcon,
			// What Wails uses when Linux is nil, as it was: given options it
			// would switch to on-demand acceleration, which wailsapp/wails#2977
			// turned off for drawing nothing on some drivers.
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
		OnStartup: func(ctx context.Context) {
			life.Start(ctx, desktop{ctx})
		},
		OnShutdown: func(context.Context) { life.Stop() },
		// Launching straight to the tray, for a login item.
		StartHidden: life.StartHidden(),
		// HideWindowOnClose is deliberately NOT set. It is fixed here, before
		// we know whether a tray icon actually appeared, and an app that
		// refuses to close with no tray to quit from is unusable. OnBeforeClose
		// makes the same decision later, when the answer is known.
		OnBeforeClose: func(ctx context.Context) bool {
			if life.HideOnClose() {
				runtime.WindowHide(ctx)
				return true // swallow the close
			}
			return false
		},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.wasabules.snmplens",
			// Relaunching is how you get back to a hidden instance when the
			// desktop has no usable tray.
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				life.SecondInstance()
			},
		},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true,
			DisableWebViewDrop: false,
		},
		Bind: []interface{}{
			a,
		},
	})
}
