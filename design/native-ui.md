# A native interface, without a webview

What it is for: drawing SnmpLens's interface in Go, in immediate mode, and retiring Wails, the webview and the
JavaScript stack under it one page at a time. The application would be one language, the interface's logic would
run under `go test -race` like the rest, and the Linux packages would stop depending on WebKitGTK.

This file is the plan and its progress. Each step is a pull request of its own, ticked here when it is merged.

## Why

The webview is where most of the maintenance goes. From 2026-09-01 to 2026-12-08, Dependabot opened 83 pull
requests and 37 of them were the webview's: 31 npm packages, Wails twice, echo twice (it arrives through Wails's
development server and nothing else), and `setup-node` twice. The other 46 would remain without it: CodeQL, sqlite,
gosnmp, golang.org/x and the release actions. In effort the share is larger than the count: npm pull requests
conflicted with each other over `package-lock.json` (#225), each one ran svelte-check, every frontend test and a
build, and some of the work never went through Dependabot at all — the WebKitGTK workarounds (CLAUDE.md, *Linux runs
WebKitGTK*), the move to Svelte 5, the Wails CLI moved by hand in three workflows.

What the webview costs to keep, measured on 2026-12-15: 171 npm packages in the lockfile and 24 Go modules that only
Wails needs; 82 Svelte components (34 172 lines), 77 JavaScript modules (9 573 lines), 56 frontend test files; a
bridge whose contract is JSON field names checked by tests in both directions (`snmpparams.test.mjs`,
`presetkeys.test.mjs`, `dashboard.test.mjs`), and two static checks that exist because Svelte 5 removed a warning
(`compile.test.mjs`, `reactive.test.mjs`).

**Most of that only goes at the very end.** Of the 37 pull requests, 29 were the base every page stands on — Svelte,
Vite and its plugin, svelte-check, Wails, echo, `setup-node` — and it stays as long as one Svelte page does. Only
Chart.js (4 packages) and CodeMirror (8) can leave earlier, and only when the pages that use them have left the
Wails window. Meanwhile the dependency updates are grouped (#259): npm monthly in three groups, Wails and what it
brings in one.

## The framework: Gio

[Gio](https://gioui.org), v0.10.3 of 2026-09-28. Immediate mode in pure Go: vector paths and text, every frame drawn
again from the state. Windows, macOS and Linux — Wayland and X11 spoken directly, without GTK — and WebAssembly.
Text input through an IME works on Linux since v0.10.3, which the Chinese locale needs. It requires eight modules,
five of them golang.org/x, and releases about four times a year.

Rejected:

- **Fyne** (v2.8, July 2026): a stabler API and more ready-made components (tables, trees), but retained mode, a look
  of its own, and free drawing more constrained.
- **giu (Dear ImGui)**: immediate mode, but a developer tool's look, a large C++ layer under it, and poor support
  for Chinese text and IMEs. Not for an application whose users are not its developers.

## Mixing the two, and why it is two windows

A page-by-page move needs the two interfaces to coexist. Three ways to put them in one window, and none works on
the three platforms:

- **A Gio window embedding a webview for the pages not yet moved.** Impossible on Linux: gio-plugins' WebViewer
  covers Windows, macOS, Android, iOS and WebAssembly, and its maintainers do not plan Linux. Gio speaks to Wayland
  and X11 without GTK, so WebKitGTK cannot be put inside it.
- **Wails and Gio in one process.** Impossible on macOS: there is one main thread and one NSApplication, and both
  want them.
- **Gio compiled to WebAssembly inside the Wails webview.** Possible, but Gio draws with WebGL (`app/gl_js.go`), and
  our WebKitGTK runs with hardware acceleration `Never` (`internal/webview/run.go`, wailsapp/wails#2977), where WebGL is
  reported unavailable or crashes (WebKit bugs 278461 and 306993). A second Go runtime of several megabytes in the
  page besides, and interface code to rewrite at the end anyway.

**What works everywhere is two windows on one core.** The Gio window is `SnmpLens ui` (the default since step 6b), a process of its own started
from the same executable, and it drives the supervision through `internal/remote`, which already lets a window drive
the system service. A page that has moved leaves the Wails window as soon as it is ready, replaced there by a button
that opens the new window: nothing exists twice, so nothing is maintained twice. No optional "new interface
(preview)" with every page in both forms — the longer two stacks coexist, the more the transition costs.

**One deliverable** (decided on 2026-12-15): the executable carries both windows, Wails and Gio linked side by side
and only one of them started in a process — which is what macOS allows. The webview window stays the default until
every page has moved, and then the default changes; there is never a second download. Linked but not started, Gio
costs about 7 MB and, on Linux, the libraries it links (EGL, Wayland, X11's xcb and xkbcommon), which a desktop with
GTK has; its package initialisation does two things — on macOS a launch observer, on Windows the log sent to the
debugger, which `main` undoes.

## What exists

Read in the code on 2026-12-15.

- **The supervision can be driven from another process, by one host only.** `remote.Backend` — the sessions and
  their history, the journal, the notifications, the trap listener — travels over a `net.Conn` as newline-delimited
  JSON, a hello first that refuses another version or another build. `headless.Options.Control` takes a listener;
  only the system service gives one. `--headless` and the window's own engine listen on nothing (`design/mcp.md`,
  *What exists*).
- **Everything else is a method of `App`**, called by the renderer: GET, SET, walks, the MIB tree and the Library,
  the MIB editor, discovery, the port map, the topology, the simulator, the presets, backups, the updater.
- **The renderer holds state Go never sees.** 21 files of the frontend use localStorage: the targets, their
  overrides, the credential profiles and the default identifiers (sealed with a key `pkg/secrets` holds), the
  settings, the MIB folders added and the files switched on, the sources the Library asks, favourites, saved
  queries, the operations' layout. `getEffectiveSettings` and every request builder are JavaScript. A page drawn in Go
  can read none of it.
- **The translations are JSON** (`frontend/src/i18n/*.json`, 1 926 keys in `en.json`), which Go reads as well as
  JavaScript does.
- **Gio, measured in its v0.10.3 sources**: the semantic tree (`io/semantic`) is wired to Android's accessibility
  only, so no screen reader on the desktop; the headless renderer (`gpu/headless`) draws a frame to an image without
  a window, on EGL, Vulkan, Metal or Direct3D; the Wayland `app_id` is `app.ID`, settable with `-ldflags`. On Linux it
  builds with cgo against wayland-client, wayland-egl, wayland-cursor, xkbcommon, EGL and GLESv2, and for X11
  against x11-xcb, xkbcommon-x11, xcursor and xfixes (`-tags nox11` drops X11, `nowayland` Wayland).

## Decisions

Proposed on 2026-12-15, the prototype seen.

- **The state moves to Go before the pages do**, and the Wails renderer reads it from there too, so that both
  windows read one truth during the transition. The credentials included: Go resolves a target's identifiers itself
  (profile, overrides, defaults), which CLAUDE.md names a much larger change than the current custody. It is also
  what `SnmpLens mcp` needs (`design/mcp.md`, step 2), so the two plans share it.
- **`SnmpLens ui` runs the same application as the webview window**, `internal/app` in its own process with Gio as its
  `app.Desktop`: the supervision it drives is its own engine's or the service's, exactly as the webview's is, and the
  two windows are never open at once (`Lifecycle.Claim`). That changes at step 2: whichever window comes second drives
  the first one's supervision through `internal/remote` instead of being refused.
- **Pages move in the order that retires dependencies**: Monitor and the Dashboard first (Chart.js goes), then the
  MIB editor (CodeMirror goes) — the hardest page, so better to learn early whether it can be done — then the rest as
  fast as it can be done.
- **The translations stay one set of files**, where they are: the executable embeds `frontend/src/i18n/*.json`
  for the native window, which reads them in Go as svelte-i18n reads them (`internal/native/i18n`), and the parity
  test holds both.
- **The look is Lagune** (`design/visual-identity.md`, chosen on 2026-12-15): one palette, Inter and JetBrains Mono,
  worn by the webview first so that a page moving to Gio changes nothing anybody sees.
- **Gio is pinned and moved by Dependabot** like any module; it is v0.x, so an upgrade may break the API, and the
  pull request is where that is found.

## Order

- [x] **0. The application apart from its window** (2026-12-15). Nothing below the window links Wails: `pkg/snmp`,
  `pkg/network` and `pkg/updater` take what they show as functions; `internal/app` asks its window through
  `app.Desktop` and is started through a `Lifecycle` nothing binds; `internal/webview` holds Wails and GTK;
  `testdata/bound.txt` proves the renderer's surface unchanged; `internal/layering` holds the rules.
- [x] **1. A prototype: the Dashboard in Gio, driving a supervision in another process.** Throwaway, on its own
  branch and in a module of its own (`prototypes/gio-dashboard`, `require SnmpLens` with a `replace`), so that nothing
  of it reaches `go.mod`, CI or a release. A backend process (`giodash serve`: `headless.Start` with a Unix socket as
  its `Control`, simulated devices and the bundled presets bound to them), and the window, which connects, lists the
  sessions bound from a preset and draws them on the twelve-column grid: values, rates, a state, a port wall, charts,
  updated live from `monitor:samples`. And the same frame drawn to a PNG with the headless renderer, which is how the
  site's captures would be made. What it is for: judging the drawing, the text, the input and the comfort of writing
  an interface this way, before anything is committed to. Linux first.

  Done on 2026-12-15, on the branch `prototype-gio-dashboard` (never merged; its README holds the findings): it
  worked on the first run, 103 MB for the window against 224 MB for the webview's process tree, 1 164 lines of Go
  against 2 793 of Svelte for less; GNOME gives Gio no server-side decorations, so the title bar is drawn in the
  application's colours; and two defects of the webview's Dashboard came out of drawing it twice.
- [x] **1b. `SnmpLens ui` in the released executable, with the Dashboard** (2026-12-15): the prototype's drawing in
  `internal/native`, over `App` in the same process; `go build -tags nowebview` builds it without Wails, and CI does
  so on the three platforms.
- [ ] **2. Every supervision can be driven** — `design/mcp.md` step 1: the window's engine and `--headless` listen
  for their own account (a Unix socket in the data directory, a named pipe on Windows), the emitter a fan-out.
- [ ] **3. The state in Go.** Targets, overrides, profiles, settings, the MIB selection, favourites and saved
  queries kept by Go, with the credentials resolved there; the renderer reads and writes through bindings, and its
  stores become caches. The migration reads localStorage once, as the credential custody's did. Five locales;
  tests on the three platforms.

  Begun on 2026-12-15: the interface's documents are Go's (`state/`, `utils/persist.js`), read by the renderer
  before it mounts and written through, localStorage read once to hand them over; the native window loads the MIB
  selection from there, and resolves a target's identifiers as the renderer does (`internal/app/targets.go`, step
  4d). Left: a document written by Go reaching the renderer, which a page drawn in Go and changing a setting will
  need.
- [ ] **4. Monitor and the Dashboard move**, drawn in Go; the Wails window keeps a button that opens `SnmpLens ui`.
  Chart.js and its plugins leave `package.json`. (The Linux packages already carry Gio's libraries, since 1b.)

  Decided on 2026-12-15, after asking what the native window held (the Dashboard alone, read-only: about 1 800 lines
  of Go against 44 000 of Svelte, 2 of the 202 bound methods): the pages wait for what every page is built from, so
  step 4 is taken in six pull requests, each merged when it is green, a build offered to try after b, e and f.
  - [x] **a. What a page is built from** (2026-12-15): the translations read in Go, the language the settings
    name or the system's (`internal/native/i18n`, every message of every locale read as svelte-i18n reads it); the
    webview's Lucide icons, generated from `icons.js` and drawn as strokes (`internal/native/icon`); the theme and
    the first components — buttons in the stylesheet's five kinds, a segmented control, tabs that wrap, a field, a
    checkbox, badges, marks — in `internal/native/kit`, driven by tests through Gio's router with no GPU; and a
    gallery of them all (`go run ./internal/native/gallery`, `-shot` for a PNG).
  - [x] **b. The shell** (2026-12-15): the webview's header (targets, the trap listener, the simulator,
    v1/v2c/v3, settings) as the title bar, its eight tabs in its order with Ctrl+1 to 8 and their badges, the MIB
    panel on the left folding with the width (docked from 1200 dp, a rail from 900, a drawer below; Ctrl+B), the
    status bar. The header reads the settings document and the supervision every three seconds and on every event
    that changes them (`head.go`); the version switch writes `snmpVersion` into the settings with every other
    field kept (`Lifecycle.SetSnmpVersion`). What only the webview has yet — the targets, the simulator, the
    settings, the pages other than the Dashboard — says so rather than doing nothing.
  - [x] **c. The rest of the components**: menus and drop-downs, dialogs, tooltips, notifications, and the list, the
    table and the tree drawn for thousands of rows (only what is on screen is laid out). The dialog, the drop-down
    list, the fieldset and the notifications came first, with the settings that needed them (below); the context
    menu and the tree came with the MIB panel (below); then the table, before the pages that list thousands of
    rows: `kit.Table` is a table of DATA, given the text of each cell, so that what the webview's tables do is done
    once — the search (a regular expression, or the words as typed, as the webview's filter reads it, with its count),
    the sort by a header (natural: `ifIndex.9` before `.10`, an OID arc by arc), the columns dragged into another
    order, the transposition (one line per column, one column per row, the first column kept still), the copy as
    tab-separated lines the way round the screen shows it. Only what is on screen is laid out, across as well as
    down; the selection is kept by the rows' keys, so it survives a sort or a search; Ctrl, Shift and the keys work as
    a desktop list's; a menu per cell and per header. And the tooltips (`kit.Tip`, after the pointer rests, as a
    title attribute's).
  - **The MIB tree in the panel** (the user's order of 2026-12-15, with the targets and more settings sections):
    `MibPanel.svelte` whole but for the SNMP operations — the search over names, OIDs, descriptions, syntaxes and
    enumerations with its filters by kind and access, the compact view folding a chain of single children into one
    row, Expand and Collapse all, the breadcrumb, the keyboard (arrows, Enter, Home, End, `/`, `?`) and its help, the
    favourites, kept in the webview's document so the two windows share them, and the node's details. The tree is
    `kit.Tree`, which lays out only the rows on screen; its context menu, `kit.Menu`, copies an OID, a name or a
    path and adds or removes a favourite, and says the GET, the walk and the rest are the Operations page's. In the
    compact view a row names the LAST node of its chain, in both windows: the webview chose the first, which a GET
    from the row then asked for, until both were held to one rule (`utils/treeRows.js`).
  - **The settings, a section at a time**, the user's order of 2026-12-15, between c and d: the dialog
    (`settings.go`) and General first — the network defaults, the history kept, the updates, the theme, the
    language — written through `Lifecycle.SaveGeneralSettings`, which writes those fields and keeps every other,
    and applied to the window at once. A section not yet drawn says so in the dialog. Then Service (`service.go`):
    service.json, the login entry and the system service, each written as it is changed as the webview writes them;
    and with it background mode in this window (`windows.go`): Gio cannot hide a window, and Wayland has no such
    thing, so closing it in background mode ends the window and not the application, and the tray opens a new one
    over the same state. Then SNMP (`snmp.go`, `snmpview.go`): the default identifiers, the
    credential profiles with their editor and the connection test, edited as a copy that Save writes; Go reads them
    opened and writes them sealed, and has the sessions and the trap listener follow (`internal/app/snmpsettings.go`,
    `Lifecycle.SnmpIdentifiers`, `SaveSnmpIdentifiers`). Then MIBs (`mibsettings.go`): the verdicts of
    the loaded files counted, the folders with Open, Remove (asked first) and every file switched on or off, a folder
    typed, browsed or offered by the system added, Reload, and the MIB index's sources in their order with their
    names downloaded or removed — written to the webview's documents as its stores write them
    (`internal/app/mibfolders.go`); the Library's button waits for the Library. Presets (`presetsettings.go`): the
    library, a preset opened on its cost, its problems and its widgets, files and map backgrounds imported and
    deleted. Notifications (`notifysettings.go`, `notifysink.go`): the destinations with Test, the rules, the
    delivery log with its dead letters retried, the destination's editor of each kind beside the template's with
    its variables and Go's preview, and the rule's editor. Backup (`backupsettings.go`): the export with or without
    the credentials under a passphrase, a backup chosen or one a restore made first, and the restore, whose
    renderer half Go does here (`internal/app/windowbackup.go`) and after which the window reads again what it keeps
    rather than reloading. Left out on purpose: Reset and Debug, and anonymous mode, which masks what the webview shows and nothing
    of this window yet.
  - [x] **d. A target's identifiers resolved in Go** (`internal/app/targets.go`): `getEffectiveSettings` — its
    profile, its overrides or the defaults, then its transport and a port the address names — with the profiles read
    as `normaliseProfile` keeps them and the credentials opened with the settings' key, held to the JavaScript by one
    table of cases both tests read (`testdata/effective.json`, `tests/effective.test.mjs`). The targets themselves —
    the list, the groups, which group each is in — are read and changed there as `TargetManager.svelte` does, writing
    those four fields and nothing else, an override kept as written (its credentials are sealed) except where a change
    is about it. The window reaches them through `Lifecycle` (`Targets`, `ChangeTargets`, `TargetRequest`,
    `BindPreset`), and the header's Target button opens TargetManager.svelte's dialog over them
    (`internal/native/targets.go`, `targetsview.go`): the groups as tabs, a target switched on or off, labelled,
    moved, renamed, tested, given a preset or removed, the add form with Detect and the profile and preset to give,
    the import, and the questions before deleting, each change written at once. A target's overrides open under its
    row (`overrides.go`, TargetOverrideForm.svelte): the defaults, a profile or identifiers of its own, then its
    transport, read opened and written sealed (`Lifecycle.TargetOverrides`, `SetTargetOverride`); "Save as a
    profile" goes through the identifiers' save (`SaveTargetAsProfile`), so the sessions and the trap listener
    follow it.
  - [x] **e. The Monitor page** (`internal/native/monitor.go`), with the Dashboard's actions; see step 6.
  - [x] **f. The MIB tree and Operations.** The tree came with the panel (above). Operations comes in three pull
    requests, in the order the user agreed on 2026-12-15: Operations whole; then one pull request of what a day's use
    misses (a target's own identifiers and the update banner; the header's Trap item stays a status, as in the
    webview, the listener being started and stopped on the Traps tab); then a throwaway prototype of the MIB editor's surface in Gio, on a branch never merged, since it is the
    one part nobody knows Gio can do (IP-MIB's 185 KB scrolled, the diagnostics underlined at their column, IME and
    wide characters, undo, search), and what it finds decides step 5; then Traps and Events, History, and Monitor
    (step e) with the Dashboard's actions — and a build for the user to try.
    The first (`internal/app/operations.go`, `internal/native/operations.go`, `operationsview.go`): GET, GETNEXT,
    GETBULK and WALK sent to every enabled target, one request a set of identifiers as the renderer groups them,
    through `Lifecycle.RunOperation`, which remembers each in the history as the webview does. The fields fill from
    the node chosen in the tree or asked for in its menu as `OperationsPanel.svelte` fills them — a scalar's `.0`, a
    column's instance, a table's or a row's choice the walk, a field typed in kept once — with Auto GET written into
    the settings. Each target's answer is a card; a value is written as `formatValueWithEnum` writes it, an
    enumeration by name, a TimeTicks as the time it counts, a number grouped as the window's language groups it; a
    walk's varbinds are a `kit.Table`, sorted on the value the device gave, and a row's OID loads into GET. The window
    opens on Operations, as the webview does. The second (`internal/native/opset.go`): SET, sent through the same
    `RunOperation` and so through `App.SnmpSet`, which journals a refusal when the service's settings ask for it;
    confirmed as `SetConfirmModal` confirms it, "don't ask again" written as `skipSetConfirm`; its value drawn as
    the syntax calls for, and filled from a GET with Auto-fill SET. The third (`internal/native/optable.go`): a walk
    of a conceptual table drawn as the table, the node chosen or the table its first varbind belongs to, its INDEX
    decoded in Go (`MibTable`, `MibDecodeIndexes`) across every target's instances; sorted by the index's numbers,
    searched in what the rows do not show (`kit.TableModel.Also`), transposed as the webview's document says; a cell
    loaded into GET or copied; a row created in one SET with its RowStatus, or destroyed once confirmed, on the one
    target whose table it is (`Lifecycle.WriteRow`), and the table walked again. With it (`opqueries.go`,
    `oprecent.go`, `opcompare.go`): the saved queries, in the webview's document; the five newest entries of the
    history (`Lifecycle.RecentHistory`), each opening the History tab; the delta view of the targets that answered
    and a walk's matrix across them, a compared value read as a whole number in both windows. The exports (CSV,
    text, the table's CSV, "Copy for Word") came with the file dialogs, below.
- [x] **5. The MIB editor**, with whatever editing surface Gio can offer: gvcode or one of our own. Folding, search,
  completion, the diagnostics' underlines, IME and wide characters, undo; `editorcheck` rewritten against the Gio
  surface. CodeMirror leaves.
  The prototype (2026-12-15, branch `prototype-gio-editor`, never merged: gvcode v0.8.2, MIT, on Gio v0.10.3 and Go
  1.26 as SnmpLens is, adding one MIT package) answered what it was for. What works: the tokeniser's classes ported
  to Go colour IP-MIB in 1.5 ms; `AnalyseAll`'s line and column, in characters, put a squiggle under exactly the word
  CodeMirror underlines, a tab, an accent and CJK before it included; line numbers, the current line, undo grouped;
  and what the rest needs is there — a point to a position (`QueryPos`) and an overlay at one for the hover card,
  gutter providers for the problems' marks, a completion add-on, IME on the three systems. What does not, measured
  on IP-MIB (181 KB) and on a file six times its size (1 MB) — the index's modules are 18 KB at the median, 116 KB
  at the 90th percentile and 648 KB at the 99th:
  - Every paragraph is shaped up front, where CodeMirror shapes what is on screen: opened in 92 + 175 ms (0.5 + 1.0 s
    at 1 MB), and the first keystroke shapes the whole file again (180 ms; 1.1 s).
  - A keystroke lays out again what follows it: 10 ms at the top of IP-MIB, 60 ms at the top of 1 MB.
  - Every FRAME looks for the bracket matching the caret, rune by rune back to the start of the file, with no cache
    and no bound, and nothing turns it off: 30 ms a frame at the end of IP-MIB, 175 ms at the end of 1 MB, colours
    or none (`HighlightMatchingBrackets`, 99% of the profile). That one is gvcode's to fix — computed when the caret
    moves, and bounded — and decides the step: no editor ships that stutters at the end of a file.
  - The current line is painted over the gutter, so its colour must be translucent or it hides the line's number;
    a caret set before the first layout does not stay; search is ours to draw (`ReplaceAll` is all there is), and so
    are the scroll bars.
  So: gvcode, once its bracket search is fixed upstream or patched under a `replace`, for the files most people
  open, with a file past a size the editor names opened read-only or left to the webview while it remains.
  Then the first half (`internal/native/mibeditor.go`, `mibeditorview.go`, `mibproblems.go`, `smisurface.go`,
  `smitoken.go`): gvcode v0.8.2 under `third_party/gvcode`, its bracket search bounded to 4 KiB round the caret and
  its undo able to say whether there is anything to undo (`SNMPLENS.md`, each with a test). The Editor view drawn: the
  files with their verdicts and "problems only", the outline filtered, a file opened with its analysis (a draft
  recovered, an encoding chosen, one from outside), the analysis after a pause and the draft after a longer one,
  undo and redo, a snippet or a symbol inserted at the caret, Revert, a standard MIB restored, a save with its
  conflict asked about and the MIBs rebuilt once (`Lifecycle.RebuildMibs`); the problem table sorted, filtered by
  severity, copied, each finding fixed or muted, a rule fixed everywhere, the imports fixed, the file repaired. The
  colours are the tokeniser's ported and held to it by one table both tests read (`testdata/smitokens.json`), the
  underlines `cmDiagnostics.js`'s rule. The Library and the import report open a file in it.
  Then the file list's menu (`mibfilemenu.go`, `mibfileactions.go`, `mibfileactionsview.go`, `mibdiff.go`):
  `fileMenu.js` and `diff.js` ported and held to their cases, Ctrl and Shift selecting several, F2, Delete and
  Shift+F10, and every action of `FileActions.svelte` with its dialogs — rename and duplicate, delete and restore a
  deleted file, the copies of a file compared or restored into the buffer, the copy shipped compared or restored,
  switched on or off, one version of a module chosen, diagnosed, shown in the tree, its imports and importers,
  exported with its dependencies, its problems copied, opened and fixed.
  Then what CodeMirror added to the surface (`smicompletion.go`, `smihover.go`, `smisearch.go`): completion through
  gvcode's own interface with a list the kit draws, `symbolCompletions`' rule ported (two letters or Ctrl+Space,
  never in a string or a comment, fifty names); the card under a word the pointer rests on, the loaded tree's name or
  the diagnostics under it with the fix and the mute `actionsFor` offers; the search panel over the text,
  `SearchQuery`'s matching and replacement ported and held to their cases, with F3, Ctrl+G and the go-to-line panel;
  the problem table's height dragged from its grip or moved by the arrows. gvcode painted a decoration's background
  over the text, which hid every match, and now paints it under (`SNMPLENS.md`). `editorcheck.mjs` has its Gio
  counterpart, `TestTheUnderlinesHoldTheirWordOnScreen`: the same MIB, drawn off screen, each squiggle found under
  its word's glyphs, at the top and after scrolling, which CI on Linux runs rather than skips.
- [x] **6. The rest of the pages**: Operations (the table view, the transposition), Traps, Events, History, the MIB
  tree and the Library, Network (discovery, the port map, the topology), the simulator, the settings.
  Traps first (`internal/native/traps.go`, `trapsview.go`): `TrapPanel.svelte` whole. The listener
  is started with the settings' port and the users `trapUsers` builds from the settings, which the window reads
  opened (`Lifecycle.ListenForTraps`), and a user it refuses is marked on its chip with the reason, as after a save
  of the SNMP section. What arrives comes as the `newTrap` event the webview is sent, read on the emitter's goroutine
  and queued for the next frame (`model.takeTraps`), at most a thousand, newest first; while the tab is hidden the
  first of a burst is a notification and the rest "and N more", three seconds on. Each is named by the loaded MIBs
  (`GetOidDetails`, asked once an OID), filtered by text, version, type and age as the webview filters, and opens on
  its varbinds, an SNMPv1 trap's header first. The sender sends a trap or an INFORM in v1 or v2c, an INFORM never
  as v1, with the default community when the field is empty, and says whether the INFORM was acknowledged. A
  listener that cannot bind is said by its cause (`trapListenerMessage`, `utils/trapListenerError.js`'s keys).
  Then Events (`internal/native/events.go`, `eventsview.go`): `EventsPanel.svelte` whole. The journal a
  hundred at a time, newest first, filtered by Go — categories with what is left to acknowledge in each, the lowest
  severity, the search (typed, then asked after a pause), the unacknowledged — with Load more on the keyset cursor;
  a row acknowledged, rows selected and acknowledged or deleted together, the raw notification read in a dialog, the
  journal cleared once confirmed. The header and the filters stay; the journal scrolls under them. What the journal
  writes while the tab is open comes as `event:new`: a major or critical event is said wherever the window is, and
  it joins the list when the filter would list it — severity and search included, which the webview's live tail
  leaves to the next reload. The OIDs are named from the panel's tree as `resolveOidDisplay` names them.
  Then History (`internal/native/history.go`, `historyview.go`, `historydiff.go`): `HistoryPanel.svelte` whole.
  The whole history read when the tab opens, searched (OID, target, operation, error), filtered by
  operation and status, sorted by date, type, target, duration or status, twenty an page; an entry opens on its
  details and on what each target answered, in the Operations tab's cards; one deleted, several selected and
  deleted, the whole cleared once confirmed; two walks or GETBULKs picked A and B and compared, the identical OIDs
  shown on request. The recent list of the Operations tab opens the entry it names, marked for a moment.
  Then Monitor (`internal/native/monitor.go`, `monitorview.go`), the first part of `MonitorPanel.svelte`: the form
  (a name, up to eight OIDs each with its alert band, the enabled targets one by one, the version for the targets on
  the defaults, the interval) starts a session per set of identifiers through `Lifecycle.StartPolling`, which is
  `pollingStore.startPolling` in Go; a card per session, every session and not only the Dashboard's, with its state,
  its bands, a chart per OID drawn as its raw value, its delta, its rate or its response time with a line per target,
  a counter shown as its rate once, the newest hundred readings as a table, the statistics, stop, resume and remove,
  and the guardrail's question (`monitor:overrun`), which the Dashboard asks too. Its second part (`monitortiles.go`,
  `monitorcharts.go`, `monitorchannels.go`, `monitoralerts.go`, `monitorhistory.go`, `monitordoc.go`): a tile per
  target with the statistics chosen, its sparkline and its state; the series coloured by `seriesPlan`, separate or
  stacked on an axis per OID, hidden or kept alone in the channels dialog; the response time beside the chart; the
  alert timeline, the journal's incidents for the session and those journalled since; the chart's toolbar — LIVE and
  the timebases, the wheel or a drag zooming and Shift panning, a logarithmic or zero-based axis, the height by its
  handle, full screen, the visible window as CSV and the chart as a PNG drawn off screen by Gio's headless renderer;
  a past range read whole up to two hours and in about five hundred buckets beyond, charted and tabled; and the form
  and every card's view kept in the webview's own document (`snmpMonitorView`), so the two windows remember one
  Monitor. Then the desktop's notifications (`notify.go`, `notify_*.go`), as trapStore and eventsStore send them —
  a trap while the window is not in front, through a gate of ten seconds, a major or critical event every thirty
  seconds at most with the alert sound — and the form's two switches that ask for them.
  Then the files (`files.go`, `dialog_*.go`, `clip*.go`): the system's own dialogs, which `app.Desktop` asks for too
  — the FileChooser portal on Linux (`pkg/portal`), zenity where no portal answers, the common item dialog on
  Windows, AppleScript's on macOS — and every export of the pages above, written as the webview writes it (the
  cells through `csvCell`, `escapeCSV` case for case), saved where the person chose, off the frame. "Copy for Word"
  puts the table on the clipboard as HTML beside its text on Windows ("HTML Format") and macOS (the pasteboard,
  through JavaScript for Automation); on Linux Gio holds the clipboard and offers text alone, so the table goes as
  tab-separated lines, which LibreOffice pastes as a table.
  Then Network (`internal/native/network.go`, `networkview.go`, `portmap.go`, `topology.go`, `topolayout.go`):
  `DiscoveryPanel.svelte` and its four tools whole, each request built in Go as the renderer builds it
  (`internal/app/network.go`: `Lifecycle.Discover`, `MapPorts`, `MapTopology`). The discovery scans a range with the
  defaults or a profile, says how far it got, and adds what answered with the profile it answered to; ping and
  traceroute show their hops as they come. The port map reads a switch and the ARP caches chosen beside it, says what
  it is reading, and lists its ports with what is plugged into each — the rows and the CSV `utils/portMap.js`'s, held
  to it by one table both tests read (`testdata/portrows.json`). The topology walks the devices chosen to the depth
  chosen and draws them as `utils/topology.js` lays them out (`testdata/topolayout.json`: a small map lands where the
  webview puts it, a larger one within a hundredth of its size, since Go's sine and cosine differ from V8's in the
  last bit and three hundred steps carry it); the wheel zooms about the pointer, a drag pans or moves a device, a
  click describes one and its links, and the SVG is written in Go with the theme's colours, where the webview's copy
  of its own drawing leaves the stylesheet behind.
  Then the simulator (`internal/native/simulator.go`, `simulatorview.go`, `simeditor.go`, `simeditorview.go`,
  `simpicker.go`, `simcabling.go`, `simfaults.go`, `simdraft.go`): `SimulatorModal.svelte` whole, opened from the
  header. The devices by category, each started, stopped, restarted, duplicated, exported with or without its
  passwords (asked every time), edited or deleted, sent a notification on request, given its faults on the running
  device, and added as a target (`Lifecycle.AddSimulatedTarget`, `addDeviceAsTarget` in Go: the target the device's
  address with its port unless 161, its identifiers the most secure version it answers and the ones that write); the
  bench's cables, plugged from a free port of one device to a free port of another and unplugged. The editor's five
  tabs with the problems on the tab they are on (`simdraft.go`: `deviceProblems`, `devicePayload` and
  `previewPayload` ported, held to the JavaScript's cases by the tests): the model picker with its search, its
  categories, a custom model exported or deleted, models imported and a device recorded into one
  (`Lifecycle.RecordSimulatedDevice`, the request built from the target's identifiers as `recordRequest` builds it);
  the versions, the communities and the users; the destinations and the schedules; the parameters, the values of its
  own and the preview, asked after a pause and again every five seconds, the latest answer alone kept, with no
  secret sent; the faults. What Go serves — a category, a model, a parameter — names its key at run time, so a test
  holds each to `en.json`, the literal ones being the key test's.
  Then the MIB Library (`internal/native/miblibrary.go`, `miblibraryview.go`, `mibmodule.go`, `mibdiagram.go`,
  `mibdiagramview.go`, `mibimportreport.go`): the MIB tab's two views, the Editor's at step 5, and
  `MibLibraryPanel.svelte` whole. The search typed and asked after a pause, the latest answer alone kept, a page at a
  time; the states with their counts; the scope, the library or the sources too, and one source; the modules a search
  by name lacked the names of, offered to download. A module chosen is described (`MibModuleInfo`, asked again after
  every load): its file, its verdict, its identity, what the last load could not import (`dependencyRoll`), its
  revisions, its imports and importers, its copies in the sources, and its dependencies drawn as
  `utils/mibDiagram.js` lays them out — ported, and held to the JavaScript by one table both tests read
  (`testdata/mibdiagram.json`, exactly, which the topology's floating point never allowed). Switched on or off where
  the settings keep its file (`Lifecycle.SwitchMibFiles`, `folderKeyOf` in Go), something importing it asked about
  first, then the MIBs loaded; fetched from the sources one module after another, the MIB folder listed again
  (`Lifecycle.DetectMibFolder`) and the MIBs loaded, and the import report (`buildImportReport` ported, held to
  `importReport.js`'s cases) opened when there is something to read; diagnosed, exported with what it imports, shown
  in the tree. The view and the scope are the webview's documents (`snmplens_mib_view`,
  `snmplens_library_sources`); what a run-time key names — a state, a verdict, a fetch's problem, an import's
  reason, a diagnosis's stage — is held to `en.json` by a test.
- [x] **6b. The native window by default, the classic one a choice away** (the user's order of 2026-12-15, once
  every page was drawn): `SnmpLens` opens the native window and Settings › General › Interface, in both windows,
  chooses the other for the next start (`window.json`, `internal/windowpref`: not `service.json`, which the
  webview's `ServiceSetConfig` writes whole), with a restart into it. The native window introduces itself once and
  carries a button to report a problem, through an issue form (`.github/ISSUE_TEMPLATE/native-window.yml`) opened
  with the version and the system filled in; whatever is reported is fixed before step 7, which removes the
  webview. The last gaps came with it: the MIB finder, Anonymous Mode, the SNMP debug panel, Reset (which asks first,
  where the webview's acts at once), the stage's tooltip in a diagnosis, and the sizes dragged in the window kept
  (`snmplens_native_layout`). What the native window still lacks is a file dropped on it, which Gio does not
  deliver: MIBs are imported by a button, in the Library and in Settings › MIB (`mibimport.go`), which takes a ZIP
  archive as it is, since the system's dialog chooses files or a folder and never both.
- [x] **6c. The classic window only where it would open** (#377, 2026-12-25). Chosen, or needed for the hand-over from
  1.11, on a Windows computer without WebView2 and without Internet access, it closed SnmpLens at every start. The
  native window opens instead and says why; a hand-over that could not happen is owed, and tried again. No package
  carries the runtime for a computer without Internet access: the classic window is only there in case the native one
  does not do everything it should, and goes at step 7.
- [x] **6d. The classic window says that it goes** (the user's decision of 2026-12-31): v1.21 is its last version, the
  update after it is step 7. Each time it is opened it says so in a dialog (`ClassicLeaving.svelte`), with the way to
  the native window and to the issue form, and to whoever runs a screen reader it says where the other one is
  read (`InterfaceChoice.Leaving` and `Reader`). Both windows' settings and the native one's own dialogs say it too.
- [ ] **7. The end.** Two things are to be answered before it. *A screen reader* reads the native window on Linux
  and Windows, and not on macOS, which it no longer waits for (the user's decision of 2027-01-01, below). *An update from 1.11 or earlier* has its settings in the webview's localStorage, and only the classic window
  reads them (`app.HandOverDue`): without it, the native window has to read the webview's own files, or to say, as it
  says where the classic one would not open (`instead.go`), that v1.21 is to be installed first. Wails, Node, Svelte, `wailsjs` and WebKitGTK removed; the tray (`fyne.io/systray`, already
  independent of Wails), single instance, file drops and dialogs, background mode and its close decision done in Go;
  the `.deb`, `.rpm` and Flatpak depend on Gio's libraries instead of WebKitGTK; the site's captures from the
  headless renderer; CLAUDE.md rewritten where it describes the bridge.

## What it costs

- **The size.** 82 components, 77 modules and 56 test files rewritten — months of work, the largest change the
  repository has had. Two stacks maintained from step 4 to step 7.
- **Accessibility**: Gio wires its semantic tree to Android alone, so the native window hands it to the desktop itself
  (below), on Linux and Windows. Until step 7 the classic window opens while a screen reader runs, whatever the choice
  says (`internal/screenreader`, 2026-12-16); after it, nothing of SnmpLens is read on macOS until somebody asks.
- **The browser demo and the captures** in their current form. The demo could come back as Gio compiled to
  WebAssembly — a normal browser's WebGL is not WebKitGTK's — at a download several times today's; to be measured.
- **CodeMirror and Chart.js**, which came for free: search, completion, IME and wide characters in an editor, zoom
  and time axes in a chart.
- **API stability**: Gio is v0.x.

What it buys: one language; no bindings to regenerate and no JSON contract tested from both sides; none of
WebKitGTK's behaviour (CLAUDE.md lists two cases measured in 2.52); the interface's logic under `-race`; Linux
packages without WebKit.

## Later, if asked

- [x] **The browser demo in WebAssembly**: the whole application in the site's demo, `design/wasm-demo.md`.
- [ ] **A screen reader on the desktop** (`internal/native/a11y`, `.claude/rules/screen-readers.md`). Immediate mode does not
  prevent it: at each frame Gio knows where everything it drew is, and keeps it for Android. SnmpLens takes that tree, adds
  what its components say of themselves, and hands it to the system.
  - [x] Names and roles in the components, the keyboard (one stop a list, F6, dialogs that keep it), and every frame of every
    test of the window listened to (2027-01-01).
  - [x] Linux, over AT-SPI, tried with Orca 50 in GNOME, in a Flatpak's sandbox too (2027-01-01).
  - [x] Windows, over UI Automation, tried with NVDA 2026.3 on a machine of GitHub's (2027-01-01).
  - [ ] Narrator and JAWS, which ask the same questions and were not tried. Narrator does not say that it runs: nothing
    opens the classic window for it, and it has the native one.
  - [ ] macOS, over NSAccessibility, to be tried with VoiceOver: when somebody who uses it asks (2027-01-01).
  - [ ] The network map and the charts, as a list or a table, a picture having no lines to read: when asked as well.
  - [ ] What is further down a page than the window is tall, which is read as far as it is drawn.
  - [ ] Somebody who works with a screen reader, to say what we do not hear.
  - Offering it to Gio is a later thing: it reads Gio's router by reflection, which Gio itself would not have to.
