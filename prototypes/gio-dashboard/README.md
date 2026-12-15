# Gio prototype: the Dashboard without a webview

Step 1 of `design/native-ui.md`, and THROWAWAY: it exists to judge whether drawing SnmpLens's interface in Go with
[Gio](https://gioui.org) is worth the migration. A module of its own (`require SnmpLens` with a `replace`), so nothing
of it reaches SnmpLens's `go.mod`, CI or a release, and it is not meant to be merged.

## Running it

From the repository, on Linux (Wayland) or macOS:

```bash
cd prototypes/gio-dashboard
go build -tags nox11 -o ../../build/bin/giodash .
../../build/bin/giodash
```

The window starts `giodash serve --demo` in another process if nothing answers on the demo's socket: three
simulated devices on the loopback (a Catalyst 2960, a Linux server, a three-phase UPS), a supervision on a fresh data
directory in the temporary folder, and four bundled presets bound to them, polling every 2 s. Closing the window
stops it. `-tags nox11` because this machine lacks the X11 headers Gio's X11 backend wants (`libx11-xcb-dev`,
`libxkbcommon-x11-dev`); on Wayland nothing is missing.

- `giodash serve [--data-dir DIR] [--socket PATH] [--demo]` — the supervision alone. Without `--demo` it supervises
  an existing directory (SnmpLens's own, `~/.config/SnmpLens`, with SnmpLens closed), whose sessions bound from a
  preset the window then draws: `giodash --socket ~/.config/SnmpLens/control.sock`.
- `giodash shot --out x.png [--session N] [--hover X,Y] [--scale 2]` — the same frame drawn to a PNG by Gio's
  headless renderer: no window, no display, no browser.

## What it does

- **Two processes, as the plan has them.** `serve` is `headless.Start` with a Unix socket (0600) as its `Control`;
  the window is a `remote.Client`, which lists the sessions, loads their history and follows `monitor:samples`. The
  hello check passes an empty version, since this is a separate binary rather than the same executable.
- **The window loads the MIBs itself** (`pkg/mib`, the 14 bundled modules) to name OIDs and choose units — what
  `SnmpLens ui` would do.
- **The Dashboard**: the twelve-column grid with each preset's placement and rows sized to their content; value and
  rate tiles; state cells coloured by the author's word (`stateColour.js`'s rule); the port wall, names shortened as
  the topology does (`Gi0/1`); the map's shapes in percentages of a box of the drawing's aspect; charts drawn as
  vector paths — a counter as its rate, a missing reading breaking the line, the session's bands dashed, a tooltip
  following the pointer.

Not attempted: several equipments drawn together, zoom and pan, export, translations, the light theme, keyboard
navigation, the Monitor tab. Bound to presets as `internal/app` binds them, but without the cost screen.

## What it showed, on 2026-12-15

- **It worked on the first run**, over the wire from the other process, with live data; three defects were seen in
  the captures and fixed in minutes — the legend's spacing, a chart window drawing 25 s of data as a sliver of
  five minutes, port names cut to "FastEther…".
- **GNOME gives Gio no server-side decorations**, so Gio draws the title bar itself, in Material blue. Drawing it in
  the application's colours took about thirty lines (`material.Decorations`, `app.Decorated(false)`). Resizing by
  the window's edges was not checked.
- **A trap of the kind the webview had**: `paint.Fill` covers the current clip, and a `Flex` child is not clipped,
  so the page's background painted over the title bar. Found from a capture, as `--bg-primary` was.
- **The captures need no browser.** `giodash shot` draws the frame headlessly (EGL here); the window itself was
  checked in a headless GNOME Shell with its own D-Bus session, never on the desktop.
- **Memory**, as PSS of each process tree after 15 s, both in the same headless GNOME Shell (software rendering, no
  GPU): the Gio window 103 MB, plus 36 MB for `serve` with its three simulated devices; SnmpLens as released today,
  on an empty configuration, 224 MB — 101 MB for SnmpLens itself and 122 MB for WebKit's web and network processes.
- **The size**: 1 164 lines of Go draw the dashboard (`ui.go`, `chart.go`, `format.go`), against 2 793 lines of Svelte
  and JavaScript for the real one, which does more (grouping, zoom, export, translations, the light theme) and leans
  on Chart.js besides. Gio brought 43 packages, from six modules besides golang.org/x.

- **Two defects of the application itself**, found by drawing the same snapshot again. No renderer reads the
  labels discovery writes (`Widget.OIDLabels`): Go fills them and the port wall shows instance numbers, where
  CLAUDE.md says it reads `Gi0/1`. And the bundled Server preset discovers processors by walking
  `hrProcessorLoad` itself, so its "labels" are each processor's load at bind time; the prototype ignores a label
  that is a bare number.

What remains for a person to judge: how it FEELS — the text, the scrolling, the hover, resizing the window — which
no capture shows.
