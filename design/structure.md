# How the code is built, and what would make it cleaner

Asked while the server was being made (`server.md`): does the structure need improving? This is what was measured on
2026-12-26, what the server's first step put right on the way, and what is left, in the order it is worth doing.

In short: the packages are sound and nothing has to be rewritten. The debt is in two places, the application's object
and the native window's, each grown to hold everything. The first shrinks by itself when the classic window goes. The
second is work, and can be done a page at a time.

## What there is

| | Lines of Go | Tests | |
| --- | --- | --- | --- |
| `internal/native`, the native window | 92 600 | 29 100 | 213 files in one package, and its components in 5 others |
| `internal/app`, the application | 27 300 | 15 300 | 89 files in one package |
| `pkg/simulator` | 14 900 | 5 300 | 55 files in one package |
| the other `pkg/` | 48 600 | 35 500 | 36 packages |
| the other `internal/` | 31 700 | 18 000 | 27 packages, the window's components among them |

and, for the classic window alone, 30 600 lines of Svelte, 9 200 of JavaScript and 8 500 of their tests.

## What is sound

- **The layers.** `pkg/` packages know nothing of the application and hardly of each other, there is no cycle, and
  `internal/layering` holds as tests what may depend on what. The server was added without moving one of them.
- **One application behind every way in.** The window, `--headless`, the system service, the agent's server and now the
  server for a team run the same code. The connection a window has with the system service is what a window of a team
  uses.
- **Contracts are tests**: what the renderer may call (`bound.txt`), what a window and a server say to each other
  (`protocol.txt`), the five languages, what gosnmp and gomib are relied on for.
- **Little is written twice.** No two places have more than twelve lines in common. The one thing written four times is
  reading a number or a text out of a walk (`pkg/portmap`, `pkg/topology`, `pkg/layers`, `pkg/simulator`).
- **Little is shared and changes.** Nineteen variables of the whole program are written to while it runs, each behind a
  lock or an atomic, or once as it starts; the tests pass under the race detector.
- **No forgotten corner**: not one TODO in the Go code.

## What the server's first step put right

It needed them, and somebody alone gains from nearly all of it:

- **The database has a history** (`pkg/database`). Its tables were made by whatever each version found missing, and what
  could not be added was logged and gone without: a database made before v1.5.0 and updated straight to a recent version
  has kept no reading since, without a word. The changes are numbered steps now, applied in order, each whole or not at
  all, and a real database of every released shape is taken to today's by a test. `storage.go` held 1 500 lines of
  everything; there is a file for each subject.
- **Where the data is, is said in one place** (`pkg/datadir`): eight places worked it out and ten others guessed it.
- **The settings are written aside.** Every read of one setting read all the documents from the disk, and a change was
  written and synced in the frame that made it: up to 100 ms when a target was renamed.
- **The settings' lock is the application's**, no longer one for the whole process, and General writes only what was
  changed in it, so two screens do not undo each other.
- **What is asked of a device goes through one door** (`devices`, and `place` for what takes the identifiers
  themselves), which is this computer or a server. Whoever asks does not know which.
- **The history is listed without its results**, and the readings of a session are read when it is drawn, where all of
  them were read again each time one started or stopped.
- **Who writes in SQLite waits in turn.** Three writers at once had one write in eighty fail after five seconds, a trap
  among them.
- **The files are written through one door** (`shelf.go`): a MIB, a picture, a preset, each whole or not at all, and
  never over what somebody else wrote since it was read. Two MIBs that name no module no longer take each other's place
  when they are imported together.
- **A form sends what was changed in it**, so two of them open at once do not undo each other.
- **What the network's tools send goes through one door too** (`NetTools`), and the traceroute needs no program on
  Linux, where few systems have one.
- **What was changed as the window closes is written**: a map arranged at the last moment was lost.
- **An error is worded in one place** (`u.reason`), and what it is, is a code and not its text (`engine.CodeOf`).
- **Smaller**: what is typed in the MIB editor goes where the caret is, where a letter could land a few places away; an
  answer that came as a connection ended is no longer lost; the names given to OIDs are asked again once other MIBs are
  loaded; an identifier that cannot be read is no longer taken for none; "Stop all" says which sessions did not stop; a
  control drawn as off can no longer be pressed.

## What is worth doing, in this order

### 1. Take the classic window out

Nothing else removes as much: 48 000 lines, Wails, WebKit, npm and its audits, the bindings, the rules held to Go by
seven tables both sides read, 30 seconds of each build. It is step 7 of `native-ui.md` and waits for the native window
to have been trusted for a while. Two things come out of it for the structure:

- **`App` and `Lifecycle` become one object.** `App` has 380 methods. 160 are exported because Wails gives each to the
  renderer, and 138 more are on `Lifecycle` because they must not be, most of them one line that calls the first. With
  no renderer there is one list. Eleven of the bound methods are called by nobody today, and 22 by the Svelte window
  alone.
- **`internal/app` can then be cut**, which Wails forbids now: a bound method has to be on `App`. What a team is
  answered (5 400 lines), the MIBs (4 200), the simulator (3 100) and what the agent is answered (2 400) each have their
  own state and use little of the rest.

### 2. Cut the native window into packages

`ui` has 1 592 methods, in a package of 213 files. What it costs is not the reading, since the files are well named: any
change compiles the 92 600 lines again (58 s of processor, 16 s of waiting, 50 MB of cache each time: 35 GB in five days
of work), every name is shared by everything, and a page can reach into any other.

- **First, what does not touch the window.** 22 200 of its 70 900 lines of functions, 31 %, use `ui` neither themselves
  nor through what they call: 7 900 of the map's (44 %), 2 200 of the editor's, 1 800 of the dashboards', 1 760 of the
  MIB pages'. They can move as they are, tests included: layouts, groupings, exports, the SMI tokeniser, completion.
  Nothing visible changes and nothing has to be redesigned.
- **Then what a page may ask of the window**, as one small object in place of all of `ui`: the theme, the language,
  saying something, doing something aside and coming back, saving a file, the roles. Each page already has its own
  state, and says what it asks of the application in an interface of its own (26 of them), so this is what is missing.
- **Then the pages**: the map (23 100 lines, a quarter of the window, 120 of its objects used from elsewhere), the
  dashboards (8 000, 35), the MIB editor (6 900, 29), the simulator (4 200, 11). The simulator is the easiest and a good
  first try; the map is the one that gains most.

Worth doing before the window is compiled for a browser (`server.md`, step 3), and not all at once: each move is a pull
request of its own that changes no behaviour.

### 3. Cut `CLAUDE.md`

It is 3 630 lines and 340 KB, read whole at the start of every session. What concerns one directory alone can sit in
that directory, where it is read when somebody works there: the native window, the simulator, the MIB engine, the
releases. What everybody needs — the commands, the layers, the rules that lose alerts when they are broken — is a tenth
of it.

### 4. The long functions, as they are touched

8 000 functions, 113 of more than 100 lines, 22 of more than 150. Some are lists and are fine long: the tables of a
simulated server. Those that decide much are worth cutting the next time one is opened: `diagramOf` (407 lines,
92 branches), `ui.shortcuts` (70 branches), `Table.Update` (64), `portmap.Build` (60), `model.onEvent` (55),
`ui.updateSimulator` (54), `restoreArchive` (53).

### 5. Reading a walk, once

The four copies above become one small package, with the index of a row, which each reads for itself as well.

## Small faults found on the way

They are in the released version. Put right here since:

- **Two boxes of Settings › General did nothing in the native window** and are gone: "Save received traps between
  restarts", which nothing has read for a long time in either window, and "Auto-resume polling sessions on startup",
  whose real switch is in Settings › Service.
- **A second window of the same account** opened on the Operations tab, which said nothing. It says why now, and shows
  nothing else.
- **"Data retention" is applied only by "Clean up now"** in a window alone, and each day by a server: the setting says
  which.
- **Five functions called by nobody**, not even by a test, are gone.

Left, since each is a choice to make:

- **Whether a window alone should apply its retention each day**, as a server does. It deletes readings people may
  believe they keep.
- **About twenty functions only their own tests call.** Most say something of the package they are in; a morning's
  sorting.
- **The editor's surface is a copy of gvcode with four changes** (`third_party/gvcode`). They are worth offering to its
  author, the one about typing first, or each version will have to be carried by hand.
