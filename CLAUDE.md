# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

SnmpLens is a cross-platform SNMP MIB browser / network-management desktop app built with **Wails v2**: a Go backend and a Svelte 5 + Vite frontend compiled into a single native binary. The Go module is `SnmpLens` (see `go.mod`); the frontend lives entirely under `frontend/`.

## Commands

```bash
wails dev                 # hot-reload dev server (regenerates Go→JS bindings, then runs vite + Go)
wails build               # production binary → build/bin/
wails build -platform linux/amd64 -tags webkit2_41   # Linux REQUIRES the webkit2_41 build tag
wails build -platform windows/amd64
wails build -platform darwin/universal
```

Frontend-only scripts (run from `frontend/`): `npm run dev`, `npm run build`. You normally don't invoke these directly — `wails dev`/`wails build` drive them via `wails.json`.

```bash
go test -tags webkit2_41 -count=1 -run '^TestEveryModelFeedsItsPresets$' ./pkg/simulator/   # one Go test
cd frontend && npm ci                 # once: the frontend tests need node_modules
node tests/profiles.test.mjs          # one frontend test, from frontend/
npm test                              # all of them, from frontend/
npm run check                         # svelte-check --fail-on-warnings, from frontend/
```

**A fresh checkout does not compile as `./...`.** `main.go` embeds `frontend/dist`, which is gitignored, so anything
naming the root package fails with `pattern all:frontend/dist: no matching files found` until `wails build` has run
or a placeholder is there: `mkdir -p frontend/dist && echo '<!-- placeholder -->' > frontend/dist/index.html`. A single
package under `pkg/` or `internal/` needs neither. `-tags webkit2_41` is for Linux; CI passes it there and nowhere else, and runs
Node 22. Anything that builds the root package or `internal/native` on Linux — `wails build`, `wails dev`, `go build
./...` — needs `libgtk-3-dev`, `libwebkit2gtk-4.1-dev` and `pkg-config` for the webview window, and Gio's headers for
the other (`libwayland-dev libegl-dev libvulkan-dev libxkbcommon-x11-dev libx11-xcb-dev libxcursor-dev
libxfixes-dev`; `-tags nox11` builds without the last four, Wayland only): `.github/linux-deps.sh` is the list. The
other packages build and test without any of them. `go build -tags nowebview .` builds the executable without Wails,
WebKit or `frontend/dist`, which opens the native window whatever it is asked, and `CGO_ENABLED=0 go build -tags
serveronly .` the one that opens none: the server several people share, `--headless` and `mcp`, with nothing to install.

`go run ./tools/cataloguecheck <directory>` validates a catalogue of contributed simulator models and
dashboard presets — the shape [SnmpLens/snmplens-community](https://github.com/SnmpLens/snmplens-community)
has — by BUILDING each one through `pkg/simulator` and `pkg/preset` rather than reimplementing their rules: a
checker that drifts accepts what the import then refuses. That repository's workflow checks out both and runs
it on every pull request.

The Go toolchain is pinned by the `toolchain` directive in `go.mod`, and every workflow reads it with
`go-version-file` rather than naming a version — one source of truth. It matters: Go supports only the two most
recent majors, so a project sitting on an older one stops receiving security fixes without anything failing.

Security workflows: `codeql.yml` (SAST for Go and the frontend, weekly as well as per-push, because a query added
after a commit lands would otherwise never see it), `dependency-review` on pull requests (govulncheck reports on
what is already merged; this blocks it before), `govulncheck`, and `npm audit --omit=dev --audit-level=high` — which used to
end in `|| true` and therefore never failed. `ci.yml` also runs twice a week on main with nothing pushed, so the
two that float check a merged commit against advisories published since, and the caches below are read often
enough that GitHub does not evict them after seven quiet days. Actions are pinned by commit SHA, with Dependabot configured for
gomod, npm and github-actions, because pinning without something to move the pins just freezes them.

CI verification gate (`.github/workflows/ci.yml`, all run from repo root):

```bash
go vet -tags webkit2_41 ./...
go run ./tools/testrun -race -tags webkit2_41 -also third_party/gvcode ./...   # on ALL THREE platforms, not just Linux
staticcheck -tags webkit2_41 ./...                  # PINNED: honnef.co/go/tools/cmd/staticcheck@v0.8.2
go vet -tags serveronly . && staticcheck -tags serveronly .   # the server alone, built for amd64 and arm64
go mod tidy && git diff --exit-code go.mod go.sum   # go.mod must stay tidy
go build -tags webkit2_41 ./...                     # the tripwire, see below
govulncheck -tags webkit2_41 ./...
```

The same workflow also runs `wails build` on all three platforms and, on Linux, `npm run check` and `npm test` from
`frontend/`, `node tools/genbridge.mjs tools/screenshot-spec.json && node tools/editorcheck.mjs` (the editor's
underlines, in Chrome), `node tools/nativedemo.mjs --check` with the js build vetted, linted and its storage and
engine tested (the browser build, see **The project site**), `node tools/check-assets.mjs` (what `docs/` names is committed),
`node tools/sitemap-lastmod.mjs --check` (the sitemap's dates match git), `node tools/doctoc.mjs --check` (every
documentation page carries the menu its one list writes), `node tools/docsnext.mjs` (what the pages say to the window that
shows them is well formed) and `node tools/actionpins.mjs` (one SHA per action).

**What only touches the site is built and tested on Linux alone** (`changed` in `ci.yml`, `tools/siteonly.mjs`): the pages are
embedded, and the same on every platform. The list there is of what is known to be so, and anything else runs everything. A
merge still waits for a word of Windows and macOS, which `same` gives by the same names: never give it a fixed name, since a
skipped check counts as passed. Such a commit of `main` is green whatever the one before it was on Windows: a release is
tagged on a commit whose three platforms ran.

Four jobs are the server's. `postgresql` runs on PostgreSQL 14 and 18 every package whose tests ask `pkg/database/dbtest`
for a database, found by that and not listed; `SNMPLENS_TEST_POSTGRES`, the address of a server, does the same at a desk,
and without it they run on SQLite alone. `container` builds the image and runs it as `compose.yaml` says to
(`tools/composecheck.sh`). `directories` starts a Samba domain controller and an OpenLDAP and runs on them the tests of
coming in by one: `pkg/directory`'s, and those of the others that say Directory in their name.
`pkg/directory/directorytest/run.sh start DIR`, then `SNMPLENS_TEST_DIRECTORIES=DIR`, does the same at a desk. `provider`
is the same with a Keycloak, for `pkg/openid` and the tests that say Provider or Browser: `pkg/openid/openidtest/run.sh
start DIR`, then `SNMPLENS_TEST_PROVIDER=DIR`.

Three of the Go lines are load-bearing in a way the obvious version is not.

**The tests run on every platform we ship.** They used to run on Linux alone "to avoid redundant runs", and they
are not redundant: `pkg/autostart` is an HKCU Run key, a LaunchAgent and an XDG entry; `pkg/secrets` is DPAPI,
the Keychain and a file backend; `pkg/network` runs `traceroute6` on macOS and `tracert` on Windows, and sends the
datagrams itself on Linux. Three implementations behind one interface, one of them ever exercised. The trap-listener race
reproduced on Linux and never on Windows; the converse is as likely and would have been as invisible.

**`go build` before `govulncheck` is a tripwire, not ceremony.** govulncheck's analysis is only as complete as
the packages it manages to LOAD, and it does not fail when one does not build — it reports on the rest and
prints a clean bill of health. The security job had neither the `frontend/dist` placeholder nor the GTK/WebKit
headers, so on Linux the main package dropped out of every scan it ever ran. Reproduced by deleting
`frontend/dist`: `go build ./...` fails on the embed while `govulncheck ./...` answers "No vulnerabilities
found" and exits 0.

**staticcheck is pinned and govulncheck is not**, deliberately and in opposite directions. A linter that floats
fails a commit that changed nothing when a new check lands; a vulnerability scanner that is pinned reports an
old world. Dependabot does not see versions inside a `run:` step, so staticcheck is bumped by hand.

The **Wails CLI** sits in the same blind spot (`go install …/cmd/wails@vX` in `ci.yml`, `release.yml` and `upgrade.yml`) and
costs more there: it generates `frontend/wailsjs/runtime`, the JavaScript half of the bridge whose Go half is the
library in `go.mod`, and on a mismatch `wails build` prints a warning and builds anyway. Dependabot moves the
library alone, so `internal/webview/wailscli_test.go` fails until every install names the version `go.mod` requires.

The three Linux jobs of `ci.yml`, and CodeQL's Go analysis, install GTK and WebKit through `.github/linux-deps.sh`, from the Actions cache
when it holds the packages. The Ubuntu mirror took 21-41 s on an ordinary day and 172 s to 26 minutes on others,
with more runs cancelled. The key carries the runner IMAGE version, so a replay with `dpkg -i` meets the same
installed packages apt chose for, and a failed replay falls back to apt. `release.yml` deliberately does not use
it: a cache entry can be written by any code running in a CI job on `main`, and `dpkg` does not re-check what apt
verified, so the job that builds the signed binaries installs from the mirror every time.

Each Go job of `ci.yml` keeps its OWN Go caches (`go-<os>-<job>-<go.sum>-<sha>`, restored from the newest of the
same job, saved by runs on main only, never by a pull request), with setup-go's off. setup-go keys by OS and go.sum alone, so the three
Linux jobs shared one entry, written by whichever finished first and never refreshed until go.sum moved: the race
test build restored the security job's plain one. Measured on Linux: the Wails CLI install went from 23 s to 2 s
and `wails build` from 34 s to 6-11 s; macOS and Windows, with one Go job each, were unchanged. On Windows
`GOCACHE`, `GOMODCACHE` and `GOTMPDIR` are on D:, the workspace's disk, set before anything asks `go env` for them:
the job went from 221 s to 122 s, most of it in tests that write files (internal/app 103 s to 46, pkg/storage 76 s
to 21).

What a job saves is what its run used and nothing of the runs before (`.github/go-cache.sh`): carried from commit to
commit, the quality job's was 3.4 GB, a minute and a half to restore, and GitHub, which keeps 10 GB for a repository,
evicted the small jobs' within the hour.

**The tests are run by `tools/testrun`**, which compiles them once and deals them, twenty-five at most a process, to a
few more processes than there are processors: `go test` gives a package one process, and the window's six hundred
lasted alone. So **a test may share the machine with others of its own package**: an address, a port or a file that is
not its own is a test that fails now and then. A port comes from `pkg/testport`, which holds blocks of them for a
process: one asked of the system and let go of was another's a moment later, and a device a test had stopped answered
(`ownNetworks`, in `internal/app`'s `TestMain`, keeps the simulated networks apart). With `-race` it leaves out of the
detector what is others' and only computes (`unwatched`: SQLite, Argon2, what compresses, the shaping of text), which
was three quarters of what the server's tests took. A package holding a generic function cannot be on that list, and a
test says so: the linker keeps one copy of `sync.Map` for the whole program, and one compiled without the detector has
it report races there are not. Argon2 is asked for a twenty-fourth in a build with the detector (`work_race.go`, in
`internal/accounts` and `pkg/backup`); what a released one asks is held by a test CI runs without it.

**No test holds the machine to a speed.** What must happen is waited for half a minute, which only a test that fails
waits; what must take less than something is given five tries (`momenttest.Within`), or is measured against itself at
another size; and where silences are waited for beside answers, the wait is doubled until they come
(`momenttest.Patiently`). A GitHub Mac is three processors shared with others, and stops for seconds.

**A run that had no machine is run again by itself** (`no-machine.yml`), and only then: GitHub gives up a job that waited a
quarter of an hour for a Mac. A test that fails is never tried again.

**A test never writes in this account's own configuration.** An `App` with no `configDir` uses the real one, and a test
that saved a target through one added it to the settings of the SnmpLens installed on the machine. A test's `App` is
given a `configDir`, and `internal/app`'s `TestMain` points `os.UserConfigDir` elsewhere for one that forgets.

Go unit tests live beside the code they cover (`go test ./...`, run in CI). They target
the logic that is subtle and easy to break silently — storage pragmas/migrations, aggregation, threshold
semantics, the poll clock, counter-wrap maths — not coverage for its own sake.

Two of them guard what gosnmp does, in the two ways that are available. This repository states gosnmp's
behaviour rather than assuming it, and most of those statements can be ASSERTED against gosnmp itself:
`pkg/snmp/gosnmpcontract_test.go` pins the debug log's wording, the version strings the Traps tab filters by, and
a user table that accepts a user which can never authenticate, the way `informack_test.go` already pinned a
handler's right to decline an acknowledgement. A test beats a citation wherever one is possible, because it is
re-checked on every commit and fails on the upgrade rather than on whoever next reads the paragraph — and because
a sample copied into a comment rots invisibly: the one that stood in for `SafeString` claimed
`SecurityModel:UserSecurityModel` long after gosnmp had started printing `SecurityModel:SnmpV3SecurityModel(0)`,
and nothing noticed, since the redaction keys on the Community field either way.

What cannot be reached through the exported API stays a cited observation — that the receive loop is one
goroutine, that `listenUDP` dereferences a failed type assertion anyway — and those rot just as quietly: two
bumps carried gosnmp from v1.43.2 to v1.45.0 with every citation left naming the old one and nothing failing,
since a bump touches `go.mod` alone. So `pkg/snmp/citedversion_test.go` pins every `gosnmp vX.Y.Z` in the tree to
what `go.mod` requires. An upgrade fails there, which is the moment to re-read the cited source and confirm the
claim before moving the number.

The frontend tests are `cd frontend && npm test`. Three of them check a contract that crosses a language
boundary and has no other symptom: `presetkeys.test.mjs` (every `errf` message and widget kind `pkg/preset` emits
has an `en.json` key, with the placeholders the `Args` map supplies), `dashboard.test.mjs` (the widget dispatch
names every kind Go serves — one it does not renders as nothing at all), and `series.test.mjs` (one plan decides
every chart colour; there were four rules and they disagreed whenever OIDs had uneven target counts). `polling.smoke.mjs` runs the real `pollingStore` against a stubbed Wails
bridge under node — it exists because a `ReferenceError` on that path once disabled all monitoring silently (the
outer `try/catch` swallowed it) and neither the Vite build nor `go vet` can see that class of bug. `i18n.parity.mjs`
checks that the five locale files carry the same keys and the same placeholders; svelte-i18n falls back silently,
so a locale can drift for months and only be noticed by whoever reads that language.

Two of them are static checks over the components, and both exist because SVELTE 5 REMOVED THE WARNING that used
to do the job. `compile.test.mjs` fails on a name nothing declares: Svelte 3 reported that as
`missing-declaration`, Svelte 5 reports nothing under any compile option, and the reference survives as a bare
global read that throws the first time its branch is evaluated — so the check now looks for the free identifier
in the code the compiler emits. `reactive.test.mjs` fails on a rendered expression that depends on state it does
not name: Svelte 3 recomputed every `{@const}` and block expression on any update, so a function reaching for
instance state was re-run often enough to look correct, while Svelte 5 tracks what the EXPRESSION reads and a
read inside a callee is not one. Eight of those were in the tree at migration time — the visible one rendered
`ifTable` with a column headed "Index" holding the raw instance, which is precisely what decoding an INDEX
exists to replace; the rest simply stopped updating, including the enum formatter that decides between `6` and
`ethernetCsmacd(6)`. The rule the test enforces: **a function called from the markup takes what it needs as
arguments.** Two exemptions are deliberate: event handlers, because reading instance state is what a handler
does and reporting them takes the count from 8 to 82; and `const`, which cannot be reassigned. `export let` is
NOT exempt — props are the state most likely to arrive after the first render, and forgetting that
`ExportNamedDeclaration` wraps the declaration hid half of them.

The integration tests talk to a real agent — the simulator, run in-process by `pkg/simulator/simtest` — so they
run on every build and every platform. They used to need the Python agent and `SNMPLENS_TEST_AGENT`, and in
practice ran nowhere. `pkg/monitor`'s poll a simulated server, and a 32-bit counter that wraps every two seconds
to prove the delta goes through the wrap; `pkg/snmp`'s run every operation and a discovery scan against simulated
devices. `internal/app/integration_test.go` follows one thing through several features at once: a model identified, a
preset bound and polled with every OID answered; a band crossed, journalled and delivered to a webhook; a device
going down and coming back; a switch's notifications in every version, journalled as coming from the switch and
routed; a request SnmpLens sends with the wrong community coming back as the device's authenticationFailure; a v3
session outliving the device's restart. What a feature does on its own is tested beside it — these are for the
seams between features, which no package owns.

Beyond that, correctness is verified by the build + `go vet` + `staticcheck` passing, and by manual testing
against the application's own simulated devices — the **Simulator** in the header, see **The simulator**: a
Linux server on `127.0.0.2` answering v2c `public` is one click, **Add as target** the next, and its Data tab
previews every OID it answers. The Python agent that used to be `tools/snmp_test_agent.py` is gone: it served
five interfaces where one simulated Catalyst serves thousands of objects that agree with each other, and since the
integration tests moved to `simtest` nothing ran it.

## The Wails bridge (most important architectural fact)

The frontend calls Go through auto-generated bindings in `frontend/wailsjs/`, which is **gitignored and regenerated by `wails dev`/`wails build`**. Consequences:

- Adding a Go method changes the generated module's EXPORTS, which hot module replacement cannot patch: a page
  that already imported it fails with "does not provide an export named X", which reads like a missing method
  rather than a stale tab. `vite.config.js` forces a full reload when anything under `wailsjs/` changes.
- The public API surface is the set of exported methods on the `App` struct in `internal/app/` — EVERY exported
  method, which is why the lifecycle (starting, stopping, the close decision) is on `Lifecycle`, a second value
  `app.New` returns and nothing binds: a method of `App` would be callable from the renderer. Each becomes a
  callable JS function (e.g. `import { SnmpGet } from '../wailsjs/go/app/App'`); the directory is named after the
  Go package. `internal/app/testdata/bound.txt` lists the set, signature for signature, and `bound_test.go` fails
  on a method that appears or changes: one added on purpose is listed with `-update-bound`.
- That includes the methods PROMOTED from an embedded field: `App` embeds `engine.Backend` (see **The supervision
  engine**), and every method of that interface is bound as if `App` declared it — which is why what the
  application reaches and the renderer must not (`remote.Host`: journalling an event of the window's own, creating
  a preset's session) sits on a second interface that `App` holds as a field and does NOT embed.
- The root package holds only what the binary embeds — `mibs/`, `presets/`, the translations and the tray artwork in
  `embeds.go`, `frontend/dist` and the GTK window's icon in `webview.go` — because
  `//go:embed` cannot reach above the directory of the file it sits in, and hands it to `webview.Run` as `fs.FS`, after
  `cli.Run` has had the command line (`--headless`, `--help`). Tests in `internal/app` read the same directories
  from the tree (`repo_test.go`: `repoRoot`, `mibs`, `presets`).
- After changing any `App` method signature or any Go struct that crosses the bridge, you **must** re-run `wails dev`/`wails build` to regenerate bindings before the frontend can use them. A fresh checkout has no `wailsjs/` until the first build.
- Request params are passed as structs defined in `pkg/snmp/params.go` (`SnmpRequest`, `SetRequest`, `GetBulkRequest`, etc.). The frontend constructs matching plain objects in
  `frontend/src/utils/snmpParams.js`, and the JSON field names are the whole of the contract.
  `frontend/tests/snmpparams.test.mjs` compares the two, per struct and with embedding resolved,
  in BOTH directions — because both failures are silent. A key Go does not declare is discarded by
  `encoding/json`, so a renamed `retries` becomes zero retries; a field Go declares that the renderer
  never sets arrives as the ZERO VALUE, so a forgotten `port` is port 0 and gosnmp fails somewhere
  far from the cause. Neither shows up in a build or a lint. `V3Params` is the one whose tags are
  CAPITALISED (`json:"User"`), matching the renderer exactly rather than relying on
  `encoding/json`'s case-insensitive fallback; the test pins that too.
- **Numeric serialization gotcha:** `formatSnmpValue` in `pkg/snmp/client.go` converts `*big.Int` to `int64`/`uint64` before returning. This is deliberate — raw `*big.Int` serializes as an object across the bridge and breaks frontend numeric parsing / chart rendering. Preserve this when touching SNMP value handling.

## The window is apart from the application

One executable, two windows over the same application: `SnmpLens` opens the one SnmpLens draws itself with Gio, the
default, unless Settings › General › Interface chose the classic one, drawn in a webview, which v1.21 is the last
to carry and says so each time it is opened (`ClassicLeaving.svelte`; `design/native-ui.md`, step 7). The choice is `window.json` beside
`service.json` (`internal/windowpref`), read before either window exists — not a field of `service.json`, which the
webview's `ServiceSetConfig` writes whole — and an absent, unreadable or unknown one is the native window, which every
build carries; `SnmpLens ui` and `SnmpLens webview` open one this once. `cli.Window` reads which; `main.go` opens it,
and `webview.go` — the built interface and the GTK window's icon embedded, Wails linked — is left out of a build
tagged `nowebview`, CI's proof that nothing else needs Wails. While a screen reader runs, the classic window opens
whatever the choice says, unless the command line names one (`internal/screenreader`: AT-SPI's
`ScreenReaderEnabled` on Linux, `SPI_GETSCREENREADER` on Windows, NSWorkspace's VoiceOver on macOS): the native
one is read on Linux and Windows so far (`.claude/rules/screen-readers.md`), and the webview by all of them.

**The classic window is opened only where it would open** (`internal/windowpref/opening.go`, `Decide`, pure and tested;
#377). On Windows it needs the WebView2 runtime, and Wails, not finding it, offers to download it and ends the process
when that fails: offline, SnmpLens closed at every start without a word. So `main.go` asks first (`webview.Ready`, the
loader's own answer, its oldest version held to Wails's by a test), opens the native window instead and has it say why
(`app.Options.Instead`, `internal/native/instead.go`), once a start until the person keeps this one; the settings do
not let it be chosen where it would not open. A runtime that is there and does not start ends the process too, so
`windowpref.Open` leaves `classic.opening` in the configuration directory, under a lock that a process gives up by
dying, until the page is drawn (`OnDomReady`): found with the lock free, the last start did not open one. A screen
reader is the exception: it reads the classic window alone, which opens whatever is known of it, and Wails's question,
a system dialog a reader reads, is asked in the application's words. `tools/upgradetest/classic.ps1` hides, breaks and
puts back the runtime on a Windows runner (`upgrade.yml`). No offline package carries the runtime: that window goes at
step 7.

**An update from 1.11 or earlier is handed over first** (`app.HandOverDue`, `InterfaceHandedOver`). Those versions
kept the interface's documents — the settings with the targets and their credentials, favourites, saved queries —
in the webview's localStorage, which the native window cannot read, and the classic window copies them into `state/`
when it starts (`persist.js`). So an installation with no `window.json`, a MIB folder or a database, and nothing in
`state/` opens the classic window once, HIDDEN (`StartHidden`), and its renderer goes no further than handing over
— the legacy settings key of a version before 1.5 with it (`handOverLegacyKey`) — before `InterfaceHandedOver` writes
`window.json` and starts the native window. A renderer that cannot read Go's documents, or says nothing within
twenty seconds, leaves the classic window shown and the next start tries again. Every native start writes the
default choice where none was ever written (`windowpref.Settle`), or the second start of a new installation would
be taken for an update. Where the classic window would not open, the hand-over is OWED (`windowpref.Owe`, in
`window.json`) and tried again at each start: the native window has written documents of its own by then, which win over
the webview's, so the two are laid together once (`InterfaceBringOver`, `internal/app/bringover.go`) or the earlier
targets would stay behind for good. With nothing in WebView2's folder (`webview.Kept`), `--headless` having made the
directory, nothing is owed.

**The way back to the classic window is in both windows, and so is the way to report** (`internal/app/interfacechoice.go`,
`internal/native/interface.go`, `settings/GeneralSettings.svelte`): `InterfaceSet` writes the choice at once,
`InterfaceRestart` starts this executable again told to wait for this process (`--after-update`, the updater's
wait: both windows hold a lock an account has one of; then the window's lock itself, `dirlock.WaitFree`) and then
quits — in a Flatpak through the Flatpak portal's `Spawn` (`flatpak.Spawn`), a sandbox of its own, since a child of
this process dies with this sandbox's process namespace and cannot see this process's ID, so it waits for the lock
alone; never `flatpak-spawn`, which waits for what it started and kept the old sandbox up beside the new one — and the
report opens
`.github/ISSUE_TEMPLATE/native-window.yml` with the version and the system filled in — and nothing else of the
machine; `TestTheReportFormHasTheFieldsTheAddressFills` holds the form's ids to the address, since GitHub ignores a
parameter no field has. The native window introduces itself once (`Lifecycle.Welcomed`, kept in the same file): what
it is, that nothing was lost, where the classic one is, the form; a button in its header opens the form too.

`internal/app` is the application and imports nothing of Wails or Gio; `internal/webview` is the webview window —
`Run`, the Wails options, the GTK calls, the window's size — and the only package below the root that may depend on
Wails; `internal/native` is the other, and with the packages below it the only code that may depend on Gio, and
runs the same `App` in its own process (`internal/layering` holds all three as tests, over `go list`, and that the
`nowebview` build links no Wails). `internal/windowid` is the name both windows go by on Linux. What the application asks of a window is
`app.Desktop`: saying what happened (`Emit`), the file dialogs, the browser, showing, hiding, quitting, and the
light or dark title bar; `internal/webview` implements it over the Wails runtime, a test runs with none, and an
interface drawn without a webview implements its own (`design/native-ui.md`). `App` holds it unexported, so the
renderer cannot reach the window's calls through a bound method. One window per account, of either kind
(`Lifecycle.Claim`, a `window.lock` beside `engine.lock`): two would each start the simulated devices set to start,
each write `simulator.json` and each put up a tray icon. Wails's single-instance lock sends a second webview to the
first, but neither window sees the other kind, so the one that comes second says so and opens nothing — the native
window in its own page, the webview in a dialog. Gio's package initialisation, linked into every build, sends the
log to the debugger on Windows when the process has no standard error, as a GUI program never has; `main` sets it
back before anything is written. The packages below take what they show as
functions — the SNMP client's emitter, a traceroute's hop callback, the updater's `Hooks` — because one that
reached for the runtime was handed, in a run with no window, a context the runtime did not issue, which it answers
by ending the process.

**What the native window is built from** (`design/native-ui.md`, step 4a). `internal/native/kit` is the theme and the
components — a page asks for a button, a field or tabs and never draws one — tested through Gio's router with no GPU,
and shown together by `go run ./internal/native/gallery` (`-shot kit.png` draws one off screen, through EGL).
`internal/native/icon` draws the webview's Lucide icons from `frontend/src/icons.js`, generated into `lucide_gen.go`
by `go run ./internal/native/icon/gen` and held to it by a test. `internal/native/i18n` reads the webview's locale
files, which `main.go` embeds, as svelte-i18n reads them: a message asked for without values, or one it cannot
format, is shown as written. Every key the window asks for is a literal, and `keys_test.go` holds each to `en.json`.
**It carries the Chinese it is written in** (`kit/faces.go`, #345): Noto Sans SC cut to the characters of `zh.json` by
`kit/fonts/han.py`, to be run again when a message needs another, which a test says. Left to Gio's search of the
system's fonts, a character at a time and at one exact weight, the interface had holes on macOS, two faces in a word on
Windows and no Chinese at all in the browser demo. A text with any character past the embedded ones, which a device or a
person wrote, is drawn whole by the system's families, named in order (`FaceFor`) and set on Inter's line (`onLine`),
since a font's own line may be half as tall again. A face is cut WITH the space: one after a Chinese word is drawn by
that word's face, and was a hole as wide as a character. So a text is drawn through `kit`'s labels and fields, never
with a typeface of its own. **A control that is off is drawn without its Clickable** (`pressed`, in the kit): Gio's
`Disabled` keeps events from what is READ with that context alone, and a page reads its buttons at each frame with its
own, so what was merely laid out in a disabled one was faded and still pressed. **What it says to a screen reader, and
where the keyboard goes**: `.claude/rules/screen-readers.md`, for whoever adds a page or a component.
The shell is the webview's (step 4b): its header as the title bar, its eight tabs and shortcuts, its MIB panel
folding with the width (`panel.go`: docked from 1200 dp, a rail from 900, a drawer below) and resized from its edge
within the webview's bounds, by the pointer or the arrows. What the header shows is
read through `Lifecycle` (`Settings`, `TrapListenerRunning`) and the bound methods, and the one setting it writes,
the version, is written into the settings document with every other field kept (`setSetting`): the renderer's
sealed credentials are in the same document.

**The settings come to the native window a section at a time** (`settings.go`, Ctrl+, or the header's button): General,
SNMP (`snmp.go`, a copy written by Save, not offered at all over credentials that cannot be opened), Service and
Agent (see **The agent's server (MCP)**). `internal/app/windowsettings.go` reads the document as `withDefaults` does — a field of the wrong type takes
its default and the rest are kept — and writes only the fields a section owns (`changeSettings`, refused over a
document it cannot read; General writes only what was changed since it was opened, `SaveGeneralSettings(was, is)`),
within the bounds the webview's inputs have; `TestTheWindowReadsTheWebviewsDefaults` holds
its defaults to `settingsStore.js`. Two rules of the window are Gio's and easy to break. **Its own keys are read after
everything is laid out**: a key goes to the first `gtx.Event` of the frame that asks for it, focus or not, so an open
list must read Escape before the dialog reads it as Cancel. **An overlay knows where it is only through `Theme.Root`**,
a handler over the whole window that every press reaches (Gio delivers a press to the enclosing areas' handlers
too): a select's list opens above its field when there is more room there, as a native one does. What a goroutine
finds comes back through `model.post` and `model.tell` (a notification), never by writing the window's state.
Background mode comes to it with the Service section (`windows.go`): Gio cannot hide a window, and Wayland has no
such thing, so closing it in background mode ends the WINDOW and not the application — `Lifecycle.HideOnClose`
decides, as it does for the webview's `OnBeforeClose` — and the tray's "Open SnmpLens", or a hidden start that finds
no tray, opens a new one over the same state. Meanwhile the header is not read, only what the desktop is told, and a
window that opens reads it first (`freshHead`). A release newer than this copy is announced under the header as
`UpdateBanner.svelte` announces it (`update.go`), looked for at start when the settings ask and from General's button,
and installed from there; a copy a package manager owns is told what updates it instead (`managedNotice`, the
managers' names held to `utils/updateManager.js`). Its notes are the release's Markdown read as far as notes are
written (`notes.go`: headings, lists, paragraphs, bold, code, a link as its text) and drawn by `kit.Rich`, a
paragraph of spans broken where its text has a space; the webview's are still shown as written.

**The other sections act at once, as the webview's do** — MIBs, Presets, Notifications and Backup, each written as it
is changed, never by Save. MIBs (`mibsettings.go`) changes the selection document `mibPathsStore` writes
(`internal/app/mibfolders.go`: a folder added, removed, switched whole, every field it does not own kept) and the
sources the finder asks (`orderedSources`, `setSourceOn` and `moveSource` ported beside a test), and loads the MIBs
again only when asked, as the webview's Reload does. Models and pictures (`presetsettings.go`) is the map
backgrounds and the way to the page of the models. Notifications (`notifysettings.go`, `notifysink.go`) is the
destinations, the rules and the delivery log, and the destination's editor beside its message's, previewed by Go
after a pause in typing, the latest answer alone kept; a field the form does not show is kept as it was read.
**Backup's renderer half is Go's here** (`internal/app/windowbackup.go`): `collectRendererState` and
`applyRendererState` over the documents Go keeps — the credentials opened, taken out by `fields()`'s keys
(`credentialSlots`) and sealed again under this machine's key on the way back, never written in the clear — and,
since a window drawn by Gio cannot reload as the webview does after a restore, `afterRestore` closes the settings and
reads again what the window keeps: the theme, the language, the documents (`adoptDocuments`, what the start reads),
the MIBs and the targets.

**The MIB panel is the webview's** (`mibtree.go`, `mibview.go`): the tree the load returns, searched and filtered by
`filterTree`'s rule, compact by default, with its breadcrumb, keyboard, favourites and details; what a node offers
is `utils/mibNode.js`'s lists, held to them by `mibnode_test.go`. The favourites are the webview's document
(`snmplens_favorites`, written through `StateSave`), so the two windows keep one list. The first rule above would bite
here, and wherever something has the keyboard under a menu: an open `kit.Menu` has its keys read by `Theme.Root`,
before anything of the window, or Up and Enter would move the tree under it.

**The tree can be divided by module** (`mibmodules.go`), this window's own and off until asked for, in the menu of
the button beside the search (`panelhead.go`: whatever is done to the whole tree goes there), kept in the layout document
as is what was unfolded (`mibkept.go`): under each module what it defines and the path down to it, a node
several modules define under each (`Node.Modules`, the definition in use first). Its nodes are copies, made only once
asked for. `byOID` stays the tree the load returned, so a node looked up there reaches the tree through `choose` or
`inModule`, which give its copy, and what is unfolded is kept per module (`openKey`). Each kind has an icon and a
colour (`rowIcon`, `kit/hue.go`), a column of its row's INDEX a key.

**The Targets window is this window's own** (`internal/native/targets.go` for its state and what is done,
`targetsview.go`, `targetdetail.go`, `targetbulk.go`, `targetadd.go`; `design/targets-window.md`), over
`app.TargetBook`: what there is on the left, the table, and on the right the target open, those ticked or those being
added. A change is written through `Lifecycle.ChangeTargets`, which writes the fields the targets are and keeps every
override as written, its credentials sealed. A field of the panel is written when it is LEFT (`updateTargetFields`, read
before anything that may open another target), and what is done to several only by Apply. **The row open and the rows
ticked are apart** (`TableColumn.Tick`, in the kit: a row merely pressed is not ticked). `d.rows` is worked out again at
the end of `updateTargets` alone, since the table's events name rows of the last frame; which columns there are depends
on the room and on what there is to say, so the sort is kept by column and not by place. A test's result (`u.checks`) is
the window's and not the document's, and goes when the address or the identifiers change. A target's identifiers are
resolved in Go (`TargetBook.Access`, `Lifecycle.CheckTarget`, `BindPreset`; see **Credential profiles**), and
`Lifecycle.DetectTargets` asks addresses not added yet with every one the person keeps, in a discovery's two phases. Its
own identifiers and transport are edited in its panel (`overrides.go`), read opened and written sealed
(`internal/app/targetoverride.go`): a field left off is not written, a port the address names is never overridden, and
"Save as a profile" is the identifiers' save, so the sessions and the trap listener follow it as they do the SNMP
section's.

**Where a target is** (`internal/app/targetplace.go`, #370) is `targetLocations` in the settings document, by address,
which the classic window does not show and must keep (`withPlaces` in `utils/targets.js`: it renames and deletes targets
too), as it must `targetAssets`, what a register of assets calls each (#429), and `targetSince`, when each was added and how:
fields of their own, since an earlier version writes the places whole (`.claude/rules/targets-window.md`). What the device declares, sysLocation, is another thing and is never written over it.

**A width is set by a line** (`internal/native/edged.go`, `kit/tablewidth.go`): `edged` is the handle of the MIB panel
and of the two sides of the Targets window, and every `kit.Table` has one at the end of each header but the last, whose
column takes what the others leave. The columns before the one dragged are held as drawn, or one that grows would give up
its room and move the line away from the pointer; those after it share what is left, then the table scrolls. A width is
kept by the column's `ID`, or its title, since which columns there are changes. A double press gives the first width back.
A table whose page calls no `Update` reads its own events when it is drawn: a dozen of them had headers that said they
were pressed and never sorted.

**The Operations tab is the webview's** (`internal/native/operations.go`, `operationsview.go`, `opset.go`), for GET,
SET, GETNEXT, GETBULK and WALK so far: sent through `Lifecycle.RunOperation` (`internal/app/operations.go`), one request
a set of identifiers as the renderer groups the targets, and remembered in the history as the webview remembers it. An
operation may be for some targets alone (`app.Operation.Targets`, those isolated, `isolate.go`): gone, it is refused and never
sent to all of them. The fields follow the node the tree chooses as `OperationsPanel.svelte`'s do, and a value is
written as its MIB says to (`resultText`, `.claude/rules/values.md`), a number grouped as the window's language does. A SET goes
through `App.SnmpSet`, so a refusal is journalled as the webview's is, as the MIB's syntax and only for an object whose
access writes; it is confirmed first unless the settings say `skipSetConfirm`, and its value is drawn as the webview
draws it (a two-valued enumeration as a switch, `isBooleanEnum`'s pairs; any other as a list; a number or a text). A
walk of a conceptual table is drawn as the table (`optable.go`, `operations/tableRows.js`'s rules), its INDEX decoded in
Go, and a row is written to the one target whose table it is (`Lifecycle.WriteRow`), never to every target: index 3 of a
table on another device is another row. The saved queries are the webview's document (`snmplens_saved_queries`,
`opqueries.go`); the recent history reads the newest entries alone (`Lifecycle.RecentHistory`, a `Host` method, so the
five come across the service's pipe and not every walk ever kept); the comparisons are `ResultsComparison.svelte`'s
(`opcompare.go`). A translucent fill in Gio is blended in linear light, so a `-subtle` colour at a tenth is a third of
it to the eye: what the stylesheet washes, the window mixes over its background (`kit.Mix`, whose first colour is the
one weighed).

Its page is this window's own: two lines, everything else in the panel of one of two buttons, and what was read by instance, as
a table or raw. What to know before changing it is in `.claude/rules/operations.md`. A walk is offered on a scalar and a column
too (`offersWalk`), and one column's is drawn as the index and that column (`columnAlone`): the others were not read.

**Three things of the Operations tab are this window's own** (`oprefresh.go`, `opfile.go`, `app.Operation`). A GET's
field may hold several OIDs (`SplitOIDs`), read in one request (`GetMany`) so that they are one instant of the device: a
list like a walk's, an OID in error a line of type `Error` that costs the others nothing. Put together by hand or with
"Add to the GET", they are left alone by a click in the tree. A GET or a table reads itself again at the period chosen,
a period after the last answer ENDED, only while the tab is drawn, and `Quiet`, or it would fill the history. It is
taken in place, card by card, so the tables keep their order and their search; a round the device misses leaves the last
values with the reason; and nothing is read, nor taken, while a row's menu is open, since a menu is about a row by its
PLACE and one of its actions destroys the row. A walk is opened from a file (`Lifecycle.OpenWalk`, the simulator's reader
with wider bounds) and saved as a `.snmprec`: `snmp.Result` keeps an OCTET STRING's octets in an unexported field for
that, since what is shown of a binary string cannot be read back. A file has no device, so nothing that would send is
offered on it (`opShown.file`), and a table chosen in the tree is drawn from the file.

**An operation is followed, and stopped** (`design/operations.md`, `oprun.go` in `internal/app` and `internal/native`,
`pkg/snmp/watch.go`): past 400 ms the page says what each device is doing, and Execute has become Stop, of one device or
of all. What was waited for is given up at once because the socket is closed under it (`dial`): gosnmp looks at its
context between two attempts and not while it waits. A walk that did not reach its end keeps what it read
(`BulkResult.Partial`, a watched run's only: whoever does not watch would take the part for the whole), says why, and is
gone on with from each device's last object or discarded; whole, it is one entry of the history. A part is in no
comparison, where what it did not reach would read as what the device has not. A SET let go of may have been taken all
the same, and says so. Each operation has a timeout of its own in Settings › General (`operationTimeouts`, empty for the
general one, a target's own coming first), and a walk a longest time. A table read again by itself is read whole or not
at all (`Quiet`), and stops being read once something else is asked.

**How many values a walk asks for at once is the device's to bear** (`walkRepetitions`, #388): 50 unless the settings,
the target's own (`targetOverrides[address].walkRepetitions`) or the WALK form say otherwise, in that order, since some
agents leave a large GETBULK unanswered. It travels as `SnmpRequest.Repetitions`, which the renderer has no part in
(`json:"-"`), and `dial` gives it to the session, so every walk obeys it, a page of the agent's and a table's rows
included. A GETBULK ticked "to the end of the subtree" IS a walk, sent as one with the repetitions typed: what follows,
stops and goes on with a walk is then the same code. The classic window has no field for it and must keep it.

**The Traps tab is the webview's** (`internal/native/traps.go`, `trapsview.go`). The listener starts
on the settings' port with the users `trapUsers` builds from the settings opened (`Lifecycle.ListenForTraps`), and the
reception strip marks a user it refused, as after a save of the SNMP section. A notification arrives as the `newTrap`
event the webview is sent: `model.onEvent` runs on the trap listener's own goroutine, which reads nothing more until
it returns (see **The trap path**), so it parses the payload and queues it (`takeTraps`, at most a thousand) and the
frame does the rest — naming, the toasts while the tab is hidden, the list.

**The Events tab is the webview's** (`internal/native/events.go`, `eventsview.go`): the journal
asked a page at a time with the filter Go applies (`EventsQuery`, the keyset cursor for Load more), acknowledged,
deleted and cleared through the same bound methods. What is journalled while it is open comes as `event:new`, queued
as a trap is; a major or critical one is said wherever the window is, as `eventsStore`'s `announce` says it, and one is
added to the list only when the filter would list it (`liveMatches`, the SQL's conditions, severity and search
included, which the renderer's `matchesFilter` leaves to the next reload). A title is the stored key in the window's
language, or the English written at insert. On a server an event says who acknowledged it and who sees to it
(`EventsTake`: taken, given back, taken over); what others do comes as `event:changed`, and the events listed are asked
again by their IDs, never taken out of the list because the filter would no longer list them. The incidents a person keeps
beside it have a file of their own, `.claude/rules/incidents.md`. So do the maintenances, during
which nothing is sent of some devices, `.claude/rules/maintenance.md`.

**The History tab is the webview's** (`internal/native/history.go`, `historyview.go`, `historydiff.go`): the
history listed when the tab is opened (`RecentHistory`), a long entry without its results (`storage.HistoryCut`), which are
read when it is opened, compared or exported (`HistoryEntry`): two thousand walks were tens of megabytes, all of it
parsed to show a list. It is filtered, sorted and
paged by twenty as `HistoryPanel.svelte` does, deleted and cleared through the same bound methods. An entry opens on
what came back, drawn by the Operations tab's cards (`resultCards`, the varbinds alone: `plain`), read back from the
JSON the history keeps — a walk's varbinds as results, a whole number as the integer it was (`fromJSON`), or a
counter would read `1.234567e+06`. Two walks are compared as `DiffModal.svelte` compares them, OID by OID in numeric
order. An entry of the Operations tab's recent list opens the tab on it, as `highlightId` does, with the filters
emptied: the webview's start empty each time its panel is mounted, these are kept.

**The Monitor tab is this window's own** (`internal/native/watch*.go`, `models*.go`; `design/monitoring.md`): a line a device,
the device beside the list, the same list by what is watched, "Watch…", and the models, which are the presets by another
name. What to know before changing any of it is in `.claude/rules/monitoring.md`. The model holds every session with each
reading's target, delta and response time, the newest 450 per target, and what `monitor:overrun` last said of a session
until it recovers. What a session has stored is read when it is first drawn (`model.wantLocked`, `reload.go`): with every session
read at the start, a window forty sessions away over a bad line was not to be used for a minute. A chart is a line per
target in the order they first answered, coloured by `seriesPlan`'s rule (`chartparts.go`), and is worked out when it is laid
out and not before. The PNG is the chart drawn again off screen by Gio's headless renderer (`chartpng.go`): recorded on the
window's goroutine, since the shaper is the window's, and rendered on another. A click that changes what the page is takes
effect from the next frame (`model.post`): the frame reading it is already drawing the page as it was.
`Lifecycle.StartPolling` (`internal/app/polling.go`), `pollingStore.startPolling` in Go, is what "Keep watching" starts from a
device's sheet and the traffic view.

**The Dashboard tab is this window's own by now** (`internal/native/dashboard.go`, `dashwidgets.go`, `dashview.go`,
`dashseries.go`, `dashoptions.go`; `design/dashboards.md`). What a widget draws is a list of `reading`s, each with its
session, its device and its own widget, and never a list of OIDs: port 3 is one OID on eight switches. The devices of
one preset are a `board` of their own beside each device's, by `dashboardGroup.js`'s rule (`groupKey`: the file and the
drawing, options included, OIDs left out). A widget's options are set over it (`widgetForm`), offering what
`preset.ViewTakes` allows its kind and nothing else, with the card drawn as it would be; a form opened and saved
untouched writes the widget it was opened on, which a test holds over every bundled preset. Saved over several devices
it is written to all or to none, since devices drawn differently are no longer one board.

A chart's period past what the window holds (450 readings a target) is read from the database, **one question a
session and period for every curve** (`readBack`), because what a question costs is going through the session's
readings once, 2.5 s over 2.9 million. It comes in at most three hundred steps, each an average between its lowest and
its highest, and the readings since are folded into the last step, which was read half way through (`past.samples`,
which replaces pointers and never writes through them: the steps are kept). It is read again before the readings held
stop reaching back to it. The wheel scrolls the page and does not zoom here, where a page is made of charts.

**A dashboard is made and arranged on its own page** (`dashedit.go`, `dasharrange.go`, `dashadd.go`, `dashnew.go`).
"Edit" opens a `boardDraft`: a list of steps, each never written once it is one, for undo and redo, drawn by the page
over the readings there are (`over`, in `snapshot`), and written to every device at once by Save, or to none. A card
held is moved by `dasharrange.go`, pure and tested: what it lands on goes down, worked out each time from where
everything was when the drag began, or passing over three widgets would scramble them; and the rows keep their heights
meanwhile, or what is under the pointer would move because of it. The page is laid out from `f`, so whatever changes
the draft in a frame says so (`boardDraft.rev`) and `f` is taken again: drawn from the one before, a widget just added
was a cell with no drawing. "Add a widget" (`addForm`) reads the device as objects are chosen (`Lifecycle.ReadWidget`,
which GETs what is fixed and walks the columns, once), proposes the kind that suits them (`suited`), shows counters by
the second, and binds the result with the very functions a preset is bound with, for each device drawn together. A
column found by itself gives its rows no name: the load a processor had at that moment is not what it is called.

**A dashboard of several devices is no document: every device's session carries its part of it**
(`SessionPreset.Board`, the same for each; `Widget.Part`, one number for one widget in each device it is of). A session
is one device's, with its credentials, its history, its incidents and its guardrail, and a document naming readings of
other sessions would be broken by whoever deletes one. Side by side (`sideBySide`) the parts are lists of one length, a
widget a device has not being `Absent` in its own, so everything drawn from a group draws them; what is written leaves
those out (`present`). A device joins with the widget it is chosen for, in every step of the draft (`join`), and leaves
with its last (`staying`): its session is stopped and stays by itself, since saving a page must not delete readings. A
text is every device's, and keeps none. Saving creates the sessions of those that joined after the others are written,
and undoes both when one fails. The devices ONE preset was bound to are not this: the same page for each, they take no
other device (`boardDraft.open`).

**Seven of the thirteen kinds are drawn by this window alone** (`dashgauges.go`, `dashtable.go`, `dashstates.go`,
`dashnotes.go`): a gauge, a ranking, a table, states over time, an availability, the device's events, a text. What a
state was is COUNTED a step (`MonitorLoadStates`, one row a step and state) and never averaged, half way between up and
down being no state, and a widget with no words for its states asks only whether the device answered. A time nobody
read is drawn as a gap and counts neither way: SnmpLens closed is not a port down. A share is cut and never rounded up
(`shareText`), or 99.996 % would read 100 % beside an outage. The events are asked of the journal by device, again when
something is journalled and at most every few seconds (`eventsPause`), since a storm of traps is journalled by the
thousand. A text is the update notes' Markdown (`notes.go`), whose links are their text: a preset is somebody else's
file, and has nothing to click. A title over no text is a heading.

**The desktop is told as the webview tells it** (`internal/native/notify.go`, `notify_*.go`): a trap while the window
is not in front, the first of ten seconds at once and the rest as one "and N more"; a major or critical event at most
every thirty seconds, with the alert sound — `traps.nativeNotifications`, `monitor.systemNotifications` and
`monitor.alertSound`, the last two the Monitor form's switches. Decided on a goroutine of its own and not in a frame
(`desk`), since a hidden or closed window draws none and a notification is for exactly then; what reaches the system
goes through `notificationText`, notifyText.js case for case, since part of it is what a trap's sender wrote. Linux
asks the desktop's notification server over D-Bus, with a default action so that a click raises this window rather
than starting the desktop entry; Windows shows a toast under the webview's AppUserModelID and activator, never through
go-toast's PowerShell fallback; macOS AppleScript's `display notification`, the text as the script's arguments.

**The Network tab is the webview's** (`internal/native/network.go`, `networkview.go`, `portmap.go`, `topology.go`): the
discovery, ping, traceroute, the port map and the topology, each asked through `Lifecycle` with the request Go builds
as the renderer builds it (`internal/app/network.go`: the scan's profile, `getEffectiveSettings` per device, the
template a neighbour nobody listed is asked with). What a scan says of itself arrives as the webview's events
(`discoveryProgress`, `portmap:progress`, ...), kept by the model (`netProgress`). The port map's rows and CSV are
`utils/portMap.js`'s and the layout is `utils/topology.js`'s, each held to the renderer by a table both tests read
(`internal/native/testdata/portrows.json`, `topolayout.json`) — the layout within a hundredth of the map's size, not
to the bit: Go's sine and cosine differ from V8's in the last bit, and three hundred steps carry it. Each product
is rounded on its own (`topoHypot`, `float64(a*b)`), because arm64 fuses a product and a sum into one rounding and
macOS drew a device of a small map a whole unit away. The map's SVG
is written in Go with the theme's colours.

**Its tools are a list that drops over the page** (`internal/native/netlist.go`, `design/network-list.md`), by what each
is for: no row of views, no tabs in a tool, and no column that would take its width from the map. `netKinds` is the one
table of them: a new tool is a line of it, with an id that is kept (`nativeLayout.NetworkTool`) and what it can be given
from what is typed there. It opens at the first visit, then when the tab is pressed again (`Choice.Again`) or by the
tool's name, which begins the page, and the map's own bar on the map. The MIB tree is folded on this tab unless it is
unfolded there (`panel.there`).

**A discovery tries several identifiers in this window** (`snmp.DiscoverWith`, `Lifecycle.Discover`): those the person
already holds, the defaults and the profiles ticked, and never a list of usual communities. An address is tried in two
phases, each sent at once since a wrong community is met with silence: the SNMPv3 users, then the communities only where
no user was accepted, because a community travels in clear and a device that knows a user need not be shown one. The
first answer is kept after a moment for those before it in the list, and the attempts given up have their socket CLOSED,
gosnmp not looking at its context while it waits; `scanSockets` bounds what is open. A device that gives its engine ID
and accepts no user is said to be there (`AnswersV3`). What is added to the targets carries the profile it answered to.

**The IP scanner is this window's own** (`internal/native/ipscan.go`, `pkg/ipscan`, `NetTools.ScanIPs`), a view of the
Network tab beside the discovery, which finds what answers SNMP and nothing else: an echo (pro-bing, as the ping) and
a TCP connection to each port asked, a host there when any is answered — a connection REFUSED included, since only a
host sends the reset (`netaddr.Refused`: WSAECONNREFUSED on Windows is not `syscall.ECONNREFUSED`). A system that refuses
the echo's socket is said once and the scan goes on with the connections. The range is counted from the prefix before
anything is listed (`MaxHosts`, 65 536), the probes in flight are bounded (`maxSockets`, under macOS's 256 open files),
reverse DNS asks only what answered, and the MACs come from the system's table read once at the end, as each system
writes it (`/proc/net/arp`, `arp -an`, Windows' `arp -a` without a console), parsed by pure functions held to samples.
The webview has none of it: nothing is added to the window that step 7 removes. The browser demo answers that a page
reaches no network of its own (`system_js.go`).

**The ping says each echo as its fate is known** (`internal/native/ping.go`, `pkg/network/ping*.go`,
`NetTools.Ping`): a count of echoes or until Stop, at an interval, each waiting its own timeout, of a size and with DF
set for an MTU test — or TCP connections timed to a port, for a host behind a firewall that drops ICMP, a reset
counted as an answer as the IP scanner counts it. pro-bing knows one deadline for the whole ping, so each echo's is
kept beside it (`echoPing`): a lost echo is said when its timeout passes, and a counted ping ends once every echo has a
fate rather than at pro-bing's deadline. An echo that cannot leave is a reply and not the ping's failure: pro-bing
gives up on the first send that fails, retries the same sequence on the next, and with DF a size above the path's is
`EMSGSIZE`, said as too big to send unfragmented. pro-bing sets DF on Linux alone (`DontFragmentSupported`), so the
box is not offered elsewhere. The statistics are one rule (`PingTally`) for the window, counting every reply, and the
table keeps the newest thousand, following the end unless scrolled from it (`Table.Follow`). The classic window's
`NetworkPing` is the same ping, a second apart, said at the end.

**Routes, and the path on the map, are this window's own** (`internal/native/routes.go`, `topopath.go`, `pkg/routes`,
`Lifecycle.ReadRoutes` and `RouteTo`, `design/routes.md`). The view reads whole tables, the newest of three first, and an
older one only while no IPv4 route was found. The path never reads a table: the index of each begins with the destination,
so `RouteTo` asks a GETNEXT for every prefix the address is in (`routes.Question`), a few requests on a router of a hundred
thousand routes. `ipRouteTable` is indexed without the mask, so what comes just before a destination is asked, and the mask
read says which prefix it is. `routes.Follow` is pure: which device has an address is the map's to say, the nearest one
when several do, and an end is `Lost` only when a device said so; one that does not answer is where knowledge ends. A
path names a device by the address it is asked at, since a node's ID changes when a neighbour becomes a target.

**So is the VPN view** (`internal/native/vpn.go`, `vpnview.go`, `vpndetail.go`, `pkg/vpn`, `Lifecycle.ReadVPN`,
`design/vpn.md`), which reads several devices as Routes does, through the same code (`devicereads.go`, `reads[T]`).
`pkg/vpn` is pure: which tables each make has, Cisco's flow monitor and FortiGate's, and what their rows mean. Each value is
shown under what the device gives it FOR: of one SA it gives the direction, the SPI, the protocol and the status, and the
algorithms, the counters and the age are its tunnel's. What is not given is named, a number the MIB has no name for is
shown alone, and a Cisco lists a tunnel only while it is up, which is said, or an empty list would read as all being well.

**And the clocks** (`internal/native/clocks.go`, `clocksview.go`, `pkg/clocks`, `Lifecycle.ReadClock`, `design/clocks.md`):
what time each device says it is, over the same shared code. The time is asked in a request of its own, since the
difference with this computer is only as good as the time the answer took, and that doubt is carried with it
(`Date.Within`): a clock is off when it is by more than the limit AND the doubt. One given without a zone is shown and never
compared. How a clock is kept is read by `layers.ReadTime`, as the map's services are, and a device with neither NTP MIB
is "not said", never synchronised. When the devices that follow a server agree with each other and not with this computer,
this computer is what is said to be wrong (`ItIsYou`). They may be compared with a time server the settings refer to
(`referenceUpdate`), asked by the computer that reads the devices, since it is that one's clock they were read against. The
supervision may ask those servers by itself, again and again (`internal/engine/timewatch.go`, `App.followTime`), and
journals one that gives no time and its own clock when that is off.

**Traffic is this window's own** (`internal/native/traffic.go`, `pkg/traffic`, `Lifecycle.ReadTraffic`): what goes
through each port of a device and how much of its speed that is, both ways apart, with the errors as a share of the
packets. It reads while the view is drawn and stores nothing; a reading long after the last begins again, or the
average of an hour would be shown under a title that says now. 64-bit counters where the device has them; a speed
nobody knows gives bits per second and no percentage, never 0 %. **"Keep watching"** makes a session of the ports
ticked, with the very formulas the view shows (`UseFormula`, `ErrorsFormula`, held to its figures by
`internal/app/traffic_test.go`) and a band on each: that is when it is a history and an alert. A formula cites only
the counters the device answered, or it would never have a value. A 32-bit counter goes round in 34 s at 1 Gbit/s, so
a period that would miss it (`Port.Follows`) is refused before the session starts.

**The tools that look further have a file of their own**, `.claude/rules/network-tools.md`: what they share, the DNS
analyser, the IP scanner's services, the syslog test, the DHCP servers. Like the ping and the traceroute they are asked of
`Lifecycle.NetTools`, this computer's or a server's (see **The server**).

**Wake-on-LAN and the subnet calculator are this window's own** (`internal/native/nettools.go`,
`design/network-tools.md`). The magic packet goes to the broadcast address of EVERY network of the computer (`Wake`):
one to 255.255.255.255 leaves by a single interface. Nothing answers it, so the window says where it was sent and
never that the machine woke. A sleeping machine answers no scan, so those kept are a document (`snmplens_native_wol`,
carried by a backup), and the IP scanner's rows keep one while its MAC is known. The calculator is
`pkg/netaddr/subnet.go`, pure.

**So are its time servers** (`internal/native/timetool.go`, `timereport.go`, `timeview.go`, `pkg/ntp`,
`design/ntp.md`), on one page: an analysis in NTP versions 1 to 4, its NTS when a box is ticked, a load test; and this
computer answering as one, in the Simulator (`timeserve.go`), since that is one more thing it pretends to be. `pkg/ntp` is written here over the RFCs because what it reports is what a client library throws away: a kiss, a
wrong digest, an answer to another question. A finding (`pkg/finding`) is a code with its arguments, worded by the
window alone (`findingText`), and `TestEveryFindingIsSaid` holds every code of the package to a text. What a tool that
ends with a report shares with the others is `tool.go`: what goes on and is stopped, the verdict above the details, the
report copied or saved; a tool with a file of its own is a `netPage` (`netpage.go`), and a line of `netKinds`.
- **The bounds of a load are in `pkg/ntp/load.go` and are no settings**: a private address or a network of the computer
  that sends (`ErrNotYours`), 100 000 requests a second, five minutes, its own source address. It is said and confirmed
  before anything leaves; in a team it is an administrator's.
- A silent server is asked again, later: ntpd drops what comes faster than its limit without a word, and read as silence
  that was "no such version" or "wrong key" (`patience`, `Hurried`).
- A domain controller's signed time (MS-SNTP) is not offered: it signs with the password of whichever account is named.
- Listening answers private addresses only, on this computer whatever the team, and stops with the window. A key typed is
  kept nowhere, and in no report.

**A device's sheet is this window's own** (`internal/native/sheet.go`, `sheetview.go`, `pkg/devicesheet`,
`Lifecycle.ReadDevice`): one page about one device, opened from its row of the targets or of a discovery — with the
identifiers it answered to there — or from a neighbour on the port map or the network map. It is read a section at a
time and shown as it comes: what the device is first, and a device silent there is asked for nothing more; the
interfaces twice, since a rate needs two readings; the processes and the software when their page is opened. A
section the device does not give is named at the end, or "no disk" would read as an empty one; one that failed half
way keeps what it gave. `pkg/devicesheet` is pure and says which objects a section asks for. The memory's cache is
taken out of what is used, net-snmp counting it there. Each share carries the formula a session computes it with, so
"Keep watching" alerts on the very figure shown (`TestEverySimulatedDeviceHasASheet` holds the two together on every
model); a share no formula says, a disk past 2^31 blocks, has no box to tick.

**The simulator is the webview's** (`internal/native/simulator.go` and the `sim*.go` beside it), opened from the
header over the bound methods the webview calls. The form is `utils/simulator.js`'s, ported pure (`simdraft.go`:
`deviceProblems`, `devicePayload`, `previewPayload`) and held to its cases by the tests; "Add as target" and recording
a device are built in Go as the renderer builds them (`internal/app/simtarget.go`: `addDeviceAsTarget`, through
`sealedOverride`, which `SetTargetOverride` shares; `recordRequest` from the target's identifiers). A category, a model
or a parameter names its key at run time, which the key test cannot read, so `TestEverySimulatorKeyBuiltIsTranslated`
asks `en.json` for every one `pkg/simulator` serves. Its generated networks are this window's own (see **The simulator**),
and so is the page of a device (`.claude/rules/simulated-devices.md`), where its faults are too.

**Choosing among many targets is one component** (`targetpick.go`: a map's devices, the port map's gateways, the
Monitor form). Up to forty, a chip each, as `TargetChips.svelte`; past that a chip a group, which switches it whole, a
search, and only the chips of what the search finds or of what was chosen one by one.

**The MIB Library is the webview's** (`internal/native/miblibrary.go`, `miblibraryview.go`, `mibmodule.go`), the MIB
tab's first view. Every state is Go's, read through `MibLibrarySearch` and
`MibModuleInfo` as the renderer reads it, and what the panel decides is `utils/mibLibrary.js`'s, ported and held to its
cases. The dependency diagram is `utils/mibDiagram.js`'s layout in Go (`mibdiagram.go`), held to it EXACTLY by one
table both tests read (`testdata/mibdiagram.json`): the layout is integer steps and averages, with nothing for the
last bit of a sine to differ in. A module is switched where the settings keep its file (`Lifecycle.SwitchMibFiles`,
`folderKeyOf` in `internal/app/mibfolders.go`, which `setSwitched` does in the renderer's store), then the MIBs are
loaded; a fetch from the sources is `MibIndexFetch` one module after another, then `DetectMibFolder` and a load, and
its import report (`mibimportreport.go`, `buildImportReport` held to `importReport.js`'s cases) opens when it has
something to say. Each load's diagnostics are kept by the tree (`mibTree.load`), since the Library and the report both
read them. The verdicts after a load are asked off the window's goroutine: the first after a load analyses every file.

**MIBs are imported by a button here** (`internal/native/mibimport.go`), since Gio delivers no file dropped on the
window: in the Library and in Settings › MIBs, through the system's dialog, then as `handleFileDrop` does — the
folder listed again and the MIBs loaded when something was written, a notification, and the report when it needs
reading, drawn over whatever is open. Any file may be chosen (`Pattern: "*"`): most MIBs have no extension, and a
system given one list of types — macOS, a browser — is given none when a filter takes any file (`typesOf`), or
those would be left out. A report lists every module, thousands for an archive, and reads the clicks of the rows it has
drawn alone (`clicked`). The editor's question is drawn over the finder and the report, which open files in it: under
them, a file opened from a report over unsaved changes asked where nobody could see.

**The MIB editor is the webview's** (`internal/native/mibeditor.go`, `mibeditorview.go`, `mibproblems.go`), the MIB
tab's second view, over the bound methods `MibEditorPanel.svelte` calls: the MIB folder's files with their verdicts,
the file open analysed after a pause in typing and kept as a draft until it is saved (`draftKey`: a file from outside
under its path), a save that found the file changed on disk asked about, then the MIBs the settings keep rebuilt once
(`Lifecycle.RebuildMibs`). The problem table, the file list and the outline are `problems.js`, `mibVerdict.js` and
`Outline.svelte` ported and held to their cases; a fix writes into the buffer as one undoable edit; the muted rules
are the webview's document, given to Go before any verdict is judged. The surface is **gvcode** (`smisurface.go`),
coloured by `tokenize.js`'s tokeniser ported (`smitoken.go`, held to it by `testdata/smitokens.json`, which
`tests/tokenize.test.mjs` reads too) and underlined by `cmDiagnostics.js`'s rule (`underlineSpans`). It is a COPY,
`third_party/gvcode` behind a `replace`, carrying the patches its `SNMPLENS.md` lists — the bracket matching the caret
was looked for on every frame from the caret back to the start of the file, 30 ms a frame at the end of IP-MIB and
175 ms at 1 MB, and is now looked for within 4 KiB of it — and its tests run in CI as a module of their own, which
`./...` does not reach. Two of gvcode's habits shape the surface: it drops the tokens it is given before it has a
palette, so the surface is styled when it is made; and it paints the current line over the gutter, so the line's
wash is translucent (`lineWash`, `--hover-overlay` mixed in Gio's linear light) or the line's number disappears.
And it places a caret through its layout of the text, made with the shaper of the last frame that drew it, so a fix
written into a file just opened waits for one frame to draw it (`smiSurface.fresh`); and its `Insert` of nothing
does nothing, so a fix that only takes text out goes through `Delete`. The file list's menu is `fileMenu.js` ported
(`mibfilemenu.go`, held to its cases, with `diff.js` and the dependency lists beside it) and its actions
`FileActions.svelte`'s (`mibfileactions.go`): a rename goes through `Lifecycle.RenameMibFile`, which moves the
settings' switch with the file, as the renderer's `renameFile` does. A click that opens a file leaves the keyboard on
the list, as the webview's button keeps it, so F2, Delete and Shift+F10 are about that row; a menu opened from the
keyboard opens under the row, which the window knows only from where the pointer last crossed the list
(`Theme.Origin`). What CodeMirror added is here too. Completion is gvcode's `Completion` with a list the kit draws
(`smicompletion.go`, `symbolCompletions`' rule). The card under a word the pointer rests on is `smihover.go`: the
symbol, or the diagnostics with the fix and the mute `actionsFor` offers, placed under the line's box — the
coordinates gvcode gives are the baseline, and a card there hid the underline. Search is `smisearch.go`,
`SearchQuery`'s matching and replacement ported, F3 and Ctrl+G from the text or the panel and Ctrl+Alt+G to a line.
gvcode painted a decoration's background over the glyphs and now paints it under them, and `editorcheck.mjs`'s
Gio counterpart is `TestTheUnderlinesHoldTheirWordOnScreen`, drawn off screen; on Linux in CI it fails rather than
skips without a GPU. The problem table's grip moves up as the table grows, so its height is the height drawn plus
the pointer's distance from where it took the grip, as the MIB panel's width is.

**The text's context menu is this window's own** (`smimenu.go`, `mibeditormenu.go`; the webview's editor has
CodeMirror's keys and no menu). A right-click in the text or Shift+F10 opens it about the SMI name there
(`smiWordAt`: a hyphen between two letters is part of a name, and two start a comment), offering only what applies:
the fix and the mute of a problem there, advice included (`diagsAt`); the definition, in the file by its outline or in
the file of the module that defines it (`definitionOf`, F12 too; a module outside the MIB folder is found through the
Library's search); the OID, the tree's node, a GET or a WALK, as the tree's menu offers them; the name highlighted
wherever it is written, until Escape or an edit; then undo, the clipboard, and Ctrl+/, which is CodeMirror's
`toggleLineComment` ported and held to its cases. A right-click puts the caret where it pressed unless that is inside
the selection, since gvcode reads the primary button alone. Escape meant for the text while something is shown is a gvcode
command registered for that time, as the search's is, because gvcode reads Escape before the window does.

**The MIB finder is the webview's** (`internal/native/mibfinder.go`, `mibfinderview.go`), opened empty from the MIB
panel and on an OID from the Operations results that the loaded MIBs name short of an object (`namedShortOfAnObject`,
`utils/mibFinder.js`'s rules ported and held to their cases). The modules come from `MibIndexFind`, asked with the
sources in the person's order. A fetch is `MibIndexFetch` off the window's goroutine; when something was imported,
the folder is listed again and the MIBs loaded, the import report is drawn in the dialog when it needs reading
(`reportClicks`, shared with the Library's), and the OID is asked again: named deeper is the answer. The Operations
results ask `ResolveOids` again after every load (`renameResults`), as the webview's do, or a row the finder made
nameable would keep its old name and its button.

**Anonymous Mode is the webview's** (`internal/native/anonymize.go`), the window's own and in memory: off at every
start, written to no document, switched by Ctrl+Shift+A from anywhere (a dialog open or not) and by Settings › General
on Save, with ANON at the end of the tabs while it is on. `anonymize.js` and `ipText.js` are ported and held to their
cases — Device-N and Host-N handed out per process, an address found in text as `replaceAddresses` finds it, OIDs left
alone. It masks what is drawn and never what is sent or saved, wherever the webview masks: a target's Device-N wins
over its label (`shownTarget`), an event's params are masked before they are interpolated, and a community or an
SNMPv3 user is drawn as a password (`anonMask`). A goroutine reads the mode only as a value taken before it starts.
The exports follow the webview's: History's and the topology's SVG masked, a chart's CSV carrying its masked lines,
and the comparisons, the port map and discovery written as they were read.

**What SnmpLens costs the computer is Settings › Diagnostic** (`diagnostic.go`, `pkg/vitals`, `design/diagnostic.md`): its
processes, what it polls and keeps, a text for a report that holds no address, and the SNMP debug panel (`debug.go`), read
every second while it is on and shown and masked in Anonymous Mode. It measures only while it is drawn and keeps nothing; what
a system does not say is unavailable, never 0. The settings' footer has Reset, which ASKS first — the webview's acts at once,
and the targets, the profiles and the key sealing their credentials go with the settings document. The sizes dragged in
this window (the MIB panel's width, the problem table's height, the sides and the columns of the Targets window) are a
document of its own, `snmplens_native_layout` (`layoutdoc.go`), written once a drag has settled and never before the one
kept was read; the webview keeps its pixels in localStorage and never writes it.

**Files come and go through the system's dialogs** (`internal/native/files.go`, `dialog_*.go`, `clip*.go`), which
`app.Desktop`'s are too: the FileChooser portal on Linux, which is GNOME's or KDE's own dialog and the only one a
Flatpak may show (zenity where no portal answers, never where one refused); the common item dialog on Windows, over
COM, made modal to the window by the handle Gio's `ViewEvent` gives; AppleScript's on macOS, the title and the name
passed as the script's arguments and never as its text. A page asks from a goroutine (`saveExport`), since the dialog
waits for the person; a test gives the window its own (`ui.files`) and never opens one. Every export is written as
the webview writes it — its columns, its file name (`fileStamp`), a value as `JSON.stringify` writes it
(`marshalJS`, no HTML escaping) and each cell through `csvCell`, `escapeCSV` case for case — so a cell a device
wrote never runs as a formula. "Copy for Word" offers HTML beside the text on Windows ("HTML Format", `cfHTML`'s
offsets) and macOS (the pasteboard, through JavaScript for Automation); on Linux Gio holds the clipboard and offers
text alone, and `wl-copy` or `xclip` would offer one type and leave a terminal nothing to paste, so the table goes
as tab-separated lines, which LibreOffice pastes as a table.

## The interface's documents are Go's

What a person builds up in the interface — the settings with the targets, their overrides and the credential
profiles, the MIB selection, favourites, saved queries and the views chosen — is kept by Go, one file each in
`state/` beside `mibs/` (`internal/app/state.go`), under a list of keys Go and `utils/persist.js` both hold
(`tests/persist.test.mjs`), anything else refused. It was in localStorage, which a window drawn without the webview
cannot read, and which is per executable NAME: a renamed copy or a development build had settings of its own beside
the account's one history.

The renderer reads every document before it mounts, and `main.js` IMPORTS the application only after that, not
merely mounts it: the stores read their documents when their modules are evaluated, which a static import does
first. Then the documents are read from memory, synchronously, as the stores always read localStorage, and every
write goes to Go — in order, the latest of each document winning, `flush` for whatever reloads right after (a
restore) — and to localStorage, so that a version from before finds what was last written. A document Go does not
have is taken from localStorage, once; what Go holds wins over what any copy's localStorage holds. If Go cannot be
read the window runs on localStorage alone. The webview's pixel geometry (the MIB panel's width, the problem table's height) stays in
localStorage; the legacy key `crypto.js` migrates never leaves it.

Go reads them too: the native window loads the MIB selection the webview would (`mibselection.go`), the rule written
in both languages and held to one table of cases both tests read (`testdata/mibselection.json`). The two windows are
never open at once (`Lifecycle.Claim`), so nothing writes a document from two processes.

**A document is held in memory over its file** (`internal/app/documents.go`). A read asks the file's size and time and
reads it only when they moved, since an agent's process reads what the window writes; a write is in memory at once and
in the file a moment later, on a goroutine: synced to the disk in the frame that renamed a target, it took up to 100
ms of it. One that fails is kept, said (`document:failed`) and tried again, `settle` waits for one, and the
application closes once all of them are written. The settings are changed under `App.settingsMu`, each change reading
them as they are then (`changeSettings`). Where the data is, is `pkg/datadir`'s to say and nobody else's;
`app.Options.DataDir` gives another directory, which a test, `--data-dir` and a server do.

## The supervision engine

`internal/engine` is what has to keep working with no window open: the monitoring database, the poll clock and
its thresholds, the trap listener, the event journal, and the routing and delivery of notifications. It imports
nothing of Wails — the runtime ends the process when handed a context it did not issue, which is what a run with no
window would hand it — and says what happens through an `Emitter`: the window passes one that reaches the webview,
`--headless` none. `engine.New(Options)`, `Open` (the directory lock, the database, the secret store, then the
consumers: router, outbox, poll clock, with what was journalled and not routed replayed before anything produces),
`Start` (the producers: the trap listener when `service.json` says it starts with SnmpLens, the sessions running at
the last exit) and `Close` (producers before consumers, the database last). The engine polls and listens on an
`snmp.Client` of its own; the window's sends what a person asks for, and journals nothing. A server gives it the database
it has open (`Options.Database`), which may be away for a while: the engine goes on, and says so in the journal once it
is back.

`remote.Backend` is the engine's half of the bridge — every engine method the renderer calls, by the name it calls
it — and `App` embeds it, so moving the engine did not change a single binding. `remote.Host` is `Backend` plus what
the application reaches and the renderer must not. The window opens the engine on its own directory and SHARES its
secret store with it (two stores over one file would each write the whole of it).

**A window drives an engine in another process as if it were its own** (`internal/remote`). `App`'s Backend and
Host are a `Switch`, which forwards each call to whichever is current: the window's own engine, or a `Client`
connected to the service's. The `Client` and the `Switch` are GENERATED from `backend.go` (`go generate
./internal/remote`; `gen`'s test fails when they are stale), so a method added to `Host` is one line. The wire is
newline-delimited JSON over a `net.Conn` the host provides: a hello first (protocol, version, PID, build commit),
which the window checks — the two are one executable, so a different version, or an unversioned build from another
commit, is refused before anything is sent — then requests with positional parameters, answers with positional
results and the error apart, and events. The `Server` calls the `Host` methods by reflection, one goroutine per call,
answers a panic as an error, and is the engine's `Emitter`: it broadcasts what the engine emits to every window,
disconnecting one that stopped reading rather than holding the engine up. A method with no error result cannot say
the service went; it returns its zero value, and `Client.Done` says so.

**A key is minted once** (`pkg/secrets`, `resolveKey`): two processes opening a store with no key yet — the window
and `--headless` on a first run, two test binaries on macOS, whose Keychain item is per account and not per
directory — each minted one and the second save failed or, with `security -U`, REPLACED the first process's key
while it sealed with it. Saving never replaces now (`writeKeyOnce`: a temporary file and a hard link; the Keychain
add without `-U`), and the loser of the race takes the key that was kept.

**One engine per directory** (`pkg/dirlock`, an OS lock held by an open handle, so a process that dies releases
it): two would poll every session into one database and send every alert twice. A window started on a directory
`--headless` holds gets an engine that answers every call with nothing rather than a second supervision.

`internal/headless` runs the engine with no window — `SnmpLens --headless [--data-dir DIR]`, in a terminal or
under systemd or launchd, until interrupted — and refuses a directory another process holds and a database that
cannot be opened. `internal/cli` is the command line, read before anything of the desktop application exists; on
Windows the binary is a GUI program, so it attaches to the console of the terminal that started it.

## The system service

`internal/sysvc` runs the supervision as a Windows service — from boot, with nobody signed in — under the virtual
account `NT SERVICE\SnmpLens`, from `%ProgramData%\SnmpLens` (a PROTECTED DACL: SYSTEM, administrators, the service;
`status\` readable by local users and holding nothing it supervises). `SnmpLens service run` is what the service
manager starts; `install`, `uninstall`, `allow`, `start` and `stop` are the administrator steps, which the window
runs in an elevated copy of itself (`RunElevated`, ShellExecuteEx `runas`) that reports through a `--result` file,
since it has no console — the window itself never runs elevated. Installing refuses a copy outside Program Files: the
service runs this executable as a system account, and a copy an ordinary user can replace would hand that account to
whoever replaces it. It adds recovery actions (restart after a failure, then every minute), an event-log source, and
an inbound UDP firewall rule for the program on domain and private profiles — a service has no desktop to show
Windows' prompt on, so the trap listener would otherwise hear nothing.

**On Linux it is a systemd unit** (`*_linux.go`): `snmplens.service`, ExecStart `snmplens service run`, a static system
user `snmplens` with `CAP_NET_BIND_SERVICE` and nothing else (port 162 without root), `ProtectSystem=strict` and the
rest; data in `/var/lib/snmplens` (StateDirectory, 0700), status and `control.sock` in `/run/snmplens`. The socket is
0666 and admits per connection, by the peer's uid (`SO_PEERCRED`): root, the service's account and the operators —
read again at each connection, so allowing an account needs no restart — and tells anyone else
`{"denied":true}` before closing; the window checks the peer's PID is the service's. Elevation is `pkexec`.
`CheckLocation` wants every path component root-owned and not group- or other-writable, which is why the `.deb` is
built `--root-owner-group`: without it the installed binary belonged to the build runner's uid. Root writes files
into the window's directory (the result, the history handed back), so they are given to that directory's owner
(`ownLikeDir`).

**The service's credentials are sealed for the computer** (`secrets.OpenMachine`, DPAPI `CRYPTPROTECT_LOCAL_MACHINE`),
not an account: the elevated installer, running as the administrator who approved it, writes them, and the service's
own account reads them. Who may read them is the directory's DACL; a copy carried elsewhere is useless.

**Installing hands the window's supervision over** (`engine.Bundle`, `storage.SnapshotTo`): the credentials, by the
reference they are kept under (sessions', destinations' and the trap users' only — `bundledRef`), the trap engine ID,
and a `VACUUM INTO` copy of `monitoring.db` with its history, written to the user's temp directory and deleted by the
elevated step as soon as it is read. A service that already has a database keeps it (`Result.KeptHistory`). The
service always starts the trap listener and resumes its sessions, whatever the window's background preferences said.
The installer's own install hands nothing over and the service starts on the defaults. Removing it with "bring back"
first exports the stopped service's database and credentials into a directory of the window's; the window keeps its
own database from before beside it (`monitoring.db.before-service-*`) and takes the service's.

**The window drives the service while it runs** (`internal/app/systemservice.go`). At startup, and every three
seconds after, it dials the control pipe `\\.\pipe\SnmpLens` — whose SDDL admits SYSTEM, administrators, the
service's account (each instance of the pipe is opened against the same descriptor, the server's included) and the
operators in `operators.json` — and checks the PID behind it is the service's (`GetNamedPipeServerProcessId`): a
window hands the service credentials, and a program that took the name first must not get them. Connected, the
window's own engine is CLOSED — two supervisions would poll every session twice, send every alert twice and fight for
port 162 — and the `Switch` sends every call to the service; lost, it waits `reconnectFor` for a restart, then runs its
own engine again. Each move emits `backend:changed`, and the renderer reloads (`main.js`). An account that is not an
operator is told so (`reason: denied`) and offered "Allow this account", which restarts the service so its pipe lets it
in. The engine retries a trap port that was taken at start (`retryTrapListener`): handing over can leave it taken by
the window for a moment, and `StartTrapListener` returns before the bind, so `TrapListenerBound` is what says it failed
— and why, as a `snmp.BindError` read from the system's error per platform (`netaddr.BindCause`): taken, a port below 1024
on Linux without `CAP_NET_BIND_SERVICE`, or one Windows reserves or another program holds exclusively (WSAEACCES). It
used to be "port N is taken" whatever happened, which on Linux sent the operator looking for a program that was not
there. The Traps tab says the same from the cause the `trapError` event carries (`utils/trapListenerError.js`, held to
Go's causes by `tests/trapbind.test.mjs`).

## The server

`SnmpLens server` is one SnmpLens for several people (`design/server.md`): the whole application with no window, each
person with an account, coming to it from their own native window over TLS (Settings › Server). It is in this
repository with its API and its checks, and it is not the engine alone, which has neither the settings nor the
targets. Somebody alone changes nothing: no server, no account, no port open. The classic window knows nothing of it,
and always works on this computer. Five packages, and the order matters:

- `internal/accounts` is who may come in, in tables of the server's database, where the command line writes while the
  server runs. Argon2id, two passwords worked out at a time (64 MB each); a token for a computer, kept as its hash; three
  roles, each with what the one before may, **writing to devices apart from all of them**, given to nobody by default,
  changing the MIBs apart from the first two, and groups of targets. One administrator who can sign in always stays
  (`ErrLastAdmin`).
- `internal/library` is the files a team works with, each with the versions before it.
- `internal/team` is what the two sides say, and knows neither the application nor the accounts' tables: who comes in,
  the documents and what is changed in them (`edits.go`, `shared.go`), what is asked of a device by its address alone
  (`devices.go`), and the connection a window keeps (`link.go`).
- `internal/app` answers (`teamserver.go`, and `teamscope.go`, `teamdevices.go`, `teamshared.go`, `teammap.go`,
  `teamlibrary.go`, `teamtools.go` beside it), and is the window's side of the same (`teamwindow.go`, `teamdocs.go`,
  `teamfiles.go`).
- `internal/server` lets people in (`visit.go`, `guard.go`, `certificate.go`), says who may call what (`rights.go`),
  writes down what they did (`record.go`), and looks after where everything is kept (`place.go`, `move.go`, `key.go`,
  `backup.go`). `internal/cli` alone starts it (`internal/layering`).

**Refused unless listed.** Each method a window may call is in `rights`, with the least role it takes and the name it
is written down by; each one of the supervision's that no window calls is in `refused`, with the reason; one in
neither, or in both, fails `rights_test.go`. One a reader or an operator may call is answered by `app.Answerer`, which
cuts the answer to the groups of targets of whoever asks, or says that it is `plain`: the supervision's own method
would answer of every device. An administrator is held to no group. `TestSomebodyHeldToAGroupSeesNothingElse` asks
everything as somebody held to one and looks for the others' names in all that comes back, events included. What the
window switches off for a role is comfort: whatever it forgets, the server refuses (`notYours`).

**A window names a target, and no identifier ever leaves.** Only listed targets are asked, whoever asks and whatever for
— an operation, a session, a map, a test — because any other address would be asked with the default community, which is
to give it to whoever listens there; so adding one is an administrator's, and an operator may name and arrange targets
but change none (`arranges`), nor move one in or out of a group an account is held to (`HeldGroup`). In the settings a
window is sent, each credential is a name for it (`kept:…`, an HMAC of its kind and of what is sealed): it says that
there is one and whether it is still the same, and given back as it is, it leaves it there (`keptNames`). A name is
taken in a place of its kind alone, or a passphrase given as a community would leave in clear. The users are the
administrators' to see, and a device is asked for the table of its communities by them alone. `server.follow`, which the
administrators switch on, lets a map ask the neighbours that are no target.

**Five things are the server's and the rest stays with the window**, where the window is written once for both:
- the supervision, through the `Switch` that already drives the system service;
- the documents a team shares, the settings and the network maps (`teamDocuments`): `App.documents()` is this
  computer's files or a copy of the server's, and what reads them does not know which. What is a person's own is taken
  out where it is kept (`ownSettings`, `OwnMapFields`, `OwnMapsFields`): a theme, a language, how one looks at a map,
  which targets one's operations go to. **What was changed is sent, never the document** (`team.Edit`: a field, or a
  line of the target list by its address), shown at once and taken back if it is refused. So whoever writes a document
  gives what it was as well (`save(key, was, is)`), or they undo what somebody else changed meanwhile;
- what is asked of a device and what takes the identifiers themselves: `devices` and `place`, each this computer or
  the server. Something new that asks a device goes through one of them, never through `snmp.Client`;
- the MIBs, the pictures under the maps and the presets (see below);
- what the Network tab's tools send: `Lifecycle.NetTools` is this computer's or the server's, as the person chose
  (`toolsfrom.go`). From the server means from inside its network, so what is asked there about anything but a target is
  an operator's who sees every target (`toDevice`, `anywhere`), and is written down with its address.

**A form is saved the same way** (`internal/app/forms.go`, `internal/team/forms.go`): the identifiers, what a target has
of its own, a destination, a rule, an account's rights. It gives what it showed when it was opened and what it shows
now, `team.Changes` works out what was changed, and that is made to what there is by then, one save at a time
(`App.forms`), on this computer as on a server. So `was` is what the form itself read back when it was opened, and never
the thing it was opened on, or whatever the form writes another way would be a change nobody made. A dashboard is one
thing, and two arrangements of it have no half way: `SessionPreset.Rev` counts what was saved, and one saved from
another than the last is refused (`engine.ErrOvertaken`), said as soon as the window hears of it, and written over by
saying so. `engine.ErrGone` is what somebody has deleted since. An event is taken from whoever the window shows it
has it, so that the second of two is told.

**Coming in.** TLS 1.3 alone. The server makes its certificate at its first start, and a person compares its
fingerprint once: the window then keeps that certificate and takes it for its only authority, so nothing here ever
skips a verification; one from an authority needs no comparing, and is read again when it changes. What answers without
saying that it speaks `snmplens` (ALPN) is left before a word is said, or a web server an authority vouches for would be
given the password. The first start makes the account `admin` with a password drawn and said once on a terminal, or the
one it is given in a file or on its standard input; where nobody reads what it says it refuses to start with nobody.
Guessing is slowed by the address and by the name, and an address a name has come in from is never held up by what others
try (`guard.go`). Both sides say every ten seconds that they are there, and a window that lost its server shows what it
had, asks nothing, and comes back by its token. **Who somebody is, is asked again at each call**: an account taken away
or given other rights is out at once.

**More than a password** (`comein.go`, `presence.go`, `internal/accounts/{rules,factors,invites}.go`). What an
administrator decides of it is one line of the accounts' tables (`accounts.Rules`), read at each entry. The window shows
the key of its computer in the TLS handshake (mTLS), and a token is good with that key
alone. Failures are counted by account and by computer, the computers never let in as that person sharing one count, so
that whoever guesses locks nobody out of their own; a wrong code is a failure as a wrong password is, and only coming in
for good clears it. **One login is one frame and one answer**: what else is asked for (`team.Ask`: the code, a new
password, a second factor to add, recovery codes to keep, who they are again) comes in the refusal with a ticket, and the
window comes again with the ticket and its answer, so nothing is held open while somebody looks for their telephone. The
order is `entering.asks`'s, and something new to ask for is a step there, never a call made once inside. A window is
locked by the SERVER (`presence.shut`), which then refuses every call by that token; what the window hides is comfort,
and it does it by `covered()`, which the map's own window asks too. What matters is `sure: true` in `rights`: refused
with `SayAgain` unless the person proved who they are in the last ten minutes, and the window asks through `u.surely`,
which does it again after. Whatever somebody does counts as use through `Theme.Use`, which a component that takes keys
by itself must call.

**A company's directory says who somebody is, and its groups what they may do** (`pkg/directory`,
`internal/accounts/directory.go`, `internal/server/directory.go`): Active Directory and any that speaks LDAP. An account
of the server's own always comes first by its name, or whoever is called `admin` there would be one here. The rest have
no password here and are known by `outside_id`, which the directory never changes: a name goes to somebody else one day
(`Arrives` removes what was theirs), and somebody changes name (`rename` moves every table of `ofAccounts`, where a new
table of the accounts belongs). Their rights are worked out at each entry from all their groups (`Directory.RightsOf`) and
changed by nobody here, who may only switch them off. Those who are signed in are looked up again every five minutes
(`follows`). Several things of LDAP let somebody in, or say too much, when they are forgotten, and each is refused in one
place of `pkg/directory`: an empty password, which a directory takes for nobody and accepts; a connection with no TLS; a
name with a character that is not printed, which Active Directory reads only as far as; two people for one name; a size
limit, which Samba ignores. What concerns somebody alone (closed, in no group) is said after their password was right, and
never before. The password of the account that reads is sealed with the way it was given for (`Config.Way`), so that
whoever changes the address does not have it sent to a server of theirs.

**Or its provider does, in their browser** (`pkg/openid`, `internal/accounts/provider.go`, `internal/server/provider.go`,
`design/server.md`): OpenID Connect, with Entra ID, Google or a Keycloak. The server draws `state`, `nonce` and the PKCE
verifier, holds the secret, exchanges the code and checks what is signed; a window only opens the address it is given and
hands back what the browser came to `http://localhost` with (`openid.Listen`, on a port of the moment), so no token of a
provider's is ever in one. That address is registered without a slash nor a port, and to the letter: a Keycloak answers
any other with a page that never comes back. A browser is opened only once somebody pressed a button, never by a window
that locked by itself, and only on a question asked within the minute (`questionFresh`): the provider says when it asked
them, and a question kept all night would be answered by yesterday's. Whoever is asked again is asked for `max_age=0` and
held to `auth_time`; a provider that never gives it (Google, unless it is told to) cannot be held to it, which is said to
the administrator who tries it. What people write of themselves gives nothing (`saysNothing`), nor does an address the
provider does not say that it checked, and a provider where anybody has an account cannot give something to everybody
(`Anybodys`). They are renewed every quarter of an hour (`followsThere`), and stay a day where there is nothing to renew
by.

**A security key signs the connection as well as the question** (`pkg/fido`, `internal/server/keys.go`). `ClientData`
holds the certificate of the connection, and each side makes it from what IT saw: the server from what it showed this very
connection (`shownTo`: the files may be replaced meanwhile), the window from its own TLS (`Ask.Shown`, never sent).
Taken from the other side, a relay would only have to pass it on. A question is good for one answer, so a wrong one comes
back with another (`Prove`, `goesOn`), and a signature count that does not go up is a copy. `pkg/fido` speaks CTAP itself
on Linux (hidraw) and through `webauthn.dll` on Windows; `Supported` is false elsewhere, and the window then asks for a
code. `fidotest.Key` is a key of software for the tests, and `testdata/webauthn-3.json` the examples of the standard:
nobody has plugged in a real one yet.

**What one connection has the server hold is bounded** (`internal/remote/guests.go`), whoever it is: before a name is
said, 4 KB, ten seconds and eight at once from one place; after, the size of a question and of an answer, how many are
under way (`maxCalls`), what those weigh (`maxAsked`) and what waits to be read (`maxUnread`), past which it is ended.
Reading a question is bounded before it is decoded, by how many values it has (`Guest.Bounds`, `right.things`), since a
few bytes of JSON make a hundred times as much; and a method that takes or gives much is `heavy` in `rights`: four at a
time for an account, each keeping its place until most of its answer has been read. A connection the server ends is
first given the answers to what it asked: a change that was made and never said to be is made again.

**What strangers do holds up nobody who came before** (`guard.go`, `accounts.lane`, `Door.Knows`): tokens never wait
behind passwords, passwords from an address somebody came in from wait apart from the others', and such an address is
not put out of the door to make room. Whatever is added on the way in goes through the same distinction, or a few
hundred connections from anywhere close the server to the whole team.

**Two versions work together when `team.Number` is the same**, and nothing in a build would say that it has to change:
so `internal/server/testdata/protocol.txt` has a line for each call, each event and each field that crosses, and
`protocol_test.go` fails on a line that goes or changes until the number does. Something new is added with
`-update-protocol`. `team.Login` never changes, since a server reads it of any version to answer which one it runs.

**What is written down** is who, from where, what and about what, never a value, and before the answer is given: a table,
with those who were not let in counted apart, or whoever guesses passwords could push the rest out. What a command does
is in it too (`Place.Wrote`). The names of what is done (`did`) are worded by the window (`doneWords`), and a test holds
the two together.

**Everything is in one database** (`Options.Database`, whose being there is what makes an application a server): SQLite
in the server's directory, or PostgreSQL (`pkg/database`, see the backend layout). Each package keeps its own tables as a
`database.Part`, and **a new one is added to `parts`** (`move.go`), or it is neither brought up to date when the server
starts, nor moved, nor backed up. The documents are in rows (`teamtables.go`), a target, a group, a map, the place of a
device each one, and asked for as the texts they are on a computer. One server at a time works from a database
(`DB.Hold`, the directory's lock doing it for SQLite). One that is away is an error at once and not a wait
(`database.ErrAway`): events wait ten seconds, readings in memory, and what could not be recorded is refused.

**Its key is no part of it** (`key.go`): a file of the directory, a file given apart, or a credential of systemd sealed
by the computer's TPM (`server key seal`). Another key in the place of one is all that a change is: the next start finds
the identifiers sealed with the one before and seals them again, so a change stopped anywhere is ended by a start, and
the key before goes only once systemd is seen to have given the new one. The server's unit asks for what is sealed and
for nothing else (`passCredentials`, a drop-in): one that asks does not start where systemd can give nothing. An
identifier that cannot be opened is an error and never an empty one, which would be asked of a device. A TPM that was
replaced or reset opens nothing it sealed: only what needs that credential fails (`Place.Shut`), `key restore` has the
key of a backup back and `key forget` gives the identifiers up, each tried before anything is changed, and neither while
a key that is there cannot be read, which is not a lost one. A backup (`server backup`, a tar sealed whole under a
passphrase) is the database as a file whatever it is, taken from one instant while the server runs, with the key and the
certificate; it comes back in either kind, in this version or a later one.

**The files a team shares** (`internal/library`, `teamfiles.go`). The server names nothing and needs no MIB: it keeps
them, and every window has a copy of them all in folders laid out as its own, so what reads one reads the folder, and a
window whose server is away goes on. The copy follows the server's revision, fetches by checksum what it has nowhere,
and says of every file whether it is the team's (`library.json`), so that one that is not is left alone, and is moved
beside (`aside/`) when the team has one of its name. What could not be written is tried again by itself (`became`): on Windows a
file that something reads is neither deleted nor replaced. What a server gives is held to what it would take (`library.Fits`,
`NameOf`, `Check`): a rule added to the library's gate is asked on both sides. Its revision is the time of the change,
so that a database that was restored never comes again to one a window has seen. **What writes a MIB, a picture or a
preset goes through `App.shelf`** (`shelf.go`: `change`, given what was read of the file), which writes the folder, or
asks the server first: written straight into the folder, it would be nobody else's, and undone if the file is one of the
team's. Whoever may not change the team's MIBs keeps what they write in a draft. A person's own MIBs are not loaded
beside the team's: one object under two names is two people who no longer talk of the same thing (`ownmibs.go`). `server
mib add` imports by the very rules of a window (`Place.AddMibs`).

In the window, `u.team` is where it is with its server, read at each frame, and `u.may(role)` is true in a window of
its own. What somebody may not do is off with the reason (`forRole`, `held`) when it is a button of the page, and is
not there in a row, a menu or a small button; a text field is `Fixed`, to be read and copied. `roles_test.go` lists
what each page offers to which role. An error goes through `u.reason`, which has the refusals' words, never
`err.Error()`. The window's own history, sessions and simulated devices are not touched while it works on a server,
and nothing of its own is supervised, unless its computer's system service does.

**An AI agent comes in by a token of its own** (`internal/app/teamagent.go`, `design/mcp.md`, In a team). `SnmpLens mcp`
follows the window it is beside (`AgentReaders.Now`, read at every question): once that one works on a server, the same
`AgentReader` answers from the server's targets, journal and maps, and from this computer's copy of its MIBs. The window
has the server make the token (`AgentCome`), for an account an administrator gave the right to (`Rights.Agent`, which no
role has, the administrator's included), and a connection made with it may only call what is `agent: true` in `rights`,
whatever its owner may: a method added there is refused to an agent until somebody says otherwise. Each question is
written by `AgentAsks` before it is answered, in a part of the record of its own. What the person ticked is kept for that
server and that person (`App.agentDir`, never `dataDir` for anything of an agent's), and `settleAgent`, at each
connection, switches off what their rights no longer cover. The tests of the tools run twice (`onBoth`): a tool that asks
the server something new fails there until it is marked. What the Assistant proposes is applied by the window, so its
cards are held to the rights of the person as any button is.

**Running one.** `SnmpLens server` in a terminal, `--demo` filling an empty one with simulated devices; `server install`
(Linux with systemd, as root) as `snmplens-server.service`, under an account of its own and with the restrictions of the
system service's unit, from `/var/lib/snmplens-server`. Built with `-tags serveronly` (`main_server.go`), the executable
is the server and the command line alone, without C, Gio, Wails or `frontend/dist`: what a release has for a machine with
no desktop, and what `build/docker` puts in an image with nothing else in it. What it is told is a flag or a variable
(`SNMPLENS_…`), a flag first, and a secret is always a file; one spelt wrong is said by every command. A command acts as
the account the directory is of (`asOwner`), or root would leave files the service cannot read. A server writes where it
listens in its directory (`server.address`), which is how `server check`, the health of a container, and `server install`
know what to ask. `docker_test.go` holds the Dockerfile's Go to `go.mod`'s, and every variable, port and command the
image and `compose.yaml` name to ones that exist; `tools/composecheck.sh` runs the whole of it, backup and return
included.

**What it says of itself is a log, and who did what is the record** (`pkg/logs`, `internal/server/log.go`, `record.go`,
`forward.go`). Everything the backend says goes through `pkg/logs`, by level, and never through `log.Printf`: `Errorf`
when something is lost or does not work until somebody sees to it, `Warnf` when it went wrong and SnmpLens goes on,
`Infof` for what a service does, `Debugf` for what happens too often to be read; `Say` when what it is about is worth a
name of its own (`who=`, `device=`). It is `log/slog` below, so a window writes as before, and a line break in what a
device wrote never begins a line. A server gives it a level and a format, `text`, `json`, or journald's own priorities
when standard error IS the journal (`logs.IsJournald`, by the file and not by the variable, which a terminal inherits);
the system service on Linux does the same. It keeps no file and turns none over: journald and Docker do. The newest five
thousand lines are kept in memory for an administrator's window (`guest.Log`).

Each line of the record is a line of the log as well (`record=` its number), and **a syslog collector is sent both, not
alike**: the log from memory, ten thousand lines, the oldest lost and counted; the record from the DATABASE, each line
marked once it was sent, so that what was done while the collector was away, or by a command while nothing ran, is sent
afterwards, rather twice than never. A collector given to a server that has a past is not sent it (`follows`). The
record leaves before the database is closed (`leaves`), and `take` says nothing itself, or a collector that is away
would feed the queue it empties. `pkg/syslog` is what the alerts' destination and this share.

## The agent's server (MCP)

`SnmpLens mcp` answers an AI agent — Claude Code, Claude Desktop, any client of the Model Context Protocol — over its
standard input and output (`design/mcp.md`). The agent's program starts it, in a process of its own beside the window
or without one, and it only reads: granted targets by GET, walk and table, the loaded MIBs, and what is supervised of
those targets. Three packages, and the order matters. `internal/agent` is the two files both processes share: `agent.json`, the access, and
`agent-log.jsonl`, what was asked. `internal/app/agentreader.go` is the only way that process reaches a device or a
credential, so what it refuses is refused whatever tool is called. `internal/mcpserver` names the tools, bounds their
answers and records each call; with `internal/cli` it is all that may depend on the SDK (`internal/layering`).

**Nothing is allowed by accident.** An absent or damaged `agent.json` allows nothing, and it is read at every call, so
a target unticked is refused at the next question with nothing to restart. A grant is an address of the target list
and goes when the target does (`dropGrants`, on every write of the settings document by either window): added again
one day, it is another target. An address that is not granted is refused before its question is read. A call that
cannot be recorded is not answered.

**That process writes nothing of the window's.** The secret store's file is rewritten whole on every `Set`, so its
store refuses writes (`readOnlySecrets`), and `open` asks for the settings' key only when something is sealed, or a
question would mint one. It opens no engine, which would take the directory's lock from the window. No answer carries
a credential or a user name — a profile is named by the name the person gave it — and `server_test.go` looks for each
in every answer.

**An answer is a page.** A program cuts what is too long without saying so (Claude Code at 25 000 tokens), so a walk
and a table stop at a number of rows, at 40 KB or at 45 seconds, with what was read and where to go on from
(`pkg/snmp/page.go`). A table is read by its columns side by side and merged by instance: walked, its first page is
`ifIndex` for every interface and nothing else. Every value is in a field of its own, since a sysDescr or an ifAlias
is written by whoever configures the device and must read as data. Standard output is the protocol's alone:
`mcpCommand` keeps the real one for the transport and points `os.Stdout` at stderr before anything else runs.

**A large network is asked a part at a time, and read whole** (`internal/mcpserver/scope.go`, `problems.go`,
`internal/app/agenthealth.go`). `problems` is every anomaly in one call by severity: what the map's layers find, what
the devices run on, the alerts nobody acknowledged; what could not be read is in `unknown`, since nothing wrong and
nothing read look the same. A site, a group or a kind narrows what is SAID, never what is read: a tunnel of one site
is told by the device at its other end. A reading is kept twice as long as it took and answers for fewer layers. The
settings document is read once for all the targets (`identitiesOf`): read for each, 500 devices took 44 s to say
which are at one site, all of it JSON, and take 1.6 s.

**The MIBs are the window's as they are now, and judged only as far as asked.** That process loads them at the first
question and compares every file's size and time with the last load's before the others (`mibStamp`), at most every two
seconds: the folder's own time does not move when an import writes a module over the old one, and the old one went on
answering. `mib_find_module` judges the files of the modules it gives and no other (`mibFileStatuses`), with the states
the Library gives: judging every file is what the first Library search after a load pays, 54 s over 1 459 MIBs, longer
than a call may take. A load or a judgement cannot be interrupted, so a question whose time runs out is answered
`ErrStillReading` and the reading goes on for the next (`within`).

**The journal and the sessions are asked of the supervision that runs** (`internal/app/agentsupervision.go`): the system
service when the window would drive it, else the directory's own, the window's engine or `--headless`, which answers
its account on `internal/localctl` — a socket in the data directory, or a pipe named after it, served over
`internal/remote` as the service's is and only by whoever holds the directory's lock. The socket's file is left when it
closes: removed then, it could already be the next supervision's. The connection is made for each question, since the
supervision moves and a connection kept is sent every sample polled. Only what concerns the granted targets is given,
by exact source (`events.Filter.Sources`; a trap names its sender by address alone, `TrapSources`), and an empty list
of sources is NO condition, so nothing granted is answered before anything is asked. With nothing running the tools
say so, since an empty journal reads as a quiet network. The calls themselves stay out of the journal, whose caps
they would fill.

**A port map is made for the agent as for the window, and outlives the question** (`internal/app/agentplaces.go`):
the Network tab's scan, over granted devices only, one at a time. A Cisco switch is read VLAN by VLAN, longer on a
large one than a call may take, so the scan goes on when the question gives up (`ErrStillScanning`) and is found by
the same question asked again; kept two minutes, it is given only after the grant has been read again.

**The network map the agent is given is the window's, said** (`internal/app/agentmap.go`,
`internal/mcpserver/map.go`): drawn by `topology.Draw` and the layers' own functions from the granted devices alone,
a neighbour that is not one being only named; where each device is; what is wrong with any of it, with the reading
that shows it; and what the network depends on (`topology.WeakPoints`, which the window's list is too). A layer is
read when it is asked for, since each is a round of the devices, and what a layer says of a link sits on that link
and never in a list beside it. A link the spanning tree holds closed is said to be as it should be, or an agent
reports it as the fault. The notes of a target are not given: they are written for the person themselves.
`network_path` is `routes.Follow`, as the map's path is, and stops where it reaches a device that was not granted.
What both say of the map belongs in `pkg/topology`, never in the window: a rule written twice is a map that says one
thing and an agent that says another.

**A network test sends something, so it is another permission** (`Access.Tests` and `Places`,
`internal/agent/places.go`, `internal/app/agenttests.go`): ping, trace_path, dns_lookup, tls_check, time_check, ip_scan
and test_address reach the granted targets, the reference servers and what the person listed, and nothing else, since a
text on a device could have an agent carry data out in a name it asks a DNS server. The name looked up is held to that
list whoever is asked; what is found on the way (a redirect, a mail server, an NTS time server) is said and not followed.
They leave from this computer in a team too, and end when they are switched off. `snmp_diagnose`, `clocks` and
`device_sheet` need the grant alone (`agentdevices.go`). What a tool found is said in the window's own sentences
(`internal/worded`, over the embedded `en.json`), held to them by the tests of each tool's findings.

Settings > Agent is the native window's alone (`internal/native/agent.go`): the switches, the targets, what the network
tests reach, the agents found on the computer, the command and the configuration to paste, the newest calls. It is
written as it is ticked, never by Save.

**The Assistant is the person's own agent, held to SnmpLens's tools** (`internal/assistant`, `internal/app/assistant.go`,
`internal/native/assistant.go`): a panel at the right of the page (Ctrl+I), offered where Claude Code is installed. It
is started as its owner signed it in, over its stream-json lines, with SnmpLens's MCP server as its only server and
none of its own tools, since what a device sends reaches it and one with a shell could be talked into using it. The
command line holds it to that and is not trusted to: each `init` line, which comes before every answer, is checked,
and a session with any other tool or server is ended before a word of its answer is drawn. It runs from a directory
of its own under the data directory, because Claude Code brings what it remembers of the directory it is started in:
started from the person's home, it put notes about something else entirely in the conversation. Another agent is added
once it has been seen to obey. The conversation is the model's, so a window closed in background mode finds it again,
and is written nowhere; the process ends when its standard input does, so none outlives SnmpLens.
It is asked about what is on screen as well (`assistantask.go`): a trap, an event, a result, a monitoring session or a
node of the tree is attached to the question, shown above it by its name and sent with it, 24 KB at most, in a block
nothing a device wrote can end. The entry is not drawn where no agent was found. On the network map it is in
the menu of a device, a link, a group and the background, and beside what is described (`topoask.go`): it sends what
the map knows, the real names in Anonymous Mode too, since nothing that leaves the window is masked.

**Where the person is goes with each question** (`assistantscreen.go`): the tab, what is chosen, the filters, the
period, 6 KB at most, in a `<screen>` block nothing a device wrote can end. The line above the question says it, opens
on the very text that is sent, and its cross leaves it out until it is put back. **The devices an answer names are
under it** (`assistantnames.go`), found among the targets and the map's devices as whole words once the answer has
ended: one leads to the map when it is on screen, else to its sheet, and nothing the agent writes says where.

**What it proposes is a call the window draws, and the window writes** (`internal/agent/propose.go`,
`internal/mcpserver/drafting.go`, `internal/native/proposal.go`). The panel receives every call with its whole input, so
`mib_propose` and `preset_propose` need no channel back: the agent's process checks what it is given, as `mib_check` and
`preset_check` do, and writes nothing, and the panel draws a call that ended well as a card. Its button puts a
correction in the editor as one undoable edit, over the text as it is THEN — each passage found exactly once or nothing
is written — and unsaved; or adds the preset to the library through `Lifecycle.AddPreset`, which validates it again and
never writes over a file; or has the map looked at another way (`map_view_propose`, a ready view or its settings and a
device to go to), which is the person's to accept too: the map is theirs, and a view changes what they were looking at.
Or a network tool is opened, filled and not started (`open_tool_propose`): what takes a password or sends something for
good stays theirs. The words it may use are `agent.MapViews`, `NetTools` and their neighbours, held to the window's own
lists by a test. An agent connected from outside has them once the person lets it, and its cards come to the same
panel; others propose what is about incidents, maintenances, watching, plans, cables and the simulator: `.claude/rules/agent-proposals.md`. The
agent reads the editor's DRAFT when there is one (`AgentReader.MibFile`), so the draft is flushed before a question
goes, and what became of a proposal is said in a line before the next question. `preset_format` is prose beside a
schema: a test holds it to every widget kind and shape, and its example to `preset.Validate`.

**A value for a device is proposed the same way, and sent by the window alone** (`snmp_set_propose`,
`internal/app/agentset.go`), on a switch of its own, `Access.Writes`, off until ticked. What a device sends can steer
an agent, so the card shows nothing the agent says but its summary: the window works the names, the wire types and
the current values out again from the objects and the values (`Lifecycle.PlanSet`, `planSet`, the rule the agent's
process answers with), and `SendSet` sends that plan in one SET, after asking for the switch and the grant again. Send
answers 0.7 s after the card appears (`armAfter`). One that failed is not offered again: whether a device that did not
answer took it is unknown. It is kept in the history, and a refusal journalled, as a SET made by hand.

**An agent is found, and connected through its own command** (`internal/agentcli`): `claude`, `codex`, `gemini` and
`opencode` each write their own configuration; Claude Desktop has no command, so its file is rewritten with everything
else kept, and left alone when it cannot be read. Two things there are not tidiness. A program is one that ANSWERS
`--version`: an editor's extension leaves a `copilot` behind that only says how to install it. And it is looked for
beyond the PATH, and run with its own directory on it: an application started from a desktop has none of what a
shell's profile adds, which is where nvm's node and `~/.local/bin` are. A Flatpak sees none of them and says so.

## Backend layout (`pkg/`)

- `pkg/mib/service.go` — MIB loading and tree construction via **gomib** (`loader.go`, `world.go`; see **Why a MIB did not load**). `LoadAll`/`LoadSpecific`/`LoadWithDiagnostics` (the diagnostics variant returns per-file load errors for the drag-&-drop import UI). Also OID translation/resolution (`Translate`, `ResolveOid(s)`).
- `pkg/snmp/` — SNMP over **gosnmp**: `client.go` (connection config, v3 security-protocol mapping, concurrent fan-out via `concurrentExecute`, debug
  ring-buffer logger — scrubbed at the WRITER, because gosnmp's `SnmpPacket.SafeString` is not safe: it prints
  `Community:%s` on every SENDING PACKET and `Parsed community %s` on every receive, and the buffer is what the
  debug panel shows), `operations.go` (GET/SET/GETNEXT/GETBULK/WALK), `trap.go` (listener + sender, traps and acknowledged INFORMs — v1 is refused rather than downgraded, since RFC 1157 has no InformRequest PDU; the listener's engine ID comes from outside, `SetTrapEngineID`, because it cannot be discovered — see **The simulator**), `discovery.go` (CIDR scan, capped at `MaxDiscoveryHosts` — the prefix sizes the allocation before a packet is
  sent, so `10.0.0.0/8` was 16.7M strings and an IPv6 `/64` never finished expanding), `params.go` (bridge request structs).
- `pkg/simulator/` — simulated SNMP agents: v1, v2c and v3 with the whole USM, answering from a tree of objects on
  a loopback address, so SnmpLens can be tested and shown without a device. A leaf package — gosnmp and nothing of
  ours — so `pkg/snmp`'s own tests can drive it without an import cycle. See **The simulator**.
- `pkg/monitor/` — the poll clock and the alerting engine. `scheduler.go` owns one goroutine per monitoring session (this is what makes background mode real — the clock used to be a `setInterval` in the renderer, so closing the window silently stopped every session and every alert with it); `breach.go` turns samples into threshold/reachability episodes; `counters.go` corrects counter wraps and derives rates from the time that actually elapsed.
- `pkg/preset/` — the dashboard preset format: `preset.go` (the frozen widget vocabulary, `Validate`,
  `Estimate`, `PollOIDs`), `load.go` (reading a file off disk, listing a directory, matching a device). Pure: it
  touches no network, no database and no MIB engine. See **Dashboard presets**.
- `internal/engine/router.go` — the event router: routing runs on its own goroutine in bounded batches, with a durable watermark so a crash replays rather than loses. See **The trap path**.
- `pkg/events/`, `pkg/notify/`, `pkg/secrets/`, `pkg/service/`, `pkg/tray/`, `pkg/autostart/` — the event journal vocabulary, notification routing (syslog over UDP/TCP/**TLS per RFC5425**, webhook, email, another manager as an SNMP trap, with a durable outbox), OS-protected credential storage, the pre-GUI preference file, the fail-soft system-tray icon, and the per-user login entry (HKCU Run key / LaunchAgent / XDG autostart — never machine-wide, so it never needs elevation).
- `pkg/updater/`, `pkg/imagegate/` — in-app updates from GitHub Releases, checked against the signed manifest, and left to the package manager that owns a copy (see **Releases**), and the decode that decides whether a file is an image (see **The map**).
- `pkg/flatpak/` — whether this process is in a Flatpak sandbox (`/.flatpak-info`, never an environment variable). The updater, `pkg/autostart` and `internal/sysvc` each ask it; see **Releases**.
- `pkg/datadir/` — where an account's directory is (`Default`), and running a test in one of its own (`ActAsOwner`). It was
  worked out in eight places and guessed in ten others.
- `pkg/directory/` — asking a company's directory (LDAP over TLS, through **go-ldap**): which it is, somebody by the name
  they come in with, whether a password is theirs, the groups they are in, those of their groups included. It knows
  nothing of accounts. `directorytest` is one in memory for the tests, and starts two that are real.
- `pkg/openid/` — having a company's provider say who somebody is (OpenID Connect, through **go-oidc**): where it is, the
  question, what the browser comes back with, renewing it. `openidtest` is one in memory, and starts a Keycloak.
- `pkg/authority/` — a certificate nobody this computer trusts has signed, to be shown and compared: a directory's and a
  provider's.
- `pkg/fido/` — security keys (FIDO2, U2F) as a second factor: asking one, and looking at what it signed. See **More than a password**.
- `pkg/logs/`, `pkg/syslog/` — what SnmpLens says of itself, by level, and a message of syslog (RFC 5424) with the
  connection to whoever collects them. See **The server**.
- `pkg/program/` — running a program of the person's for an alert: checked, bounded, stopped whole, its output kept. See **Background mode**.
- `pkg/portal/` — the XDG desktop portals over D-Bus: the Settings portal's color-scheme, the Background portal, and the FileChooser the native window's dialogs are. See **The Linux desktop**.
- `pkg/mibindex/` — the MIB Workshop's index: its format, its signature, the sources it reads, and the index this
  build embeds. `pkg/mibfetch/` fetches the files it names. See **The MIB index**.
- `pkg/enterprise/` — whose an OID under `enterprises` (1.3.6.1.4.1) is: IANA's registry of Private Enterprise
  Numbers reduced to number and name (`enterprises.tsv`, embedded, read once on first use). Made by
  `tools/enterprises.mjs` and nothing else, which leaves out the contact and the e-mail address the registry
  lists beside each name — they name people — and the reserved and unassigned numbers. Discovery, the network map
  and `IdentifyDevice` give a device's vendor from its sysObjectID; `pkg/mib` gives an OID's (`vendorOf`) only
  where no loaded MIB names its place below `enterprises`, since a MIB that does says more than the registry. The
  renderer masks a DEVICE's vendor in Anonymous Mode, as it masks sysDescr: it names the make as plainly.
  `iana-enterprises.yml` runs the script monthly and keeps one issue (`tools/watchissue.mjs`, which
  `tools/gomibwatch.mjs` shares) saying how the registry differs; taking it is running the script and a pull
  request, since the file is what the binary embeds.
- `pkg/oui/` — who made a network card, by the first half of its address: the IEEE's three registries reduced to prefix and
  name (`oui.tsv`, embedded, read once on first use), the longest prefix winning. Written by `node tools/oui.mjs` and nothing
  else, which leaves out the postal address the registries list beside each name, and which is run when a release is
  prepared; `tests/oui.test.mjs` holds the table to its order and its bounds. `Made` says that an address was made up
  (its second bit), as a telephone's on Wi-Fi and a virtual machine's are, and those have no maker.
- `pkg/netaddr/address.go` — address handling shared by `pkg/snmp` and `pkg/network`. `NormaliseTarget` strips
  the brackets people paste around an IPv6 literal, because gosnmp adds its own via `JoinHostPort` and
  `[[::1]]:161` fails naming neither; zones (`fe80::1%eth0`) are kept. `SplitTarget` reads a port the target
  names (`10.0.0.5:1161`, `[2001:db8::5]:1161`) and lets it win over the port field — every dial, the trap
  sender's included, goes through it, a bare IPv6 literal's colons are never taken for a port, and `portOf` in
  `utils/targets.js` is the same reading on the renderer's side. `ListenAddress` returns the bare `:port`
  wildcard, which Go opens as a DUAL-STACK socket — `0.0.0.0` behaves identically but reads like a deliberate
  IPv4-only choice, which is how it gets "fixed" into one. `LastAddressIn` parses rather than pattern-matches.
- `pkg/network/` — pure-Go ping (**pro-bing**, no elevated privileges; `ping*.go`) and traceroute. On Linux that one is
  SnmpLens's own (`trace_linux.go`): datagrams whose time to live runs out on the way, and what the routers say of them
  read from the socket's error queue (IP_RECVERR, as tracepath does), which takes no right and no program — a server, a
  container and a Flatpak have no `traceroute`. Elsewhere it runs the system's `traceroute`, `traceroute6` or `tracert`
  (`trace_command.go`). Targets go through `netaddr.ValidTarget` before they become argv: there is no shell, so nothing
  can be injected as a command, but a value starting with `-` IS read as an option — measured, `tracert -d -w 2000 -h`
  answers "a value must be supplied for the option -h". A whitelist (IP literal or RFC 1123 hostname), not a `-`
  blacklist. macOS ships traceroute as IPv4-only with v6 in a separate binary, so an IPv6 target there runs
  `traceroute6`.
- `pkg/database/` — the two databases behind one door: SQLite (**modernc.org/sqlite**, WAL mode; in a browser, SQLite's
  WebAssembly build through `sqlite_js.go`), in one file, and PostgreSQL (**pgx**) for a server that has one. A statement
  is written once, with `?` and types both have a name for (`typed`), and `Pick` chooses where one text cannot do. What
  differs enough is settled there: SQLite's writers wait in turn, a transaction of theirs takes the right to write as it
  begins, a text a device sent is made one PostgreSQL takes, and a server's database that does not answer is an error at
  once (`ErrAway`). **The tables change by numbered steps** (`migrate.go`): each package lists its own as a `Part`, a
  step released is never changed, and what is wanted next is another one after it. `dbtest` gives a test a database of
  its own.
- `pkg/storage/` — what a supervision keeps: the sessions and their readings, the journal, the notifications, the
  history. The readings are laid out for each database (`points.go`, `points_postgres.go`, partitions by the week). Data
  points are **batch-buffered**: `QueueDataPoints` appends to an in-memory batch flushed by a ticker goroutine, not
  written per-call, and in SQLite a thousand readings a transaction (`flushPoints`), since whoever else writes, the trap
  listener first, waits for the whole of the one under way. Sessions keyed by generated UUID.

Multi-target operations run concurrently with goroutines; one `BulkResult` per target is collected and returned.

**A Response's error-status is read before its varbinds** (`pkg/snmp/errstatus.go`). gosnmp returns a refused
request WITHOUT an error, carrying the request's own varbinds with NULL in each, and `formatSnmpValue` renders a
NULL as 0. So a v3 GET below the user's level, which the device answers authorizationError, came back as a read of
0; `TestConnection` said the identifiers worked; a walk found an empty subtree; and a polling session charted zeros
from a device refusing every round, up all the while. Every read now turns a status into an error naming it as RFC
3416 spells it. Two are asked again, as net-snmp's snmpget does, at most 2n requests for n OIDs: a status whose
error-index names a varbind costs that OID and the rest are resent (SNMPv1's noSuchName otherwise blanked a whole
chunk of a poll over one missing object), and tooBig halves the chunk. A walk is `walk.go`, gosnmp's with the status
read, since gosnmp's ends on any status in silence; noSuchName ends it, as snmpwalk reads it. And gosnmp's
"incoming packet is not authentic" — how every SNMPv3 refusal at authNoPriv and authPriv ends, the Report naming the
check being unauthenticated and set aside — is said as what it means (`explain`). `gosnmpcontract_test.go` holds
gosnmp to both the silence and the wording.

**A silent device costs one round of timeouts and a confirmation, however many OIDs are asked for** (`readOIDs`): each
chunk of thirty used to be waited for in turn, 12 s for 180 of them at one second and one retry. One that refuses
whoever asks is left at once. One that left a chunk unanswered is asked for its uptime and nothing else, which every
agent has: a part of the agent may hang, or large answers be lost, while the rest answers, and the other chunks are then
asked for as before. Every OID that was not asked for has its own entry that says so and why (`notAsked`), so what
compares the errors of a device's OIDs compares `snmp.DeviceError` of them.

## MIB lifecycle

Standard SNMPv2 MIBs are embedded via `//go:embed mibs` in `main.go`. On **every start**, `app.startup` copies whichever of them is missing to the per-user config dir, which is what heals a partial directory, points the core load there (`mib.InitPath`), and loads core modules (`SNMPv2-SMI`, `SNMPv2-TC`). Users add their own MIBs into that same persistent directory (via the import UI / drag-&-drop), so it is the single source of truth at runtime — not the embedded `mibs/`.

**Folders added in the MIB settings load from where they are, with every folder under them** (`pkg/mib/library.go`,
`folder.go`). Go holds the added folders (`SetMibDirectories`, given by `mibStore` before every load) and the MIB
engine is shown one set of files through the library's `Source` (`loader.go`): the MIB folder first, whose own
subfolders are not read, then each added folder. Only the files at an added folder's top used to be read, so a
collection, which is a folder a vendor, loaded next to nothing (#343). A file goes by its path below the added folder,
with `/` on every system (`cisco/CISCO-SMI.my`): the name it is switched, loaded and opened by, and for a file at the
top the one it always had. A base name would not do: netdisco-mibs has D-Link's `PriL3mgmt.mib` and Nortel's, two
modules. A name an earlier folder holds is shadowed (`Shadowed`), and two names declaring one module are settled by
`Preferred`, as anywhere, the earlier folder's on a tie.

`ReadFolder` alone reads an added folder. It lists the files that pass the import gate (`ClassifyImport`) AND declare a
module, because a load error quotes the file and that folder is not curated: a PDF or a key there is never parsed, and
a file that can be no MIB by its extension is not even opened (`neverMib`: a photograph OneDrive keeps online is
downloaded by whoever reads its first byte). It goes down a level at a time, follows a link once and after the real
folders, and enters neither the MIB folder nor what is kept beside it — a deleted MIB is in `mib-backups/` — nor
another added folder, which is read on its own. It stops at 50 000 entries, and a folder cut there is SAID to be
(`Partial`, in both windows and the log). Every load lists the folders again, so a file put there since is loaded; a
folder that cannot be read, a disk unplugged, holds nothing and keeps its switches.

The editor still writes the MIB folder only (`resolveMibPath`): a file of an added folder opens as one from outside
(`MibEditorRead` falls back to it by the name the library knows it under, `Service.FilePath`, never a path), and saving
writes it into the MIB folder, where it loads ahead of the original — never back into a folder that may be the
system's.

**An import stores a file under the module it declares, once** (`internal/app/mibimport.go`). An archive of MIBs
can hold one folder per release with the same file name in each, named after products rather than modules: the
import used to copy every file under its own name, so a folder of several releases kept whichever was written last
and reported a success for each, and two modules shipped as `mib.txt` overwrote each other. Now the files are
grouped by declared module, identical copies are one version, and `mib.Preferred` keeps one — a text that parses,
then the newest LAST-UPDATED or REVISION, then the caller's order (shallower folder, then the later path read with
`NaturalLess`, since LAST-UPDATED is often left unchanged and "1.10" is newer than "1.9"). Every other version is a
skipped result saying which was kept and why it lost, with its `Source` path, so the report can import it instead
("use this version" — `ImportMibFiles` of that one path, which replaces the kept one). A module the directory
already holds, under any name, is replaced with the previous file in `mib-backups/`. A bundled module is refused by
MODULE, not by file name: `snmpv2-smi.txt` declaring SNMPv2-SMI went in beside the bundled one and, the module map
being last-wins, replaced it. The report (`utils/importReport.js`, `mib/ImportReport.svelte`) is one row per module
with Go's verdict on it, and opens only when there is something to read.

**A ZIP archive is imported as the folder it would be once extracted** (`internal/app/mibarchive.go`), with the
same results file for file: on the whole of netdisco-mibs, 5 278 files, the two leave the same MIB folder. Nothing is
extracted: each entry is read in memory, faces the gate a file faces, and only a MIB is written, under its module's
name, so an entry's path decides nothing of where. What the archive DECLARES is bounded before anything is read
(50 000 files, 512 MB, 16 MB each; `archive/zip` stops at the size an entry declares), and one that is damaged, too
large or under a password is refused whole, on one line that says why. An entry's `Source` is its path THROUGH the
archive, `…/pack.zip/1.0/box.mib`, which `ImportMibFiles` takes back (`throughArchive`): that is how "use this version"
works on a version nothing extracted. An archive inside a folder or another archive is not opened, nor an Office
document, which is a ZIP holding `[Content_Types].xml`.

Persistent data location (`os.UserConfigDir()` + `SnmpLens/`):

| OS | Path |
| --- | --- |
| Windows | `%APPDATA%\SnmpLens\` |
| macOS | `~/Library/Application Support/SnmpLens/` |
| Linux | `~/.config/SnmpLens/` |
| Linux, Flatpak | `~/.var/app/com.snmplens.SnmpLens/config/SnmpLens/` |

Contains `mibs/` (extracted + user MIBs), `presets/` (dashboard presets — a SIBLING of `mibs/`, never inside
it), `state/` (the interface's documents, see **The interface's documents are Go's**) and `monitoring.db`.

## The MIB index

The MIB Workshop (`design/mib-workshop.md`) answers "which module defines this OID" and fetches that module with
what it imports. SnmpLens ships no vendor MIB — none of the collections licenses the files — so what it carries is
an INDEX of facts: for each module of each source, its file, SHA-256, size, imports and OID subtrees.

`pkg/mibindex` is the format: gzip over lines of text (a diff between two indexes is readable), strictly
validated both ways — `Encode` refuses what `Decode` would, so nothing is published that no copy can read — and
bounded, since it is downloaded (`MaxDecoded`: gzip turns kilobytes into gigabytes for whoever does not count). A
subtree is a definition whose parent the module does not define itself: an OID's module is the one with the
longest subtree above it. The sources are declared in `pkg/mibindex/sources.json` — a repository, a branch, the
folders in the order a module several of them hold is looked for (Cisco's `v2` before its SMIv1 copies in `v1`),
and what the source says of its files.

`pkg/mib`'s `IndexTree` reads a source the way the library is read — the import gate, `DecodeSource`,
`repairSource`, `Preferred` among files declaring one module — so the index says what SnmpLens's engine will make
of a file before anybody fetches it. One deliberate difference: a source's own copy of a module gomib carries is
never served (`gomibBaseModules`, held to gomib by `gomibcontract_test.go`), because an old or damaged SNMPv2-SMI
in a source took the OID of every module of that source with it.

`tools/mibindex` fetches each source (a partial, sparse clone of its declared folders, with
`.git/info/attributes` turning every conversion off, so a checksum is that of the blob a copy will download —
checked against raw.githubusercontent), builds, and signs. A build that loses more than a fifth of a source's
modules against the previous index is refused: a broken fetch looks exactly like that. Measured on 2026-12-08:
23 210 modules from the four sources, 1.63 MB compressed, about three minutes and 5 GB at peak (pysnmp's corpus in
one load), and two builds of the same commits identical but for the time.

**It is published in SnmpLens/mib-index, never in this repository's releases**, whose latest is what the updater
reads. `mib-index.yml` is a reusable workflow: a pull request touching the builder runs it whole on the real
sources and publishes nothing; mib-index's own workflow calls it weekly with `publish: true` and the secret. The
jobs are split as `release.yml`'s are — the build reads tens of thousands of strangers' files with no secret and no
write permission; the signing job runs SnmpLens's code on one file, decodes it before signing, and checks the
signature against the keys main embeds. The key is the index's own (`pkg/mibindex`, `PublicKeys`), never the
updater's: the key that lets SnmpLens replace itself must not sign a file built from third parties' MIBs.
`mibindex keygen` writes the private half to a file and never prints it.

**The last eight releases are copied to mib-index's GitHub Pages** (`mib-index-pages.yml`, another reusable workflow
mib-index calls after each publication), each under its tag, for the one reader that cannot read a release: the
browser demo. A page reads GitHub's API but not a release's files, which GitHub's storage serves without
`Access-Control-Allow-Origin`; Pages serves every file to any origin. A copy and never a source: the API still says
which release and which files (`assetURL`), and every file is checked against the index's key as on the desktop.

**SnmpLens embeds a published index, committed** (`pkg/mibindex/index/`, `Embedded`): the release as SnmpLens/mib-index
signed it, held to the index's key by `TestTheEmbeddedIndexIsSigned`, and refreshed by `go run ./tools/mibindex take`
(the latest release, checked, never an older one) in a pull request before each release. A checkout builds, and the
tests run on the real index. It is decoded on first use (about half a second and 22 MB).

**Finding is local, fetching is not** (`internal/app/mibworkshop.go`). `MibIndexFind` reads the index alone: the
modules that start on the OID's path BELOW the node the loaded MIBs name it after (`mib.Service.NamedAt`), deepest
first. Past the first few, the modules on any path start at the top of the tree — old collections define
`enterprises`, `private` or `mib-2` over again — so the cut is what keeps the answer short; a module a file of the
library already declares is offered as one to switch on (`LibraryModules`). `MibIndexFetch` fetches a module with
every import the library lacks (`Closure`: an import from the importer's own source first, then the copy the engine
read without an error; never a module the engine carries, `mib.EngineCarries`), from raw.githubusercontent.com at the
commit the index names, every redirect refused and each file held to the index's size and SHA-256
(`pkg/mibfetch`). One file that fails imports nothing: a module without its root is not worth importing. What
passes is staged in `mib-temp/` and handed to `ImportMibFiles` by path, as a drop is, so it faces the same gate.

**The renderer asks where the question arises** (`mib/MibFinder.svelte`, opened through `stores/mibFinder.js`): on a
walk's row or a GET's result whose OID the loaded MIBs name short of an object (`namedShortOfAnObject`: its details
carry no syntax), and from the MIB panel for any OID. After a fetch the MIBs are loaded again and the OID asked
again, because only a load says how deep a module goes: named deeper is the answer, named where it was means no
source defines it. The Operations results ask `ResolveOids` again on every load, or the rows would keep the names
from before it. The demo refuses the fetch.

**The sources asked are the person's** (`internal/app/mibsources.go`, `settings/MibSources.svelte`): which of the
index's sources the finder asks and in what order, kept by the renderer (`stores/mibSources.js`, carried by a backup)
and given with every search and every fetch, so Go holds none of it. Both lists are absent-means-yes: a source a
newer index adds is asked, last, and switching one off is written on purpose. A copy the engine read without an
error still comes before the order. **A newer index is downloaded when asked** (`MibIndexUpdate`, through
`mibindex.FetchLatest`, which `tools/mibindex take` uses too) into `mib-index/` beside `mibs/`, and refused when it
is not newer than the one answering. It is checked against the index's key every time it is read, since whatever
can write the configuration directory can write it, and set aside, with the reason shown, when it fails; a SnmpLens
update carrying a newer index supersedes it. The settings count the modules from the compressed index as it
streams (`mibindex.Count`: 43 ms, against 0.42 s and 23 MB for a decode), and where a file of the MIB folder came
from is found by its checksum (`ListMibOrigins`, `mibindex.WithChecksums`), with no record kept of what was fetched.

**The object names are a file per source, downloaded when asked** (`pkg/mibindex/symbols.go`, `release.go`;
`internal/app/mibsymbols.go`). The index names modules and their subtrees; to find a module by an object it defines,
every name it defines is needed, with its OID and its kind — 1.3 to 8.3 MB compressed per source, 19 MB for the four,
which is why they are not embedded. `mib-symbols-<source>.gz` is built from the very load that builds the index
(`tools/mibindex build -symbols`, from `IndexTree`'s `Symbols`), held to the previous build's as the index is, signed
with the INDEX's key and published in the same release, which SnmpLens/mib-index tags by the index's build time
(`ReleaseTag`: `index-20261209-011620`). A separate file and not a field of the index, because v1.10.0 refuses an
index header it does not know: changing the light format would have cut every copy already installed off the next
index. The format is the index's discipline again — gzip over lines, a header (`snmplens-mib-symbols 1`, built,
engine, source), each OID written as the arcs it shares with the one above it and the rest (almost a quarter smaller
compressed), strict both ways, bounded and fuzzed, names held to `^[A-Za-z][A-Za-z0-9_-]*$`.

A file of names belongs to ITS index: `MibSymbolsFetch` asks for the release of the index ANSWERING
(`FetchSymbols`, by tag, never `latest`), and `CheckSymbols` holds what arrives to the key, then to that source and
that build time. It is kept in `mib-index/symbols/` and verified every time it is read, set aside like the index when
it fails; a newer index makes the names `older`, said in the settings with the download again. A release built before
the names existed answers `unpublished`. Sizes are read from the release's description (`MibSymbolsOffers`: one
GitHub API call, cached by tag), shown on the download buttons.

## The MIB Library

`design/mib-library.md`. The Library lists MODULES, the library's and the index's, each in one state read from what
Go already decides (`internal/app/miblibrary.go`): the verdict on its file (`MibFileStatuses`), the dependency graph
(`Present`, `BuiltIn`) and the copies the sources asked hold. Nothing judges a file again, so the Library and the
screens listing files cannot disagree. `MibLibrarySearch` reads a dotted query as an OID — the loaded modules on its
path, then the index's that start below where the loaded MIBs name it, the finder's rule — and anything else as part
of a name, the exact name first. `MibModuleInfo` adds what a loaded module says of itself (`mib.Service.ModuleIdentity`),
its imports and its importers. A module's vendor is its root's enterprise (`pkg/enterprise`), not a field of the index:
870 of them in the index of 2026-12-08.

**The Library is a view of the MIB tab** (Ctrl+7; `MibTabPanel.svelte`, `MibLibraryPanel.svelte`,
`miblibrary/ModuleDetail.svelte`), beside the Editor; which one shows is `stores/mibView.js`, remembered, and other
screens ask for one through it (`showMibView`, `openInLibrary`, a stamped request claimed once). What it decides is
`utils/mibLibrary.js`, pure and tested under node — which modules an action applies to, which folder of the settings a
module's file is switched in — and the states are Go's, held to `miblibrary.go` by the test. Switching a module on or
off is the settings' flag (`mibPathsStore`) followed by a load, since the state shown is the load's. Settings → MIBs
keeps what is set once, the folders and the sources; the file checkboxes, the missing dependencies, the dependency
tree and the diagnostics moved to the Library, so that one screen judges the files.

**The sources are searched in the same list** (step 3): "With the sources" (`librarySearchesSources` in
`stores/mibView.js`, remembered) asks `MibLibrarySearch` with `index`, and a source can be kept alone. A module only a
source holds is fetched from its row, a selection or its detail — from its preferred copy or one the person picks —
through `MibIndexFetch`, the finder's own, one module after another, a module an earlier fetch brought as an import
not fetched again (`fetchSummary`); then the MIBs are loaded, which is what moves the rows to their new state. A fetch
that simply worked is a notification; a problem, an import no source holds or an import report that needs reading
opens `miblibrary/FetchResult.svelte`. The finder opens the Library at its OID with the sources on
(`openInLibrary({ sources: true })`).

**A module is found by what it defines** (step 5, `librarySymbols` in `miblibrary.go`). From three characters
(`symbolQueryMin`), a query that is not an OID is looked for among the definitions: the loaded MIBs' (`mib.Symbols()`,
the editor's cached catalogue, nothing to download) and, with the sources, the downloaded names of the sources asked.
Each module comes once, after the modules the query names, by its best definition — the name whole, then its
beginning, then a part, alphabetical within each, the loaded definition before a source's — and the row carries it
(`MibLibraryRow.Symbol`: name, OID, how many more). The names are searched in `mibindex.SymbolSearch`: each distinct
name once in lower case with its capitals as bits, the symbols bearing it as offsets, a symbol's module found by
binary search and its OID rebuilt from the module's deltas only for a row shown. Measured over the four real sources:
read in 6.6 s and about 300 MB at peak (`ReadSymbols`, so every file is validated as on arrival), 79 MB held, a
query in 4 to 38 ms (89 ms for `ent`, which 19 370 modules match). It is read in the background on the first search
that needs it — that page says `symbols: "reading"`, and `mib:symbols` tells the Library to ask again — and dropped
by a download or a removal (`gen`), so it never describes a set of files that is no longer the one kept. A search
that finds nothing while sources asked lack their names says which (`symbolsLacking`), and the Library offers each
download there.

**A module's dependencies are a diagram** (`miblibrary/DependencyDiagram.svelte`, laid out by `utils/mibDiagram.js`,
pure and tested): its importers above, what it imports below, each module in the layer of the LONGEST chain leading to
it, so every arrow goes down; an arrow crossing layers is routed through a point in each, the layers ordered by
barycentre and placed so arrows run straight. An import another path already reaches is drawn only while one of its
ends is pointed at, or with "every import": every vendor module imports SNMPv2-SMI, SNMPv2-TC and SNMPv2-CONF
directly, and drawn, those arrows crossed the whole picture. A cycle's closing arrow goes back up, beside the boxes.

**What the head of a library file says is remembered** (`pkg/mib/headcache.go`): whether the gate lets it in, the
module it declares and what it imports, while the file keeps its size and modification time. Each question about the
library reads it again (`Service.library` lists every added folder), and one per FILE is quadratic, so what concerns
several files asks `Service.Files` once and never `FilePath` for each. The head is 64 KB, and 256 of a text that names
no module in that: three of 3Com's modules in netdisco-mibs open with 13 to 47 KB of licence and history, and declared
nothing while 8 KB were read. Two more squares went with subfolders, which make a library of thousands ordinary: gomib
copies its whole list of diagnostics each time it is asked, so they are sorted by module once per world
(`world.report`), and the catalogue's index is kept with it instead of being made again for each file analysed.
Measured on the whole of netdisco-mibs added as ONE folder, 4 887 MIBs in 129 folders: listed in 3.6 s the first time
and 28 ms after; loaded in 19 s, from about 50; the verdicts in 39 s the first time after a load, where they had not
ended after five minutes, and 45 ms after; a Library search 0.24 s. The native window holds 2.9 GB there. The classic
one is sent the whole tree as one JSON message, 202 MB, and went past 5 GB; with 2 100 MIBs it takes 2 GB.

## The port mapper

*Network → Port map* says what is plugged into which port of a switch: the MAC addresses it learnt on each, the IP
addresses ARP caches give them, their names by reverse DNS, and the neighbour LLDP or CDP names on a port.
`pkg/portmap` reads the tables and is pure; `internal/app/portmap.go` walks them (`Client.Record`, which keeps
gosnmp's types) and resolves names, one scan at a time and cancellable. Every table is read by its index, never by
its position in a walk, and four facts about real switches decide the shape.

**A bridge port is not an interface.** BRIDGE-MIB numbers what it bridges from one and `dot1dBasePortIfIndex` says
which interface each is; a forwarding entry names the bridge port. The simulated Catalyst 2960 numbers ports and
interfaces alike, so the unit tests use a switch whose interfaces are 10101 and up, where reading one as the
other puts nothing anywhere — and the simulated Catalyst 9300 starts its front ports at ifIndex 9 for the same
reason, over the wire.

**Q-BRIDGE first, BRIDGE-MIB otherwise, and Cisco VLAN by VLAN.** Q-BRIDGE says which VLAN a station is on. A Cisco
switch answers BRIDGE-MIB one VLAN's context at a time — the community indexed by it (`public@20`) or, in SNMPv3,
the context `vlan-20` — for the VLANs `vtpVlanState` lists, at most 64, the reserved 1002-1005 left out; without a
VLAN it answers VLAN 1's. So every other VLAN is read in its own context even when the default one has entries,
and those entries are VLAN 1's (`Build` reads them so once `ByVLAN` is given). It used to be read only when the
default context had nothing at all, which a real IOS switch never offers: a port map showed VLAN 1's stations and
missed every user. The simulated Catalysts answer as IOS does, so the integration test exercises it.

**The number LLDP gives a local port is the agent's choice**: an ifIndex on most switches, a bridge port on others.
It is resolved through `lldpLocPortTable` by the interface name when the agent names it so, then as a switch port
under either reading, and only then as any interface — a switch whose VLAN interface is ifIndex 1 otherwise puts
bridge port 1's neighbour on the VLAN.

**An uplink is a port towards more of the network**: its neighbour says it is a switch or a router (LLDP's and
CDP's capability bits), or — when its neighbour says nothing — there are six stations or more behind it. A
neighbour that says it is an access point, a phone or a host is the end of the line however many stations it
bridges for. And the capabilities are read telephone and access point FIRST: a desk phone says bridge as well, for
its PC port, and read bridge-first it was a switch, which made its port an uplink. `pkg/topology`'s `kindOf` reads
them in the same order.

**An aggregate is one port, and its cables are where its neighbour is heard.** The addresses are learnt on the aggregate and
LLDP speaks on each member, so `ifStackStatus` is read and an aggregate takes its members' neighbour (`Port.Members`):
without it the port to the core had no neighbour and every station of the building on it.

A switch knows MACs, not IPs, so the ARP caches of devices the person picks — the routers and layer-3 switches that
route for its stations — are read too, each with its own identifiers (`buildPortMapRequest` goes through
`getEffectiveSettings`). Reverse DNS runs sixteen at a time, 1.5 s each, at most 1024 addresses.

## The network map

*Network → Topology* draws the network from what its devices say of their neighbours: every device walked is a
node, every LLDP or CDP neighbour it names is one too, and every neighbour is a link from the port it was heard on.
`pkg/topology` draws, reading neighbours through `portmap.Neighbours` (any interface, bridged or not: a router's
neighbours are on routed ports); `internal/app/topology.go` walks.

**The same device is one node.** A neighbour is matched to a device walked by its chassis ID (`lldpLocChassisId`),
then by its name with the domain left off ("core-sw-01" and "core-sw-01.corp.example"), then by an address the
device answers on (`ipAdEntAddr`), the order in which they are reliable (`pkg/topology/identity.go`). Two devices that
say chassis IDs of their own are two whatever their name, and a name two have says neither; an ID that is no address, a
card's name, goes with the machine's. A neighbour nobody walked is a node too, merged across the devices that name it, drawn dashed.

**The same link is one line.** A device says its own port as ifName gives it and its neighbour often says the long
form, so two links between the same nodes whose ports read the same once shortened — the first two letters and
the numbers, `Gi1/0/1` and `GigabitEthernet1/0/1` — are one, marked as seen from both ends; a link one end alone
reported is drawn dashed. A device's kind is LLDP's capabilities, else `sysServices` read as devices fill it in
rather than as RFC 3418 words it: a switch 2, a layer-3 switch 6, a router 78, a server 72.

**Following neighbours reaches devices nobody listed.** At the management address LLDP (`lldpRemManAddrTable`) or
CDP gives, hop by hop to the depth asked (at most 3), each address once, four walks at a time, 64 devices at most,
cancellable. A neighbour that is a target is asked with its own identifiers, any other with the defaults — the
renderer sends both (`buildTopologyRequest`). `crawlTopology` takes the walk as a function, so the bounds and the
choice of identifiers are tested without a network; over the wire, `TestABenchIsMappedAsOneNetwork` follows a
cabled bench of simulated devices from the core to the phone behind an access switch, every link reported by both
of its ends (see **The simulator**, the bench).

The layout is the renderer's (`utils/topology.js`), a force-directed one that starts every node on a circle in Go's
order: the same map is drawn the same way every time. Drag, zoom, a node's links on click, SVG export.

**In the native window a map stays** (`internal/native/netmap.go`, `topology.go`, `topoplace.go`;
`design/live-map.md`): several of them, each with its devices, their places and a picture under them, in a document a
backup carries (`snmplens_native_maps`), and what every device last said in one it does not
(`snmplens_native_map_seen`, `topology.Sighting`). `topology.Draw` draws from the sightings alone, so a map opens as it
was left before anything is asked, and a device that stopped answering keeps its name, its place and its links: a link
only silent devices reported is `Lost`. `Lifecycle.ReadMap` is a round (`internal/app/livemap.go`): one GET a device,
and the neighbours walked again every five minutes at most, or when a device stopped or came back. By hand first, then
at the period chosen, counted from the end of the last round and only while the map is drawn.

A device answers (green), answers with alerts nobody acknowledged (orange, `storage.OpenAlerts`) or does not (red),
with a mark beside the colour. An alert that ended by itself is none: a linkDown whose port's linkUp followed, a
reading back in its band. A trap is known by the address it came from, any of the device's, so all those it gives are
asked for; and acknowledging stops at the newest alert that was read, or one that arrived meanwhile would be
acknowledged unseen. A place given by hand is never moved by a round: a device that appears is put beside what it is
linked to (`placeDevices`), and one linked to nothing is `Alone` and moved once, when its first link is known. The
layout goes over what is linked only, the others in rows, or the devices without LLDP pushed the network into a
corner. The drawing grows with its devices, what is on it kept as arranged (`grow`), and a name too small to be read is
not drawn: every target is on a map by default, and hundreds of them are drawn at every frame.

**Its devices are gathered by one thing at a time** (`topogather.go`, `netMap.Group`, `design/map-groups.md`): their network,
their site, their VLAN, the switch they hang from, their role, the group of their target, or nothing. `p.groups`, `groupAt`
and `groupOf` are what the outlines are drawn around, by a key: a network's is its prefix, any other's is `mapKey(by, id)`,
so a name given to a site is kept beside the networks'. `p.nets`, `netAt` and `netOf` stay the true networks, which the
paths, the search and their layer read. Each gathering has places of its own (`netMap.Others`, exchanged by `showView`),
the infrastructure's apart. A site is read by `topology.Sites`: written on the target, else sysLocation, free text in which
the cables say which end names the site (`siteIsLast`), else what the device is plugged into. A device whose group changed
is given a place again (`strays`), unless a hand put it there. Gathered by VLAN, the VLANs are read and taken off the links
again before anything is drawn: `m.reads` says what is asked, `m.layer` what is drawn.

**A group is folded into one bubble, and only the drawing knows** (`topofold.go`, `netMap.Folded`). `sift` puts a node of kind
`foldKind` in `p.graph` for it, its devices `held` by that, so whatever flies to a device or draws from one goes through
`drawnAs`; `p.all`, and what is worked out from it, does not change. The links keep the devices they are between: `laid()` is
the graph with their ends at the bubbles, for the layout, `ends()` where one is drawn, and `endsOf` has their threads leave from
the bubble. Its devices keep their places in `Spots`, moved with it (`followFolds`), so opening is taking the key out. Under the
pointer a bubble is its GROUP and never a device (`nodeAt`). The map's keys are function keys (`mapKey`: F8 the next problem, F9 a
fold), since a letter with no focus filter also arrives while a field is typed in.

**A map may be a part of another** (`topochild.go`, `design/linked-maps.md`): it keeps which part, never which devices, and
`partOf` finds them on the graph of the map it comes from at every `redraw`, before the layers are drawn, which are then cut
to it (`cutOut`). `devicesOf` answers for the map shown alone when that is a part. What decides who is on it is the whole
map's: `Told`, `HideHeard`, `Followed`, and the whole graph for the sites, since where a device is is read from the others.
What asks for the map's settings asks `lineage(m)[0]` for those.

`p.all` is the map shown and `p.entire` the outermost one, layers included: a path is followed over the second and drawn on the
first, which `p.byID` and `p.node` tell apart. A map gone to by a cable, a path or a search is gone to with `jump`, which
remembers the one left (`mapCame`), and never with `showMap` alone; one that goes to a map after the frame's `redraw` has the
graph of the last one placed on it unless it is drawn again there. `farPart` is the map of a device a cable leads to: the
outermost one on which the two ends are apart, or a floor of Paris would have a map for one device of Lyon. A search reads the
other maps on a page of its own (`readPage`, a copy of `topoPage`), 4 ms a frame, so what `partOf` and `gather` write must stay in
the page's own fields.

**The maps are written as they are changed** (`topokeep.go`): a write that failed is tried again and the line under the map says
so, and `keepMapsNow` writes on the window's goroutine at its `DestroyEvent`, after the write under way, since `os.Exit` follows.

**The networks are found from the addresses** (`topology.Networks`, `toponets.go`, `topogroups.go`). A device is in the network
of the address it is ASKED at, or heard at, by its own mask, else the narrowest one another device gave around it, else a
/24 or /64 marked `Assumed`; one asked at loopback, as the simulator's are, goes by its own addresses, and among several by the
network most of the switches and routers linked to it are in: a core has an address in every network, and the largest
one is its users'. Networks' names never meet (`drawTags`): one that would is written without its addresses, or under
its network, or, the smallest networks' first, not until the map is seen from nearer. The names given are
the document's, by key, and so the same on every map. `layOutNetworks` lays each group out by itself, a large one in fans
around what its devices hang from (`fans`), and the groups as blocks, and runs again only when `anew` says so: never once a device has been placed by hand (`mapSpot.Hand`).
What changes is seen moving (`topomotion.go`): `p.pos` is where a device IS and `motion.at` where it is drawn meanwhile,
so nothing but the drawing reads the second, and a frame is asked for only until `motion.until`. A test holds a map
`Still`, or what it clicks is on its way.

Neighbours are followed as far as they go when asked (`app.EveryHop`), 500 devices at most, and then
`Lifecycle.ReadMap` asks nobody but the targets, private addresses and those on a network of a device that answered
(`near`): the provider's router names the provider's network, and the default community would follow. The classic window's
map and the agent's keep three hops and 64 devices.

**A device without LLDP or CDP is put where a switch has learnt its MAC address** (`topology.Locate`, `Sighting.Behind`,
`readTables`): on the switch with no other between the two, one being between when it has learnt them on two ports of its
own. Every switch of a VLAN has every address, so the first one found would put the whole network on the core. `Draw`
supposes a link only between parts that no link joins, so what LLDP says is never contradicted, and marks it `Supposed`.
The tables are read when a part is apart, on Refresh and every half hour at most, a Cisco switch's VLAN by VLAN as the
port map's.

**Three hundred devices are drawn at every frame**, so how they are drawn is measured, not assumed: 160 ms over an empty
page before, 11 after (2560×1400, an integrated card). Gio has the card go over a shape's whole rectangle, so one path a
link went over the window a hundred times: `topoLines` draws the lines of one colour that are near each other as one
shape, each cut in pieces. A device is a picture made once per look and drawn as an image (`toposprite.go`), except past
`topoLarge`, where making the picture costs more. An icon keeps its operations (`icon/lines.go`). Whatever is added per
device or per link is added to one of those, and a colour or an opacity is rounded, or each is a shape of its own.

**What is under the devices is on tiles** (`topotiles.go`), as a road map's: with five hundred devices, working the outlines
and the links out again was two thirds of the card's time at every frame. A tile is known by a sum of all that is in it,
drawn as shapes when it is new, then painted by a goroutine as Gio would draw it and put as a picture. That holds only if
the map moved is the same to the last bit, so it moves by whole pixels (`mapPlace`) and what goes on a tile is given from
the map's corner (`on`), never from the canvas (`at`). The wheel goes to its zoom by degrees (`zoomBy`): the tiles there
are, or those painted ahead for where it is going (`paintAhead`), are stretched meanwhile, and only while nothing else moves.
In a page nothing is painted, a page having one thread. **Nothing large is drawn in a round clip**: Gio masks everything in
one on its own, through a picture of its own. A dialog or a card is a rounded fill (`kit.Fill`, by its corners when it is
large) under a plain clip, and what would reach its corners is covered (`kit.Corners`).

**A network is moved as a body among others** (`toposway.go`): what is held is where the pointer is, what is linked to it
is pulled, and those that would be over another are pushed apart by their outlines. `p.rest()` ends it: it settles, writes the
places, `Hand` for what was held alone. What was placed by hand is `fixed`: only what is held moves it, until it is let go of,
and what is dropped over it is what `yields`. Whatever changes the map or its layout calls it first. The shapes (`toposhape.go`)
place blocks, networks or devices, from `trees`, whose root is the nearest to all the rest; the organic one starts from the
star, or its links cross. A joined line (`topothread.go`) is all the links between two networks, and what it is between is
`threadEnd`: a network, or a device in none.
Where a device is in its site (`topology.Places`, `topofloor.go`) is three more groupings, floor, room and rack: what nobody
says is a group of its own, never a guess, and a rack is a block the layout leaves as it is (`block.stacked`). A start chosen
by a person (`netMap.Starts`, `topostart.go`) goes
to `trees` through the layout alone, never from `ranksOf`, or what is behind a device would change with the drawing; `From`
is what the last layout really started from, which is what is marked.

**A plan is a map of a network that is not there yet**, drawn by a person (`Plan` in a `netMap`): `.claude/rules/network-plans.md`.
**What a cable is and the ID on its label** are written by a person, and kept on its ports: `.claude/rules/cables.md`.

**What runs along a link is what its port counts** (`toporates.go`, `Lifecycle.ReadPorts`, `pkg/traffic`): the octets and
the speed of one end of each link, by its ifIndex, which `topology.Heard` and `Behind` keep for that (`Link.AIndex`,
`BIndex`, not sent to the classic window); the end that counts nothing is left for the other (`mute`). Nothing is animated
that was not read. Frames are asked for thirty times a second (`flows`), and only while something runs. Each way is
coloured on its own side (`topoload.go`, `laned`); packets a port threw away (`Flow.Dropped`) are red whatever the share
is; and a real speed written by hand is the PORT's (`netMaps.Speeds`, by device and port), so the same on every map and in
the formula "Keep watching" gives a session (`realUseFormula`).

**The map can be in a window of its own** (`mapwindow.go`, `design/map-window.md`), and is drawn in one at a time: the tab
says where it went. Both windows lay out the one `ui`, each from its own goroutine and under `ui.frames`, and the map's
swaps in a theme of its own (`Theme.Twin`), since what a theme knows of the pointer and the size is one window's. Nothing
is asked of a window under that lock (`mapWindow.ask`, done by the window's goroutine once the frame is over): on macOS
Gio's `Perform` waits for the main thread, which may be giving the other window its frame. Whether the map is part of what
is being laid out is `mapHere`, never the tab chosen. What the map opens elsewhere (a sheet, the events) opens in the main
window, which is raised where a program may do so. A browser page has one canvas, and no such button.

**The map's toolbar is one line and three panels** (`topobar.go`, `design/map-toolbar.md`): how it is drawn, what is drawn
over the links, what is asked of it, and a gear for the rest. Something new goes in the panel whose question it answers,
never beside them: a button that comes and goes moves the map. A layer's colours are explained under its switch
(`legendOfLayer`), the whole legend being for a picture and a map alone on a screen (`wholeLegend`); what a layer finds
wrong is on the line under the map (`statusParts`), whose height does not depend on what it says. A panel is
`kit.Popover`, which leaves the bar out of the area whose press closes it.

**A view is a name for how a map is looked at** (`topoviews.go`, `design/map-views.md`): the grouping, the infrastructure
alone or not, the shape, the layers, the traffic, joined links and folds, never which devices there are nor where. Ten are
in the program (`readyViews`), a person's own in `netMaps.Views`. `look` goes through `showView`, `setLayer` and `setTraffic`,
as the buttons do, so each grouping keeps its arrangement; whatever a new setting of the map adds belongs in `mapView`,
`viewNow` and `is`, or a view kept with it comes back without it.

**A map is exported as it is drawn** (`topoexport.go`, `topodrawio.go`, `design/map-export.md`): a PNG of the size
asked, with or without a background, an SVG, a draw.io diagram or its devices and links as CSV. The preview and the
picture are `drawSheet` at two sizes, over the canvas's own `topoDraw`, on a copy of the page put back afterwards: whatever
`topoDraw` keeps from one frame to the next is reset there, or an export changes what the pointer is read against. A
picture is drawn in tiles, a graphics card having a largest texture, and a transparent one is divided by its opacity in
linear light, as Gio multiplied it.

**What is on the map and what is drawn of it are two graphs** (`sift` in `topocore.go`): `p.all`, and `p.graph`, which
leaves out what the infrastructure view folds into a switch (`foldOf`) and what an isolation hides (`topofocus.go`).
Whatever asks about the network reads the first — paths, counts, the legend — and whatever draws or points
the second, `drawnAs` giving the device that stands for one not drawn. The infrastructure has places of its own
(`netMap.Others`, exchanged by `showView`), or arranging it would undo the whole map; an isolation has none, and writes no
place. What stops with a device, and the weak points, are asked of neither but of the whole network as every device last
described it (`p.network`, `design/outage.md`), which a maintenance and the agent are told of too. The right button both moves the map and opens its menu (`topomenu.go`), told apart when it is let go of. The menu
is drawn by the shell and not by the page: a `kit.Menu` places itself in the window, where the pointer pressed. What is
chosen, gone to or under the pointer in a list is lit by one file (`topomark.go`).

**A layer is something else drawn over the same map** (`topolayers.go`, `Lifecycle.ReadLayers`, `design/map-layers.md`),
switched on map by map (`netMap.Layers`), off until asked for, and nothing is asked of a device for one that is off. The
first is the VPN tunnels (`topovpn.go`, `topology.AddTunnels`, `vpn.Summary`). A tunnel is a `Link` with a `Tunnel` and
is no cable: whatever counts, sizes, colours or joins links leaves it out. `Link.Passable` says that something goes
through a link, which one that is down does not let; and `Link.Over` that cables already join its two ends, so it is no
second way: the weak points and what stops with a device read both. Which device is at the other end is the one with the
address, else the one whose networks are this one's the other way round, when there is one alone; never the first found.
A Cisco drops a tunnel from its tables when it falls, so what was listed is remembered (`Summary`, `Unlisted`). A path
goes through a tunnel by its interface or, for a crypto map, which no routing table shows, where the address would
leave for the Internet (`routes.Tunnels`).

**A layer has the same four parts**: `pkg/layers` reads a walk into what is kept of a device (`Said`, a pointer a layer,
`Nothing` when it has none of the tables), a file of `pkg/topology` joins what two ends say with the graph, `layerReaders`
says what is walked, and `mapLayerList` with `layerWords` and `layerRows` what the panel shows. The cabling is the second
(`pkg/layers/links.go`, `topology.AddCables`, `topocables.go`): what a cable is comes from whichever end says it, never
guessed. `p.lookOf` is the one place that says how a link is drawn, for the canvas and the SVG alike; the order in which
the layers colour it is there. What is wrong with a link is a `linkFault` whatever layer says it, listed by `harm`;
`topospot.go` lights the one thing of a layer that is asked for, a VLAN or a spanning tree, the rest standing back; and
`topobadge.go` writes over a device what the layers say it is. A link the spanning tree closes is dashed whatever colour
another layer gives it (`shut`). A routing session (`topology.AddSessions`, `toporouting.go`) is, like a tunnel, a
`Link` that is no cable, so what counts or sizes cables asks `Link.Wired`, never whether it is a tunnel; it is drawn on an
arc, and `p.lineOf` is the one place that says where a link runs, for what draws it and for what finds it under the
pointer. OSPF and EIGRP drop a neighbour they lost from their tables, so it is remembered a week as a Cisco's tunnels are
(`Routing.Remember`).

**The services are no links** (`pkg/layers/services.go`, `topology.AddServices`, `toposervices.go`): who asks what of whom is
a list beside the graph, a badge over each server, and lines for the one service or the one device chosen (`askedLines`).
What a device was configured with and what is seen by its sockets are kept apart (`Ask.Seen`), and the words follow: LDAP,
Kerberos and Zabbix are in no MIB. The time is never known by the port listened on, since every client listens on 123. The
tables of connections are bounded (`walkSome`, `snmp.ErrNextRoot`), and RADIUS, which is only counted, needs two readings to
say that a server stopped (`Services.Against`). A server outside the map is a node (`KindServer`, or `KindSelf` for this
computer), which `farEnd` keeps out of every count of devices.

**Everything that is plugged in is neither devices nor links** (`pkg/layers/plugged.go`, `topology.MachinesOf`,
`topoplugged.go`): a list beside the graph of what the switches have learnt and no device of the map is, each machine on the
one port with nothing known behind it, with the addresses the ARP caches have for it. A count over each switch, and the
machines themselves around the one chosen, over the map and at a least size (`machinesSeen`), or they would be nobody's to
read from far. What is learnt on a port that leads to another switch is dropped once the graph has said which those are
(`Machines.Onwards`), in a copy of what is kept, as `layersRead` does: it is most of what a large network says. Their names
are asked of the DNS in the background and kept in memory alone (`NameMachines`), and nothing is sent to them but when the
person asks (`TryMachines`). `leadOf` takes an aggregate for one port, by its members: LLDP names the neighbour on the cables
and the addresses are learnt on the aggregate.

## Backup and restore

*Settings → Backup* writes the configuration to one file and reads it back (`pkg/backup` for the format,
`internal/app/backup.go` for what goes in it, `utils/backupState.js` for the renderer's half). Configuration, never
history: the renderer's settings and the stores a person builds up, the alert destinations and routes, the
monitoring sessions without their samples, the simulated devices and models, the presets and map backgrounds, the
background-mode preferences, the trap listener's engine ID (devices sending acknowledged v3 notifications localised
their keys to it) and, if asked, the MIBs added to the directory.

**The secrets are never in the file in the clear.** On the machine they are sealed with a key the OS holds, and that
key does not leave it, so a backup carries them sealed under a passphrase instead: Argon2id at RFC 9106's second
parameter set, AES-256-GCM, the manifest as associated data so one backup's secrets cannot be spliced into another.
The parameters are read from the file and bounded, or a file could ask for sixteen gigabytes per guess. Without the
passphrase everything else restores. The renderer's credentials leave through `takeSecrets` and come back through
`giveSecrets`, both walking `fields()` — the list sealing walks — and are sealed under this machine's key before the
settings are written; if this machine's store cannot seal, the settings are written without them and the report says
so. Never the plaintext.

**A restore adds and replaces, and never deletes.** The settings are one document and are replaced; the rest is
matched by ID or file name. A monitoring session that exists is left alone, because replacing it would drop its
history. A simulated device keeps its engine ID and the higher of the two boot counts. Every file goes through the
importer it would face if dropped on the window — the preset gate, imagegate, the model reader, the MIB import —
so a backup is not a way around any of them. The secrets are opened BEFORE anything is written: a wrong passphrase
is said while there is nothing to undo, and the backup stays open for another try.

**Every restore is undoable.** Before writing, the configuration as it stands is backed up into `backups/` beside
`monitoring.db`, secrets included, sealed under a random passphrase kept in `pkg/secrets` (`BackupRef`): this machine
opens it without asking, and the last five are listed in the same section. The renderer then writes what came back
and RELOADS, so that no open dialog holding the old settings can save them over the restored ones; the report
crosses the reload in sessionStorage. A backup is read like any file somebody else wrote: entries counted, each read
through a limit, names a known folder and a plain file name, and anything else in the archive refused.

## Frontend layout (`frontend/src/`)

- `App.svelte` — top-level tabbed shell (Operations / Traps / History / Monitor / Dashboard / Network — `discovery` in the code — / Events / MIB, whose two views are the Library and the Editor: `MibTabPanel.svelte`), global keyboard shortcuts, resizable MIB panel, file-drop wiring.
- One `*Panel.svelte` per tab; smaller pieces grouped under `operations/`, `history/`, `monitor/`, `mib/`, `mibeditor/`, `network/`, `settings/`, `simulator/`. `DashboardPanel.svelte` is the eighth tab (Ctrl+8) and draws a bound preset — see **Dashboard presets**.
- `stores/` — Svelte writable stores are the state layer. What a person builds up — the settings, the MIB selection,
  favourites, saved queries, the views chosen — persists through `utils/persist.js` to Go (see **The interface's
  documents are Go's**); history and monitoring sessions are in SQLite.
- `utils/` — `crypto.js` (the credentials sealed in the settings, with the key held in Go; see **Credential custody**), `anonymize.js` (Anonymous Mode masking), `formatting.js`, `csv.js`, `nativeNotify.js`, `snmpParams.js` (mirrors Go request structs).
- `i18n/` — svelte-i18n with 5 locales (`en`, `fr`, `de`, `es`, `zh`); locale auto-detected, overridable in settings. `setupI18n()` must resolve before the app mounts (`main.js`).

### Frontend conventions worth knowing

- **Credential custody.** The renderer seals the sensitive settings fields (`community`, the v3 passphrases,
  per-target overrides and credential profiles — `fields()` in `crypto.js`) and stores them with the settings
  (`state/settings.state`, through `utils/persist.js`; localStorage before that), in the `enc:` + base64(12-byte IV
  ‖ GCM output) format. The KEY is not beside them: it lives in `pkg/secrets` (`SettingsKeyRef`) and the renderer
  never holds it. `internal/app/settings.go`
  seals and opens in batches, because a save covers one value per sensitive field, plus three per target override
  and one or two per credential profile.

  Be precise about what that buys, because it differs: DPAPI and the Keychain tie the key to the account, while
  the Linux file backend keeps it away from OTHER accounts and nothing more — its `sinks.key` sits in the
  configuration directory beside what it seals, the sessions' and destinations' credentials and, since the settings
  moved to `state/`, these (they were in the WebView's profile, which a copy of that directory did not carry). The
  banner in `SnmpSettings.svelte` names the backend rather than saying "encrypted". And the plaintext still lives
  in renderer memory while the app runs — every request builder reads it from the settings store. Moving that too
  means Go resolving credentials by profile, which is a much larger change and is NOT what this is.

  Two rules carry the safety. Sealing that fails must never fall back to writing the plaintext, and must never
  overwrite good ciphertext with a half-sealed object — `settingsStore.save` leaves the stored blob alone and the
  session keeps working from memory. Opening that fails blanks the IN-MEMORY value only: an `enc:…` string must
  never reach `buildSnmpRequest` and go on the wire as a community, and blanking the STORED copy — which the old
  code did on any error — turned one locked keychain into permanently lost credentials.

  The migration adopts the legacy JWK and removes localStorage's copy only after the store has been observed
  opening that user's own ciphertext. One store serves every WebView profile, and a profile is per executable
  NAME (SnmpLens.exe, a renamed copy, a development build), each with a legacy key of its own: a key that finds
  the store's taken is kept beside it (`SettingsPreviousKeysRef`), opening and never sealing. It used to be
  refused, which left it in localStorage for good and its credentials "refused" at every start. GCM authenticates, so a successful open IS proof the key is right; there is
  no window in which the credentials exist in neither place.

  `secrets.Open` mints a key ONLY when the protector has never held one. Answering any read failure with a new key
  — which it used to — writes over the real one, and every stored secret then fails to decrypt permanently. macOS
  distinguishes `security` exit 44 (no such item) from a locked keychain for the same reason. The store also opens
  independently of `storage.Init`: a corrupt `monitoring.db` must not take the credentials with it.
- **The palette is `style.css`'s, and a fill carries its own text colour** (`design/visual-identity.md`). The dark
  theme's accent and status colours are light, to read on its background, so white on them does not: a filled
  control is `--accent-fill` with `--text-on-accent`, and text on a success, error or warning fill is
  `--text-on-status`. `--accent-color` filling a background is an indicator — a bar, a dot — that carries no text.
  `tests/contrast.test.mjs` holds the rule over every component and every declared pair at 4.5:1 in both themes.
  Every OID, value and identifier is `--font-mono`. The native window draws the same values by the same names
  (`pkg/theme/themes/lagune.json`), and `theme_test.go` reads `style.css` and fails on one that differs: a palette
  changed in one window and not the other changes nothing in a build. That window's look is a theme one chooses, a file
  (`design/themes.md`, `.claude/rules/themes.md`).
- **Anonymous Mode** is purely frontend masking and is intentionally **non-persistent** (always off on restart) — see `settingsStore.js` forcing `anonymousMode = false` on load. Don't make it persist.
- **Linux runs WebKitGTK, and the captures and `editorcheck` run Chrome**, so what only WebKit does is seen by
  nobody until someone opens the built application. Three such facts, all measured in WebKitGTK 2.52. A `<tr>` with
  `position: relative` contains nothing: the problem table stretched each message's button over its row with an
  `::after` at `inset: 0`, the last row's covered the whole window, and every click — a tab, the Library, another
  file — jumped into the editor; the row is now the click target (`ProblemTable.svelte`, `rowClicked`). And a
  `<select>`, a checkbox or a scrollbar is drawn light unless the page says it is dark, whatever background a rule
  gives it: `style.css` declares `color-scheme` for each theme. And a `<button>`, an `<input>` or a `<select>` is
  drawn in GTK's interface font, not the page's: every button was in Ubuntu's font beside text in Nunito, which
  itself never rendered (its `src: local("")` resolved to the system font); `style.css` has the controls inherit.
- **An editor opened inside Settings handles Escape in the CAPTURE phase and stops it** (`<svelte:window
  on:keydown|capture>`, `NotifySettings`, `CredentialProfiles`). `SettingsModal` closes on an Escape reaching the
  window while BUBBLING, and two window listeners both run for one key: the sink editor's Escape closed the whole
  settings dialog with it, and every unsaved change in it. Captured on the window and stopped there, the event
  never reaches the bubbling phase. The screenshot director's `key:` step cannot show this — it dispatches AT the
  window, where stopping propagation does not stop other listeners on the same target.

## Credential profiles

A **credential profile** is a named set of SNMP identifiers a target is given instead of the default ones: a
community (v1 or v2c) or an SNMPv3 USM user — user, security level, both protocols and passphrases, context. It
carries its VERSION, because "this switch speaks v3 as ops-ro" is one statement, and keeping the version apart from
the user it goes with is how a v3 user ends up sent as a v2c community. The default identifiers are not a profile:
they stay the settings' own `community` and `v3` block, spoken in the version picked in the header, and every
target without a profile uses them.

The model is `utils/credentialProfiles.js`, pure and tested under node (`tests/profiles.test.mjs`). The SNMPv3
choices are `utils/snmpSecurity.js`, declared ONCE — the default identifiers offered six authentication protocols
while the per-target form offered four — and the test reads `getAuthProtocol`/`getPrivProtocol` in
`pkg/snmp/client.go` and requires every value offered to be one Go maps. Otherwise a profile saves cleanly and
fails on its first request.

**A target's identity comes from exactly one place**, resolved by `getEffectiveSettings` in this order: its profile
(`targetOverrides[address].profile`), its own overrides (community, version, v3), or the defaults. A profile
REPLACES the target's own credentials rather than being layered under them — `assignProfile` drops them — because
two answers to "what does this target authenticate with" is one too many. Transport (port, timeout, retries) stays
per target. A profile id that names nothing falls back to the defaults, never to nothing. A request carries only
the credential its version uses: a v3 target is not sent the default community beside its user, and a v2c target
is not sent the default v3 passphrases.

Go resolves it the same way for the native window (`internal/app/targets.go`, `targetIdentity`), held to the
renderer by one table of cases both tests read (`internal/app/testdata/effective.json`, `tests/effective.test.mjs`),
and opens what it resolved with the settings' key before anything is sent: a sealed `enc:` string never goes out as a
community. Its settings edit the identifiers through `internal/app/snmpsettings.go`: read opened, and refused whole when
they cannot be (blanks saved over them would be credentials lost), every profile normalised and held to `CheckProfile`,
everything sealed before anything is written, then the sessions and the trap listener made to follow, as
`followCredentials` and `syncTrapUsers` do for the webview — `normaliseProfile`, `validateProfile`, `trapUsers` and
`changedCredentialRefs` held to Go's by one more table (`internal/app/testdata/profiles.json`, `tests/profiles.test.mjs`).

`credentialRef` on the effective settings says which of the three it was — `'default'`, a profile id, or `''` for
a target's own overrides — and `buildMonitorConnection` sends it as `MonitorConnection.Profile`, stored in
`storage.SessionConn.Profile`. An id and never a credential, so it is safe in a copied `monitoring.db`.

**Sealing is the custody above, unchanged.** `fields()` covers each profile's community and passphrases KEYED BY
THE PROFILE'S ID — never its position or its name — so a profile renamed, reordered, added or deleted while the
store was locked gets its own ciphertext back and never a neighbour's. `normaliseProfile` drops the credential of
the other kind and every passphrase above the security level, so nothing is sealed that no request will send.

**A session follows its profile.** A session is a SNAPSHOT of its connection — Go polls windowless with the
credentials in `pkg/secrets` — so rotating a profile's passphrase used to leave every session built from it
failing authentication until somebody rebound it. `pollingStore.followCredentials` runs when the settings dialog is
saved. `changedCredentialRefs` compares identities field by field, because `MonitorUpdateConnection` restarts a
running session and a restart throws away the samples its deltas and rates are derived from: key order or a rename
must not count as a change. Each affected session gets the new identity with its own transport kept, and the
version travels too (`MonitorUpdateConnection(id, version, conn)`), since a profile carries one; the defaults carry
none, so a session on them keeps its own. Nothing is followed unless the store is open — with a locked keychain the
passphrases are blank in memory, and following would write nothing over working credentials. A deleted profile is
not a change: its sessions keep what they have, the way deleting a preset stops nothing.

**`startPolling` polls each target with its own identifiers**, one Go session per group (`groupTargets`) when they
differ, since a session holds one connection; the split is announced. It used the global settings for every target,
so a device with a profile — or merely a community of its own — was asked with the default one, and every reading
was an error that looked exactly like an unreachable device. The version picked in the Monitor form applies to the
targets on the defaults.

**The trap listener accepts every SNMPv3 user at once** — the default v3 block and every v3 profile, each unless
it was opted out — through gosnmp's `SnmpV3SecurityParametersTable` (`pkg/snmp/usm.go`). It used to take one user, so a device sending as any
other was dropped with nothing on screen. Three facts about gosnmp v1.47.0 decide the shape:

- `listenUDP` compares EVERY v3 packet's engine ID with the one `Params.SecurityParameters` carries, so the table
  never travels without them, holding the listener's engine ID (`TestATableNeverTravelsWithoutSecurityParameters`).
  Before v1.47.0 a table alone was a nil-pointer panic on gosnmp's own goroutine at the first v3 trap, which no
  recover of ours covers: the loop dereferenced the failed type assertion anyway.
- `Table.Add` localises keys and validates nothing, so `checkTrapUser` refuses what would be added and then
  authenticate nothing — an AuthNoPriv user with no protocol, or one with no passphrase — and names what gosnmp
  would report as "hashPassword: password is empty". That one is CHECKED rather than cited:
  `TestGosnmpsUserTableAcceptsAUserThatCanNeverAuthenticate` hands both users to gosnmp's own table and fails
  the day it starts refusing them itself. A refused user is reported by name, and the listener starts with the others:
  receiving nothing over one stale profile is worse than receiving from everyone else.
- The table can be ADDED to while the listener reads it and never removed from, so `UpdateTrapUsers` RESTARTS the
  listener on its port — and only when the accepted set changed, compared as a set of what receiving uses (`trapUser`
  drops the context and anything above the level). Updated in place, a deleted user would keep authenticating and a
  rotated passphrase would work in both forms. gosnmp can now REPLACE the whole table under a running listener
  (`SetTrapSecurityParametersTable`), and the restart stays anyway: the listener's own SecurityParameters and
  MsgFlags are built from the first accepted user, and a swap would leave them describing the old set. `trapLife`
  serialises start, stop and update, and a stop now WAITS for the listen goroutine to let go of the field; otherwise
  a start straight after it is refused as "already running".

**A v3 trap is checked at the level its user is configured with, never the level the message claims** — and
privacy is SnmpLens's to enforce, because gosnmp enforces only authentication. Up to v1.46.0, gosnmp took the level
from the message whenever a table was in use, so a trap naming a configured user with the authentication flag
cleared was delivered without any digest checked, and a malformed `msgAuthenticationParameters` naming one was a
slice-bounds panic on the receive goroutine — one unauthenticated datagram ended the process, poll clock and
alerting with it (GHSA-w96x-5v55-24xx, fixed in v1.47.0). The first is now part of
`TestTheTrapListenerAcceptsEveryUserItIsGiven`: an unauthenticated trap under alice's name must not be journalled.
v1.47.0's `checkAuthenticated` stops there, deliberately ("USM does not treat the configured protocols as a minimum
security level"): an AUTHENTICATED message WITHOUT privacy, under the name of a user configured authPriv, was
journalled, and an INFORM so sent acknowledged. So `handleTrap` refuses it first (`belowItsLevel` in `usm.go`,
`refuseBelowItsLevel`): the message's msgFlags must carry every bit of the level of an accepted user of that name
whose authentication protocol and passphrase are the ones of the entry gosnmp matched — which travel on the packet —
since a name configured at two levels with one key is tried in table order, and the lower level is the one the
operator wrote for it. A user configured with privacy is the operator saying its notifications cross the network
encrypted: one in clear is a device configured otherwise, and hearing it would hide exactly that. Refused, nothing is
journalled or shown and an INFORM goes unanswered (`withholdAcknowledgement`, the mechanism `declineToAcknowledge`
uses); it is said in the log once per source and user every ten minutes (`quietLog`), never journalled per datagram,
since a message once sent in clear is anybody's to replay. `TestAPrivacyUserIsNotHeardInClear` and
`TestAnInformInClearFromAPrivacyUserIsNotAcknowledged` drive it over the wire, and
`TestGosnmpHearsAPrivacyUserInClear` fails the day gosnmp refuses such a message itself.

The accepted users are remembered in `pkg/secrets` under `TrapUsersRef()` on every start and every update, because
the listener can be started at login with no window to hand them over: `internal/app/service.go` passed an empty `V3Params`
there, so a background listener dropped every v3 notification whatever the settings said. The renderer pushes the
set once the stored credentials are open (`settingsReady` — before that the store holds sealed strings) and again
whenever it changes.

**Who is heard is the operator's choice, and the Traps tab says so.** A v3 profile carries `acceptTraps` and the
default user `settings.traps.acceptDefaultUser`, ticked by default in the settings and switchable from a profile's
row. Both are absent-means-yes, so opting out is written on purpose, and neither is a credential change: excluding
a profile from traps restarts no session. A community profile has no such switch, because gosnmp does not check the
community of a v1 or v2c notification — there is nothing to accept or refuse, and the Traps tab says "any
community" rather than implying otherwise. That tab lists who is heard (`trapReception`), marks a user Go refused
with its reason, and opens Settings at the profiles through `settingsRequest`, the sibling of `tabRequest` that
carries a section and an anchor.

gosnmp re-localises the keys to the SENDER's engine ID on receipt, which is what lets one table entry serve every
device configured with that user. `pkg/snmp/usm_test.go` drives it end to end — a real sender with an engine of its
own, two users, an unknown one and a wrong passphrase in between — because a test of our table-building would pass
just as well if gosnmp tried only the first entry.

**A version of SNMP can be switched off** (`design/snmp-versions.md`, `pkg/snmp/versions.go`; #440): `snmpVersionsOff` in the settings, held where
a socket is opened and by the engine for itself. What is refused so was not asked, and is never said to be down.

## Why a MIB did not load

gomib reports what it finds as located diagnostics — a code, a severity, the module, the line and column — and
loads what it can: its parser recovers after a syntax error and goes on at the next definition, and a module whose
imports cannot be satisfied loads with what does resolve. gosmi did neither. `LoadModule` returned `Could not load
module at X` for a missing file, a PDF, a syntax error on line 412 and an unsatisfiable IMPORTS clause alike, and
printed the real error with `fmt.Println` on its way; SnmpLens captured stdout to recover it, and that is gone.

`LoadWithDiagnostics` says what became of each FILE (`loadFiles` in `pkg/mib/loader.go`), mapping gomib's
diagnostics from module to file. A file loaded when the world holds its module from that path and, if the file did
not parse, something of it (`world.holds`: a file that does not parse at all still comes out of gomib as a module
defining nothing). A file that loaded past a syntax error is a success with a warning per line (`syntaxWarnings`):
the definition the error was in is not in the tree, and its verdict is error rather than failed.

`Diagnose` reports a STAGE — read / content / parse / imports / build / semantic / loaded / duplicate — plus located
diagnostics, an excerpt with a caret, the imported modules that cannot be satisfied and the symbols each was
needed for, and a chain followed to its root when a dependency fails too. It recognises the files people actually
download by mistake (HTML page, PDF, zip, UTF-16) before the engine sees them. A loop of OIDs between two modules
is the headline when there is one (`oid-recursive`): gosmi recursed through such a pair until the stack ended,
holding its lock, so SnmpLens refused any file in an import cycle before loading it; gomib loads it and says where
the loop is.

A module can load AND be broken: an import nobody satisfies leaves the names it brings unresolved and the module
loaded. That is why `Diagnose` is offered on successes too, and why the missing import stays the headline rather
than the unresolved references it causes.

`Diagnose` changes nothing anyone else reads. A file the loaded MIBs hold is explained from them; one they do not
— switched off, or never loaded — is explained by a load of its own into a world nothing else sees, which says
whether it loads and is switched off or another file declaring its module is loaded instead. An explanation that
loaded modules as a side effect, as it did under gosmi, re-enabled MIBs the user had switched off, app-wide.

A load reads every import from the whole library, switched off or not, as gosmi did: a module imported by one that
is on is resolved by name and stays out of the tree. So a dependency is `absent` (no file declares it) or `failed`
(a file declares it and the engine read no module from it), with its cause; `notloaded` no longer arises.

`LoadWithDiagnostics` runs it automatically on failures, and on a module that loaded with something worth
explaining — it reads the file again, which is worth doing once something is wrong and not for two hundred working
vendor MIBs.

### Vendor MIBs as they are

Everything below is a mistake vendor MIBs make, or a shape their archives have, that SnmpLens used to fail on;
every case has a reproduction in `pkg/mib/vendorfiles_test.go` and `internal/app/mibimport_test.go`.

**gomib is given the library through a `Source` of SnmpLens's own** (`librarySource`, `pkg/mib/loader.go`). gomib
finds a module by the name it DECLARES, whatever its file is called; gosmi looked by FILE NAME (`FOO-MIB`, `.mib`,
`.my`, `.mi2`, `.txt`), so a file named after a product was invisible to every module importing it until SnmpLens
listed an alias for it. What stays SnmpLens's is everything about the files: which of several files declaring one
module IS the module (`Preferred`, among the files being loaded: switching one off is how the choice is overridden,
and `LoadWithDiagnostics` reports the others as stage `duplicate`, naming the one loaded and why — gomib alone keeps
the first it meets, without a word, as gosmi let the second replace the first); the text, decoded (`DecodeSource`)
and read leniently (`repairSource`), the repairs reported where they were made; and what is shown at all, the MIB
folder first, then each added folder. A file that cannot be read is `fs.ErrNotExist` to gomib, which ends the whole
load on any other error from a source. Every load goes through `gomibLoad`, which recovers a panic as a failed
load.

**gosmi is gone.** SnmpLens carried a copy of v0.4.4 in `third_party/`, behind a `replace`, since its upstream had had
no commit since 2022 and fixes could not wait for a release; the editor was the last part to parse with it. The three
fixes that copy carried were all to its loader, each found on real MIBs, and gomib reads all three cases right; their
tests hold gomib to them:
- an OID spelt arc by arc (`{ iso std(0) 62439 100 }`, or through `org(3) dod(6)`) carried on from a node gosmi had
  just dropped whenever one was already at that arc, so two modules under one prefix lost the second one's objects,
  loaded "successfully" (issue #200; `TestALongOidCrossingANodeInTheTreeStaysInIt`);
- an enumeration restricted by a value (`SYNTAX InetAddressType(1)`) was a panic that failed the whole load
  (`TestAnEnumerationRestrictedByAValueLoads`);
- the first type gosmi could not place — a textual convention of another one, which vendor MIBs are full of — ended
  the reading of every type after it, the tables' SEQUENCEs included, so their columns were scalars
  (`TestTypesAfterOneGosmiCannotPlaceAreStillRead`).

**gomib is pinned and watched** (PR #205): a pseudo-version in `go.mod`, moved only by a pull request that passes CI,
and `gomib-canary.yml`, which loads netdisco-mibs weekly with the version required and with gomib's latest commit
and fails on a panic or on fewer modules loaded. Its third job (`tools/gomibwatch.mjs`) says when gomib has MOVED, in one
issue: opened when gomib's main is ahead of the pin, commented on when new commits, a release at the module's path or a
different verdict from the canary appear, closed once `go.mod` catches up. Dependabot follows tags, and nothing is tagged
at `github.com/gosnmp/gomib` yet, so a gomib that moved and still loaded the corpus said nothing at all.

**What the engine tells the rest of SnmpLens is pinned** in `pkg/mib/testdata/reference.jsonl`
(`TestTheMibEngineMatchesItsReference`): every node of the bundled MIBs, `constructs_test.go`'s module of what they
leave out (BITS, Opaque, AGENT-CAPABILITIES, OID- and enum-keyed tables) and an SMIv1 module, each with its kind,
syntax, access, status, units, enumerations, description (hashed, CRs left out) and the name its instances are shown
under; every table as `Service.Table` describes it; every file's load. Whoever changes the engine reads the
differences and decides on each, then rewrites it with `-update-reference`. `frontend/tests/mibcontract.test.mjs`
holds the renderer to the same file, because the renderer decides from two engine strings what it offers
(`utils/mibNode.js`): the kind — GET on a Scalar or a Column, a walk on a Table, a Row, a Node or a Group, nothing on a
Notification — and the access — SET when it reads as writable. Its truth is the MIB sources' own MAX-ACCESS, so an
engine reporting a read-create column as "read-create", which has no "write" in it, fails there instead of quietly
turning SET off; every kind a component compares `mibType` against must be one the engine emits.

**What gomib reads is the lenient reading** (`pkg/mib/repair.go`), and so is what the editor and `Diagnose`
parse (`prepare`), so the three never disagree about a file. Three repairs, each reported as a warning where it
was made and never written to the file unless the editor's "fix" is pressed (`Repair`): an IMPORTS module named by
a spelling that is not its name (`FROM RFC-1213` — it loaded, and every DisplayString from it had no type); `\"`
inside a string, which SMI has no escape for, so it ended the DESCRIPTION; a LAST-UPDATED or REVISION of the wrong
length (`"20190415Z"`, the day without the time). A valid file is never touched: a date is repaired only when it is
not one, and `\"` only in a file that does not parse without the change, since it is legal at the end of a string that
ends with a backslash.

**A file that is not UTF-8 is read as Windows-1252** (`DecodeSource`), by the loader before gomib sees it as by the
editor. gosmi accepted any byte inside a string, so such a vendor MIB loaded; it was the editor that refused it and
the import gate that turned it away when the first accented letter came within 4 KiB. `describeNonMib` now refuses
control characters, not encodings.

**Some SMIv1 imports resolve without the module they name** (`implicit.go`). gomib carries the SMIv1 modules itself
— RFC1155-SMI, RFC1065-SMI, RFC-1212, RFC-1215 — and loads them with every load, from no file; the dependency graph
says "built in" for them (`GraphNode.BuiltIn`), where gosmi's showed them missing while resolving their imports
anyway. RFC1213-MIB it does not carry, and up to v1.12.0 SnmpLens did not ship it: a vendor MIB importing `DisplayString` or
`ifIndex FROM RFC1213-MIB` has always had SNMPv2-TC's and IF-MIB's, because gosmi rewrote the import. So when no
file declares RFC1213-MIB, the library serves a module of SnmpLens's own under that name (`successorModule`, path
`snmplens:RFC1213-MIB`) that defines nothing and IMPORTS each of those names from its successor, and gomib resolves
an import of it through that import. Only those names: `ifInOctets FROM RFC1213-MIB` still needs the real module,
and a file declaring it replaces the forwarding. One name gosmi rewrote to a module that does not define it —
`ipRouteDest` went to IP-MIB, which has no route table — is one of those: the editor used to call it lost "whichever
MIBs are loaded" and kept it out of the missing module's error, which sent a person away from the one file that
resolves it, and said so even with that file loaded. The forwarding module is in no catalogue and no graph.

**RFC1213-MIB is among the standard MIBs** (`mibs/RFC1213-MIB`, netdisco's `rfc/` copy — net-snmp's, which takes
`ifType` from IANAifType-MIB — as every other bundled file is, held to the index's checksum when it was taken). The
forwarding resolves the thirty names gosmi rewrote, and 3 361 modules of the index import from RFC1213-MIB: the route
table, the `at` and `egp` groups and every counter of MIB-II, which only the file defines. So it is extracted with the
others and loaded unless switched off, and the forwarding is served only to a library without it — a source the index
reads, the tests of the forwarding (`TestGomibResolvesExactlyTheImportsSnmpLensForwards` takes it out of its copy).
Loaded beside IF-MIB, IP-MIB, TCP-MIB, UDP-MIB and SNMPv2-MIB it changes none of their nodes: the reference gained
the `at` and `egp` groups and `ipRouteTable` and lost nothing, `ifType` keeps IANAifType's values, and `FixImports`
still offers `ifIndex FROM IF-MIB`.

**What this package assumes of an engine is asserted against it.** `gomibcontract_test.go` holds the forwarding to
gomib: every forwarded name resolves through it; names forwarded nowhere, `ipRouteDest` among them, do not; the nodes do not
resolve without it (`mib-2` and `transmission` do, as roots gomib knows globally — the day the rest do too, it can
go); a real RFC1213-MIB replaces it; and gomib loads its base modules with no file at all, which `newWorld` relies
on. `syntaxcontract_test.go` holds what the editor assumes of gomib's `syntax` package: that `syntax.Parse` says
nothing of what its lexer cannot read, which the lexer drops with the rest of its line; that its parser takes any
string for a date; and that it goes on after an error. An upgrade that changes a rule changes nothing in a diff; the
test fails instead, which is the moment to re-read the engine and move the copy.

**A load reports what resolved to nothing** (`gomibModuleQuality`): objects with no type, and definitions whose parent
nothing defines, which gomib leaves out of the tree and names in an `oid-orphan` diagnostic — gosmi kept them with an
empty OID where nothing looked, so the load was green and the object gone. A module half of whose objects had no
type was green. `MibLoadResult.Warnings` carries those and the repairs;
`TestEveryBundledMibLoadsWithoutWarnings` keeps the bundled set clean, or nobody would read them.

**The editor reads gomib's tree in one place** (`pkg/mib/smi.go`). gomib's `syntax` package parses into a lossless
concrete syntax tree whose tokens are byte spans and nothing else; `readModule` turns the first module of a file into
what the outline, `Analyse`, `CheckImports` and the revision dates read — names as text, positions as a line and a
column in characters, the definitions in the order the file gives them — and nothing else in the package knows the
shape of gomib's tree. A file holding a second module after the first's END is read up to that END, since the
second's imports are its own.

**A syntax error is reported where it is** (`pkg/mib/syntax.go`). gomib's parser goes on past an error, at the next
definition — so the outline lists what comes after one too — and says where it stopped and which token it wanted,
by its kind (`expected COLON_COLON_EQUAL`), which `grammarMessage` spells as a file writes it. Its lexer drops a
character it has no token for with the rest of the line, and `syntax.Parse` runs it with its diagnostics switched
off, so `lexProblem` finds what it could not read in the token stream: a gap no token covers that is not
whitespace, a quoted string that runs to the end of the file. The dates are SnmpLens's to check, the parser taking
any string for one. Whichever problem comes first is reported, and a word straight after a string is reported AT
THE QUOTE that ended it. The parser before gomib's, participle's under gosmi, lexed the whole file before the grammar
saw a token, so a stray quote — which shifts every string after it — was reported as "no match found for –" at the
first typographic dash several lines below, and the outline was empty.

**Three things are not given to gomib at all** (`pkg/mib/bounds.go`), however well they are written. Its parser goes one
call deeper for each type inside a type and nothing in it says how far: 800 KB of `[][]…` is a stack that overflows,
which ends the process, no `recover` being asked. In the MIB folder such a file ended SnmpLens at every start; shared by a
team, every window of it. So more than 500 brackets open at once, more than 10 tags on a type, or more than the 128
numbers an OID may have (RFC 2578; only slow, by the square) refuse the file, by its own tokens, wherever a text reaches the
engine: the loader, the editor, the index. The place of each repair is counted on from the one before, since a file may
be one line.

**An empty file list means empty**, in the service. It used to mean "everything in the directory", which
re-enabled every MIB the user had switched off; the policy lives in `App.LoadMibsWithDiagnostics`, which
enumerates explicitly. This only surfaced when the `.mib`/`.txt` filter was removed — the bundled MIBs are
extension-less, so the fallback quietly loaded nothing.

In tests, a load replaces the world whole, so nothing needs resetting between two; the world is the package's,
so tests that load run serially.

## Conceptual tables

A walk is a flat list; a table is that list pivoted by column and split by INDEX. The pivot is
`frontend/src/operations/tableRows.js` (pure, unit-tested); the split is `pkg/mib/table.go`, and it has to be in
Go because the rules are RFC 2578 7.7 and they live in the MIB: how many sub-identifiers an index object consumes
depends on its SYNTAX, on whether its size is fixed, and on whether the row says IMPLIED. Before this the
instance was kept as the raw sub-OID, so `tcpConnTable` — INDEX of four objects — rendered one opaque
`10.0.0.5.161.192.168.1.9.50000` per row, a name-keyed table showed decimal bytes, and every table sorted 10
before 9.

`EncodeIndex` is the same rules read backwards, and deliberately not an engine's own: gosmi's `Type.IndexValue`
always wrote a length prefix for an OCTET STRING unless IMPLIED, and a fixed-SIZE index carries no length at all — an
`IpAddress` index encoded its way was five sub-identifiers and addressed a row that does not exist — and gomib's
`DecodeSuffix` converts a length read off the wire to `int` unchecked and stops in silence. The engine says what each
index object is (`indexObject`); the rules are SnmpLens's. An InetAddress is what the InetAddressType before it in
the INDEX says (RFC 4001 4.1, `inetindex.go`), one type often serving several addresses, and a pair that disagrees is
an error both ways: `ipv4` and `192.168.1.1` typed for ipAddressTable used to name the row of eleven letters. What is
shown of every part is taken back, and a round trip over every table of the bundled MIBs holds the two halves together.

Row creation writes every column **and** RowStatus in ONE `SnmpSetMultiple`: RFC 3416 makes a SET atomic across
its varbinds, so one-at-a-time asks the agent to accept a row that is incomplete at every step and leaves half of
one behind when it refuses. Index columns are never written — their value is carried by the instance. A table is
editable only if it has a `RowStatus` column, because RFC 2579 gives no other way to create or destroy a row.

**A table can be drawn transposed** (`stores/tableView.js`, remembered): one row per column, one column per entry,
for a table with many columns and few entries. It changes the drawing and nothing it means. The table CSV and "Copy
for Word" write one grid (`tableGrid`, turned by `transposeGrid`, in `tableRows.js`) the way round the screen shows
it; the cell menu's "row" is still the table's CONCEPTUAL row, because "delete row" sends destroy(6) for an entry
whichever way round it is drawn, and a menu that followed the drawing would offer to delete a column.

An OID lookup answers with the closest node it knows (gomib's `LongestPrefixByOID`, as gosmi's `GetNodeByOID` did),
so an unknown OID resolves to an ancestor. `pkg/mib` checks the kind rather than trusting the lookup.

## MIB editor

The MIB tab's Editor view (`MibEditorPanel.svelte`, `pkg/mib/editor.go`, `internal/app/mibeditor.go`) edits the MIBs in the
persistent directory, or opens one from anywhere and saves it in. Validation is two-tier because the two tiers
see different things: gomib's `syntax` package gives **line:column** syntax errors and is pure, so it runs while
you type; the load sees what resolves, and says it
located (see **Why a MIB did not load**).

Editing is safe to attempt: a load builds a new world beside the one in use and replaces it whole, so a file that
fails takes nothing else with it. What is NOT safe is succeeding at saving a broken standard MIB, since nearly every
other MIB imports from `SNMPv2-SMI`/`SNMPv2-TC` — hence the bundled marker, the automatic backup, `MibEditorRestoreBundled`,
and the post-reload health probe.

Two rules that look like tidiness and are not: **backups go to a sibling `mib-backups/` directory**, because
`ListMibFiles` filters only dotfiles and `os.ReadDir` is alphabetical, so `IF-MIB.123.bak` beside `IF-MIB` would
load first as the same module and win; and **every path goes through `resolveMibPath`**, because these methods
write and `monitoring.db`, `service.json` and the secret store all sit one directory above `mibs/`.

A MIB that is not UTF-8 opens as Windows-1252 (`Source.Encoding`), with a banner saying so before anything is
saved, and saving writes UTF-8. It used to be refused outright — the right answer to encoding/json turning every
invalid byte into U+FFFD on its way over the bridge, and the wrong one for vendor MIBs, which load. Windows-1252 is a
guess, wrong for a file written in Shift_JIS or GBK, so the status bar offers the encodings of `pkg/mib/encodings.go`
(`MibEditorReadAs`; a file from outside the directory is read again from the bytes kept when it was opened,
`MibEditorReopenExternalAs`, never from a path the renderer names). UTF-8 is refused for bytes that are not UTF-8,
since decoding them anyway turns each into U+FFFD and saving writes that over the original. The conflict check
compares the BYTES (`Source.Sha256` is `ChecksumBytes`): compared as decoded text it depended on the encoding, and a
file read in another one was "changed on disk" the moment it was opened.

The editor's buffer lives in `stores/mibEditorStore.js`, **not** in the panel component: the tab shell mounts
panels with `{#if activeTab === …}`, which destroys the component on every switch, and component state took the
user's edits with it. The buffer is also mirrored to a draft file under `mib-drafts/` (a sibling of `mibs/`, for
the same reason backups are) so it survives closing the window.

`pkg/mib/analyse.go` is the semantic pass, and it exists because of a measurement: a MIB declaring
`SYNTAX Integerr32` **and** assigning the same OID twice loaded under gosmi with `err=nil` and `IsLoaded=true`, then
resolved both objects to a nil type and an **empty OID**, with nothing anywhere saying a word: gosmi looked the type
up, got nothing, broke, and added the object regardless. So `Analyse` checks what the parse (syntax only) does
not, while typing and before any load: unknown types, duplicate OIDs, unresolved parents,
missing modules in `FROM`, undefined `INDEX`, readable conceptual rows. The bar is zero errors on the 15 bundled
MIBs, and that is a test.

Row creation sends the **wire type** `pkg/mib` works out from the column's BASE type, not the SMI or textual-
convention name: the name went into a substring matcher that mapped Gauge32, TimeTicks and Counter32 onto
INTEGER, and a SET being atomic, one wrong tag refuses the whole row; gosmi's base types sent a ranged INTEGER as
Gauge32 or Counter64 and a TimeStamp as Gauge32, which gomib's do not. IMPLIED is read from the row the INDEX
actually came from when a row AUGMENTS another (gomib's `EffectiveIndexes`; gosmi's `Table.Implied` did not follow
AUGMENTS) — otherwise an augmenting row's IMPLIED last index is encoded with a length prefix and addresses a row
that does not exist. An OCTET STRING index accepts the colon-separated hex `renderOctets` displays, or a MAC-keyed table
could be read and never written.

`AnalyseAll` is the entry point the bridge uses, and it exists for one reason: calling `Validate`, `CheckImports`
and `Analyse` in turn parsed the file three times on every pause in typing. Measured on IP-MIB (185 KB) when the
editor moved from gosmi's parser to gomib's `syntax` package, the two builds alternated on one machine and the best
of six kept: `AnalyseAll` from 79 ms and 11.3 MB to 18 ms and 4.0 MB, the three calls in turn from 223 ms to 39 ms.
There are benchmarks in `bench_test.go`; run them before adding a check that parses.

**The editing surface is CodeMirror 6** (`mibeditor/CodeEditor.svelte`). It replaced a transparent textarea laid
over a coloured copy of the text and kept aligned to the pixel by arithmetic, and every bug that surface had was
the alignment failing: underlines 8 px up and left, gone after a screen of scrolling, drifting by a character width
measured before any file was open, a line too low after a CR. The text CodeMirror draws is the text being edited,
and it places what decorates it. Colouring is `mibeditor/tokenize.js`'s tokeniser, written as a stream parser
(`smiStream`) and given to CodeMirror by `smiLanguage.js`; `highlight()` runs the very same tokeniser to markup for
`tests/tokenize.test.mjs`, so the colours tested are the ones shown. Go's diagnostics reach `@codemirror/lint`
through `cmDiagnostics.js` (the underline is the symbol the diagnostic names, else the word at its column; advice
gets none), with the panel's quick fix and mute as the tooltip's actions. Undo, search (localised through
`EditorState.phrases`), completion from the loaded tree (never inside a string or a comment, read off the syntax
tree) and the symbol hover card are CodeMirror's. The store stays the source: every edit goes to it, a text it
changes otherwise is brought in without entering the history, and opening another file starts a fresh state, so
an undo never walks back into the previous one. A contenteditable is not an INPUT or a TEXTAREA: `MibPanel`'s
keyboard navigation skips it too, or arrows and Enter typed in the editor walked the MIB tree.

An analysis result is applied only if the buffer it describes is still the buffer on screen. Analyses overlap
while the user types, nothing orders their answers, and diagnostics carry line numbers: showing the ones computed
two keystrokes ago points at lines that have moved.

**Every MIB has ONE verdict, decided in Go** (`pkg/mib/verdict.go`): failed, error, warning or ok, from what the
last load did with the file and what the analysis finds in it. The editor's file list, the MIB Library and the
import report all read it from `MibFileStatuses` (`internal/app/mibstatus.go`, through `stores/mibStatusStore.js`).
It used to be joined in the renderer from two answers, by each screen for itself, and the editor's list marked a
file in error while the settings counted it loaded — both true, about different things, with nothing saying so.
The load speaks for the file as it is ON DISK: while the buffer is that text, a module the engine read nothing of
is failed whatever the analysis thinks, and one it loaded past a syntax error is in error rather than failed; once it differs, the analysis alone judges it, except a refusal because another file
holds the module (`judgeBuffer`). A file opens with its complete analysis — diagnostics, outline and verdict — from
`MibEditorRead`; it used to open with the syntax check alone, so its mark turned from warning to error when the full
analysis answered a moment later.

**Two findings are fixed by the editor, and advice can be muted.** An unused import and a table or row whose
MAX-ACCESS is not `not-accessible` have one mechanical answer, which `pkg/mib/quickfix.go` writes as TEXT — the word
that changes and nothing else, comments kept, an emptied `FROM M` and an emptied `IMPORTS` taken out since neither
parses — into the buffer as one undoable edit. Muting (`pkg/mib/mute.go`) takes a rule's findings out of the table,
the underlines and every verdict: advice only, never an error, nor a finding that something resolves to nothing. The
choice is the viewer's (`stores/mutedRules.js`, a document of Go's) and Go must have it before the first verdict is judged,
so the verdicts and the editor wait for `mutedRules.ready()`. `tests/problems.test.mjs` reads both lists from the Go.

**The file list has a context menu** (right-click, the menu key or Shift+F10; F2 renames, Delete deletes; Ctrl and
Shift select several). What it offers for a selection is decided by `mibeditor/fileMenu.js`, pure and tested; the
actions and their dialogs are `mibeditor/FileActions.svelte`, and the writing is `internal/app/mibfiles.go`. Three
rules there are not tidiness. **Nothing is deleted outright**: a deleted MIB is moved to `mib-backups/` as
`<name>.<ns>.deleted`, beside the `.bak` every save leaves, and "Restore a deleted file…" brings it back; a copy is
asked for by its own ID, matched against that pattern, so the bridge never reads a file because the renderer named it.
**A typed name is a name, not a path** (`newFileName`): `resolveMibPath` keeps the last element of whatever it is
given, which is right for a name from the list and turned `../monitoring.db` into `mibs/monitoring.db`. **A standard
MIB keeps its name and its file**: one renamed or deleted is extracted again at the next start. Restoring a copy of a
file, and "open and fix", write into the BUFFER as one undoable edit and save nothing. "Show in the MIB tree" goes
through `stores/treeRequest.js`, a stamped request the tree and the shell both read; the module's place is its
MODULE-IDENTITY or, failing that, the definition most of the others descend from (`Service.ModuleRoot`) — the
shallowest one is SNMPv2-SMI's `zeroDotZero`. `ContextMenu.svelte`, shared with the MIB tree, now takes the focus,
moves with the arrow keys and stays inside the window.

**The panel is the editing surface; the rest are components.** `MibEditorPanel.svelte` keeps the buffer's surface
(`CodeEditor`) and what drives it; the file list (`mibeditor/FileList`),
the outline (`Outline`), the problem table (`ProblemTable`) and the file actions (`FileActions`) take what they show
as props and ask through events. Nothing they do touches the buffer except through the panel, whose undo history it
is — which is also what makes the surface replaceable on its own.

**CodeMirror was weighed before it was adopted.** Measured (codemirror 6.0.2, view 6.43, state 6.7, with lint and a
stream language): +323 KB minified / +105 KB gzip with `minimalSetup`, +389 / +126 with `basicSetup`, against
about 2.99 MB / 701 KB gzip of JavaScript for the whole renderer — +13% / +18%, for an application that ships
offline. It took over what was hand-made and had broken (layering, windowing, underline placement, undo, search,
completion, hover, IME and wide characters), and the surface's own modules went with it: `render.js`,
`metrics.js`, `history.js`, `search.js` and their tests.

`CheckImports`/`FixImports` answer the question people actually have in front of a vendor MIB: which symbol is
used without being imported, and which module it comes from. Only names the loaded tree knows are reported, which
keeps false positives near zero, and the fix edits the IMPORTS clause as TEXT — a MIB carries comments and
alignment no AST printer would preserve.

`AnalyseAll` also returns an **outline** — what the buffer defines, in the order the file defines it, with a
position, a kind, a syntax as the file writes it (`OCTET STRING`), an access and a status each
(`pkg/mib/outline.go`). It comes off the parse that already happens, so it costs nothing and, in particular, reads
none of the loaded MIBs; an outline built from the LOADED tree would describe the file as it was when it was last
loaded, which for the file being edited is the one description that is wrong. A file with a syntax error still has an
outline of everything but the definition the error is in, which is when it is most useful.

The **symbol catalogue is cached** (`Symbols()`), and that is a measurement rather than a precaution. Building it
over a corpus the size a vendor folder really is — 135 modules, 24 227 symbols, built by copying the bundled MIBs
under new module names — cost 113 ms, superlinear in the symbol count. The editor asks for it through `AnalyseAll`
350 ms after every pause in typing: that round cost 122 ms, of which 1.35 ms was the analysis. Cached, 1.35 ms. It
is cached PER WORLD (`world.catalogue`): a load is a new world with a catalogue of its own, so it never describes
the MIBs from before a load — a stale catalogue reports an import as MISSING that has just been satisfied, which
reads as a broken file — and there is nothing to invalidate.

**Readers take no lock** (`pkg/mib/world.go`). A gomib load is an immutable `*Mib`: a load builds a new world beside
the one in use and swaps it in with one atomic store, and a reader takes the world once and reads it — the old MIBs
or the new ones, never a world being built. Loads are serialised (`loadMu`), so the world stored last is the one
asked for last. A batch is read from one world (`ResolveOids`, `NameOIDs`), so a load landing half way does not
split it.

gosmi was global state that even its getters wrote (`GetSmiNode` memoised `x.Oid`), so `pkg/mib` held an exclusive
mutex around it: a load stopped every OID translation in every tab, and `Rebuild` had to hold it from its teardown
through the health probe. Released after the core modules, it let readers into a world holding only `SNMPv2-SMI`
and `SNMPv2-TC` — measured, 12 reads of sysDescr came back with a DIFFERENT NAME — and let two rebuilds interleave,
each destroying what the other had loaded, so the probe reported a failure that was not real and
`internal/app/mibeditor.go` routed it to every sink as a "major" event. The health probe stays: after `Rebuild`, a few
OIDs of the core modules must resolve, by name and to the OID they have. CI runs `-race`.

## The trap path

A trap arrives on gosnmp's UDP receive loop, and that loop is **strictly serial**: one goroutine,
`ReadFromUDP` then handler then the next read, with no goroutine per datagram (verified in gosnmp
v1.47.0 `trap.go`). Every millisecond the handler spends is a millisecond not reading the socket, and what
does not fit the socket buffer is dropped by the KERNEL before Go sees it — no error, no journal entry,
nothing to count. Three things follow, and each is load-bearing.

**The socket read buffer is raised to 8 MiB** (`pkg/snmp/trapbuf.go`). Measured with a burst of 2000
datagrams: 417 journalled with the system default, 2000 with 8 MiB. It is the single largest thing
deciding whether a storm is recorded and it dwarfs anything the handler's speed buys. gosnmp keeps its
socket in an unexported field and offers no accessor — `WithBufferSize` is the per-read message size,
which is different — so this reaches into the struct. That is acceptable only because it is FAIL-SOFT
(anything unexpected leaves the default) and PINNED BY A TEST, so a gosnmp upgrade that renames the field
fails CI rather than quietly halving the next storm. The durable fix is a `WithReadBuffer` upstream. And 8 MiB is
asked, not given: Linux caps an unprivileged request at `net.core.rmem_max` without an error (212 992 bytes on older
kernels, 4 MiB on recent ones), so the size is read back (`SO_RCVBUF`, halved on Linux, which reports its bookkeeping
too) and a capped one is logged once per process with the `sysctl` that raises it (`cappedBufferNotice`).

**The insert stays synchronous, the ROUTING does not.** gosnmp sends an INFORM's acknowledgement after the
handler returns, so acknowledging a confirmed notification before it is durably journalled would be a lie.
Routing was measured at 1.30 ms per event against 0.97 ms for the insert — essentially all of it a second
write transaction — and now goes to `eventRouter` (`internal/engine/router.go`). Batching is not an optimisation on
top: unbatched the router costs the same 1.0 ms per event and cannot keep up with a producer it just made
twice as fast. At 50 events per transaction it costs 0.13 ms. The rules and the destinations are read once for a batch
(`routing` in `journal.go`): read for each event, they were two thirds of what routing it took. What is changed while
a batch is routed is the next one's.

**`TrimEvents` runs on the caller's goroutine too**, every 256 inserts, and at the retention caps it was
freezing the trap loop for 130-330 ms. Moving it to a background goroutine does NOT help and was measured
making things worse — SQLite serialises writers, so `InsertEvent` blocks on the write lock instead (mean
2.5 → 8.5 ms, worst 62 → 335 ms). The cost had to come out of the QUERY: a `seq` cutoff and an indexed
range delete instead of `NOT IN`, payloads deleted while their events still name them, `NOT EXISTS`
against the unique id, and a partial index for the payload cap. 172.9 ms → 20.5 ms.

Measured end to end afterwards, as LOSS at an offered rate — never as one over a mean, since offering at
1/mean is a utilisation of 1.0 by definition: 100% journalled at 2000/s sustained, first loss at 5000/s.
Note the shape the buffer produced: rate alone decides nothing, because a burst that fits is absorbed
whatever rate it arrives at. What costs datagrams is sustained overload for longer than the buffer covers.

**An SNMPv1 trap is read as RFC 3584 3.1 translates it** (`pkg/snmp/trapv1.go`): sysUpTime.0 from the time-stamp,
snmpTrapOID.0 — snmpTraps.(generic+1) for a generic trap, the enterprise then `.0.` then the specific-trap for an
enterpriseSpecific one — the trap's own varbinds, then snmpTrapAddress.0 and snmpTrapEnterprise.0. It used to carry
the ENTERPRISE as its trap OID, so a v1 linkDown was journalled under the device's sysObjectID: a route on linkDown,
the dedup key and `{{trapOid}}` saw something else, and a v1 and a v2c linkDown from one device were two
notifications. The third object the RFC appends, snmpTrapCommunity.0, is left out — it is the sender's community —
and one a proxy forwarded is blanked in any version. The header itself stays visible: in the event's params
(`{{params.genericTrap}}`) and as `v1` on what the Traps tab is sent.

### The routing watermark

`notify_watermark` records how far routing has got through `events.seq`; anything above it is replayed at
startup. Replay is harmless because the outbox is `ON CONFLICT DO NOTHING` against `UNIQUE(event_id, sink_id)`.
Five rules, each of which is a lost alert if broken:

- **The deliveries and the watermark are ONE transaction** (`EnqueueRouted`). A watermark committing
  without them names events that are then never replayed and never delivered.
- **It is NOT `max(seq)` of the flushed batch.** `seq` is allocated by the insert and the event reaches the
  queue later — measured 2.4 ms, p95 7.5 ms — so two events can be handed over in the opposite order to
  their seqs, and taking the max strands a lower one still in flight. It is the lowest seq still owed,
  minus one, and it never retreats.
- **It is seeded in the SCHEMA, at `MAX(seq)`**, never lazily and never at 0. Created lazily, a crash
  before the first flush leaves the row absent and the "absent means MAX(seq)" rule then skips exactly the
  events it was meant to protect. Seeding at `MAX(seq)` also stops an upgrade re-delivering history.
- **One transaction is bounded** (`routeBatchSize`), not "everything queued": SQLite serialises writers, so
  its size is how long the trap listener's insert is blocked. 10 000 rows measured 392 ms; a replay of the
  full retention caps would be ~14 s, past the busy timeout, losing a trap while its INFORM is acked.
- **A failure is not silence.** `routedGroupsFor` returns an ERROR when the configuration cannot be read,
  because returning nil made that indistinguishable from "no rule matched" and the watermark then moved
  past the event. An event that fails to route is left in flight; replay STOPS at one rather than skipping
  it. For the same reason `flushBatch` now puts unwritten data points BACK — it is the batching precedent
  in this repository and it dropped its buffer before the write, losing a batch per `SQLITE_BUSY`.

**Writers wait in turn** (`pkg/database/turn.go`). SQLite has one writer, and whoever else wants to write tries again now
and then for `busy_timeout`, five seconds, with nobody next. With three of them writing 200 KB at a time, 3 writes in 244
failed after their five seconds where each takes a few milliseconds; two traps were lost so in forty minutes of a server
with ten windows, on a disk busy with something else. Each held one of the pool's four connections meanwhile, so readers
waited as well. A write now waits for a mutex, which is handed over in the order it was asked for, before it takes a
connection: over the same fifteen seconds 1 891 writes and none failed, and an event is inserted within 186 ms where it
took a second. **Whoever has the turn does not ask for it again**: what writes in a transaction calls nothing that writes
outside of it before the end.

**What waiting is left is reported.** `pkg/storage` uses the context-free `db.Query`/`db.Exec`/`db.Begin` throughout, so a
caller that cannot get one of the four connections simply blocks, and `busy_timeout` does not cover it, since that governs
SQLite's lock and not Go's pool. Measured with all four held: `InsertEvent` blocked 748 ms and returned `err=nil`, with
nothing in any log. The fix is NOT a bigger pool: measured under three writers and two readers, four connections gave
`InsertEvent` a 5.53 ms average with 5541 waits totalling 650 ms, and sixteen gave zero waits and a 6.19 ms average, the
real serialiser being SQLite's single writer. Nor a deadline on the trap insert, which would lose the event and leave an
INFORM unacknowledged. So the router samples `PoolWaits`, the pool's waits and the turn's, every 30 s and records one system
event when a window spends more than three seconds waiting — edge-triggered, so a busy hour produces one event rather than
one hundred and twenty.

Quiet hours are evaluated at the EVENT's timestamp, converted to the local zone. The conversion is not
cosmetic: every producer writes `Ts` in UTC while quiet hours are wall-clock times an operator typed, so
comparing them directly rotates every window by the machine's UTC offset. A `Ts` that does not parse falls
back to NOW, never the zero time — 00:00 is inside every window that wraps midnight, which would silence
the alert permanently.

The trap listener is stopped FIRST in `App.shutdown`, before any consumer. `Client.trapListener` is behind
a mutex (three goroutines wrote it), the listen goroutine clears the field only if it is still ITS
listener, and the stop WAITS for `Listening()` before closing: gosnmp's `Close` returns early doing nothing
while `listenCloser` is nil, having already set `finish`, so a stop landing in the bind window reported success and
left a listener nothing could stop — measured, still running 2.1 s after `Close` returned in 73 ms.

## The simulator

`pkg/simulator` is the agent the built-in device simulator stands on; value behaviours, traps, the device
catalogue and the interface build on it. An `Agent` answers GET, GETNEXT, GETBULK and SET in v1, v2c and v3 from a
sorted tree of `Object`s. gosnmp encodes and decodes; what the package owns is what an agent DECIDES.

**Loopback only, and checked twice.** `CheckListen` accepts 127.0.0.0/8 and `::1` and nothing else — a host name
is refused rather than resolved, `localhost` excepted and mapped without asking the resolver — and `Agent.Start`
checks the socket it actually bound (`checkBound`), because a zero `Agent` has a zero address and a zero address
binds EVERY interface. The rule is Go's, not a form default: a device file is JSON someone else may have written.

**The USM's checks come before gosnmp.** gosnmp's receive path was written for a trap receiver, and three of its
behaviours are wrong for an agent: it re-localises its keys to whatever engine ID a message names, so a message
addressed to another engine authenticates; asked to trust the message's parameters, it takes the security level
from the message too, so a noAuthNoPriv message naming an authPriv user is checked for nothing; and an empty user
with an empty engine ID skips authentication whatever the flags say. The last two were fixed upstream in v1.47.0
(GHSA-w96x-5v55-24xx), and the checks stay: deciding them is the agent's job, and each refusal is a Report naming
its counter. `peekV3` reads the header with a small BER
reader (fuzzed, `FuzzPeek`), and the engine ID, the user and the level are settled in RFC 3414 3.2's order before
gosnmp sees a byte. Each refusal is a Report naming its counter, sent only to a message that asked for one, and
unauthenticated except `notInTimeWindow` — signed, so a manager can trust the clock it resynchronises to.

**Authentication stays in gosnmp** (`UnmarshalTrap`, which despite its name decodes any PDU) rather than an HMAC
written here: `codeql.yml` runs `security-and-quality`, and HMAC-MD5 and HMAC-SHA-1 are what RFC 3414 mandates. The
cost is one ambiguity. gosnmp checks the digest and decrypts in one call, so `refuse` decodes again without the
digest to tell a wrong digest from a wrong privacy key, and a message with BOTH passphrases wrong is reported as a
decryption error where the RFC names the digest. Either way the manager is told about a passphrase that is wrong.

**Every encrypted message draws its own salt.** `MarshalMsg` sends whatever `PrivacyParameters` holds — gosnmp
draws a salt only on its own send path — and the salt is the only part of the IV that moves between two messages
sent in the same second.

**An Agent runs once.** A device that restarts is a new `Agent` with `EngineBoots` one higher, and the caller keeps
the count: that is what makes a manager still holding the old clock resynchronise, which
`TestAManagerFollowsARestartedDevice` drives through gosnmp. The engine ID must not change between runs (`EngineID`
builds the MAC format a Cisco reports), since managers cache it and localise their keys to it.

A request below the level its user is held to is answered `authorizationError` with nothing read, as a device
configured `rouser NAME priv` answers. Only the default context exists. SNMPv1 cannot see a Counter64 (RFC 3584):
it is stepped over on GETNEXT and `noSuchName` on GET.

**A SET writes the running device and nothing else** (`set.go`). The write community — a secret, kept beside the
community — or a v3 user with `Write` may SET. A manager that only reads is answered `noAccess`, as net-snmp answers
a `rocommunity` or a `rouser`, or `noSuchName` in v1, and a community used so is counted in
`snmpInBadCommunityUses`. What is written lives in the agent's tree until the device restarts, which is a new
`Agent` built from its model again: nothing is saved, as a running configuration is not until someone saves it.
Every varbind is checked before any is applied (RFC 3416 4.2.5), and the tree is REPLACED rather than edited — a
copy with the changes, swapped in through an `atomic.Pointer` — because notifications read it from their own
goroutines, and neither they nor a GETBULK may see a SET half-applied. A rewire (see the bench, below) stores new
trees from another goroutine than the SET's, so both hold `Agent.swap` — the SET from its Load to its Store —
or a SET in flight put back the tree as it was cabled before (`TestASetInFlightDoesNotUndoARewire`). The agent's own subtrees (the snmp group, the
engine, the USM, the VACM) and an object only a notification carries are `notWritable`. A varbind naming an instance
nothing answers CREATES it, if it would sit in the tree as an instance does: a leaf, under no instance and with none
under it. Errors are v2c's, mapped for v1 by `v1Status` (RFC 3584 4.4).

Rows need the MIB, and the agent has none: which column is a `RowStatus` is asked of `Config.RowStatus`, which
`internal/app/app.go` points at `mib.Service.RowStatusColumn`, so rows are created and destroyed as the LOADED MIBs describe
them. `createAndGo` makes the row `active`, `createAndWait` `notInService`, `destroy` removes every instance of the
row, and what RFC 2579 refuses is refused — a create on a row that exists, `active` on one that does not, and
`notReady`, which is the agent's to say. The callback reads the loaded MIBs, with no lock, on the agent's receive
goroutine.

**A device's data: parameters, values of its own, a preview** (`params.go`, `overrides.go`, `preview.go`). A model
may declare numbers a device can be given (`ModelParam`: the Catalyst's ports, the Synology's disks, the PDU's
outlets, the Linux server's processors), bounded by what the model could be and named by its file, and a device given none
is the model as catalogued. A parameter must not break a notification: a Catalyst given fewer ports keeps its uplinks at the
model's ifIndexes, the bridge numbering its ports by their PLACE among the physical interfaces, and the PDU never has fewer
than the eight outlets its `rPDUOutletOff` names. `TestEveryModelParameterBuildsAtItsBounds` builds every model at every
bound and fails on a notification object that goes missing.

A device's own values (`Override`) are written in a custom model's vocabulary — a type the SMI names, a value, hex
for octets — take the place of the model's object at their OID or join them, and are refused in the agent's
subtrees as a model file's objects are. Where one sits is checked at SAVE, by building the model for the device and
making the tree (`Device.Validate` → `objects` → `newTree`): an instance under another would otherwise surface as a
start that fails later, with a message nobody connects to the edit.

`PreviewRows` reads the very objects the agent would be given, so the Data tab shows what a walk finds, less the
agent's own counters — read as if the device had run since the tab was opened, and read again every five seconds,
so that what moves is SEEN moving. Each row says how its value behaves (`behaviourOf`, by the kind of reading
`values.go` made: static, counter, gauge, uptime, clock, computed), which is what "only what moves" keys on.
`SimulatorPreview` takes the device as the editor holds it — saved or not — with its secrets stripped on both sides
(`previewPayload` in the renderer, `WithoutSecrets` in Go). A filter of dotted numbers is a subtree; anything else
is looked for in the MIB names, so every object is named first (`mib.Service.NameOIDs`, the batch from one loaded
world) — and only a scalar or a column names an OID, because a lookup answers with the closest node it knows
and `SNMPv2-SMI::enterprises` followed by nine arcs is no name to search by. The renderer applies only the latest
answer: previews overlap while someone types, and nothing orders them.

The protocol names are `pkg/snmp`'s (`MD5` to `SHA512`, `DES`, `AES` to `AES256C`), mapped again here so the
package stays a leaf. `TestSnmpLensReadsTheSimulator` holds the two together by driving the SnmpLens client
against a user of every name: a name mapped differently fails as a digest or a decryption error.

**Devices live in `simulator.json`, and their secrets do not.** `internal/app/simulator.go` keeps the devices in a file
beside `monitoring.db`, and their communities and passphrases in `pkg/secrets` under `SimulatorDeviceRef(id)` —
the file is what a person copies to another machine. `Device.WithoutSecrets` runs on every write AND every read,
so a community typed into the file by hand is not one the application sends. The renderer's list is a
`SimulatedDevice`, a type with no field that could hold a secret, rather than a `Device` with them blanked: a
secret field added to `Device` later cannot reach the renderer by default. Secrets come back out through one call,
`SimulatorDeviceCredentials`, for the editor and for "Add as target", and `internal/app/simulator_test.go` searches the
file and the marshalled list for the secret values themselves. The two listing calls are `List…` for
`tools/genbridge.mjs`, which answers such a binding with an empty array and anything else with `null`.

**The backend gives the engine.** A new device's ID and engine ID are made in Go (`NewDeviceID`, and
`NewEngineID`: the model's vendor in the MAC format, the MAC drawn from the ID), and an edit keeps both, and the
boot count, whatever the renderer sends — the engine ID is what managers localise their keys to, and the count is
what keeps a previous run's messages out of the time window. Every start raises the count and WRITES it before
the device answers. A running device that is edited restarts; nothing starts by itself at launch unless it is set
to (`AutoStart`). The header's
status and the modal read `simulatorStore`, which Go refreshes with `simulator:changed`.

**A model names itself, in its file** (`simulator.Models()`), its words in the other languages included; only its category
is a key of the five locales (`simulator.category.<category>`), which `tests/simulator.test.mjs` requires of every one in
`pkg/simulator`. `Custom` says that it is the person's. Values are pure functions of time (`values.go`):
counters that only go up and wrap at 32 bits as a real interface's do, gauges that swing, nothing ticking in the
background.

**A device is a file and never Go code** (`pkg/simulator/devices/`, format 2): what it answers, what is set on its page,
what follows from that, what it breaks down with. What to know before touching any of it is in
`.claude/rules/simulated-devices.md`.

**The catalogue is what the presets poll.** Each model says which bundled presets it feeds (`modelPresets`), and
`TestEveryModelFeedsItsPresets` expands those presets' widgets against it, discovery walks included — a model
cannot be added without saying what it answers, nor a preset grow a widget its models leave empty. Three choices
look odd without that. The Catalyst numbers its ports from 1, because "Switch drawing (24 ports)" polls
`ifOperStatus.1` to `.26`, where a real 2960 numbers them from 10001. The UPS is the three-phase model, because
"UPS (RFC 1628)" charts three output lines. And interfaces, host resources and the system group are shared
builders (`ifaces.go`, `hostres.go`, `addSystem`), so what a preset reads means the same on every model.
`TestTheCiscoPresetClaimsTheSimulatedCiscos` holds the identification: the "Cisco (IF-MIB)" preset claims the
Catalysts and the ISR by their CISCO-PRODUCTS-MIB OIDs, and nothing else. The NAS, the probe and the UniFi report
net-snmp's Linux sysObjectID because their agent is net-snmp, as most embedded devices' is; their own tables tell
them apart. The vendor OIDs were read from the MIBs (LibreNMS keeps them), not remembered — the 9300-24T is
`ciscoCat930024T` in CISCO-PRODUCTS-MIB and the 2930F `arubaSwitchJL253A` in HP-ICF-OID. The phone is a generic
SIP phone on a net-snmp agent rather than any vendor's: no phone's SNMP identity could be read from a MIB, and
CISCO-PRODUCTS-MIB lists no IP phone.

**The world the models invent is one world.** Cabled to nothing, an access switch hangs from the core every
simulated access switch hangs from — `core-sw-01`, one chassis (`fictionalCoreChassis`) — and a router's LAN is
plugged into it, so that two devices naming it draw one node; the Catalyst's access point is on the port it says,
and a phone sits on its port 3 and on the Aruba's first voice port, learnt there with the computer behind it. Every
invented neighbour is also learnt on its port (`bridgeInfo.fixed`), and the hosts in a switch's own ARP cache are
learnt on its uplink: a switch used to name neighbours it had never heard a frame from, and know addresses of MACs
it had never learnt. `TestTheInventedCoreIsOneDevice`.

**Devices are cabled to each other on the bench** (`bench.go`, `internal/app/simcabling.go`). A `Link` joins a port
of one device to a port of another, by ifName; `simulator.json` keeps them beside the devices, `CheckLinks` holds
them to ports that exist and one cable a port, and `PlanBench` works out, for every cabled device, a `Wiring`: the
device at the far end of each cable (`Peer`: its name, chassis, port, capabilities, and the address it ANSWERS on),
and every station learnt through the cable — that device's MACs and, when it forwards, everything behind it. Each
device is described from its model built on its own (`describe`, reading the very objects a walk would), so a
custom model is a peer like any other. `addStack` applies the wiring generically: a cabled port is up and named
after its peer; a device with one address is given the bench's; LLDP — added to a model that has none, since every
device on the bench is heard — names the peer with `lldpRemManAddrTable`, CDP too between two Ciscos (`cdpOf`); the
FDB learns what is behind each cable in its VLAN; and a device that routes the bench's subnets holds every station's
address in its ARP cache, in both IP-MIB tables, IPv6 included. The bench's addressing is its own — VLAN v is
10.(20+v/256).(v%256).0/24 and fd20:0:0:v::/64, devices .2 to .99, stations .100 to .249 — because the models' own
LANs are drawn from their seeds and nothing routing would agree with them; the Catalyst 9300 is the gateway of
every VLAN at .1. Its management network is the loopback: what LLDP and CDP give as a device's address is the one
it answers on, which is where the crawl must go (on macOS, devices told apart by port alone cannot be reached that
way). A running device is recabled with `Fleet.Rewire`, which rebuilds its trees under it without a restart — a
switch does not reboot when a cable is plugged in, and its uptime and counters are what the bench is tested
against — and only when its wiring changed (`rewireLocked` compares), since nothing else is worth making its tables again.
Saving a device whose port a cable is in, with fewer ports or another model, is refused; deleting it unplugs its
cables. What cannot be refused — a device restored from a backup, a custom model imported or recorded again — and
leaves a cable with no port unplugs it and says so (`settleBenchLocked`): left in, it failed every cable checked
after it, and a backup's cables were all refused naming a port nobody had asked for. `LinkChecker` checks cables one
at a time with each device described once. A bench file carries the cables between the devices it holds, each end by its place in the file; a backup
carries them all.

**A whole network is made at once** (`network.go`, `internal/app/simnetwork.go`, `internal/native/simnetwork.go`;
`design/simulated-network.md`): 10 to 500 devices on up to 12 sites, ordinary devices and cables that carry the name of
their network (`Device.Network`), their site and whether they are `Quiet`. A site is a bench of its own (`Device.Site`,
0 for devices made by hand): site k's VLAN v is 10.(35+k).v.0/24, `PlanBench` addresses each apart, and a file imported
beside itself is given other sites and another name (`newcomers`), or two networks would be on one subnet. A
router's port takes its address on the subnet it is plugged into (`Wiring.LAN`), and a device of a network has only the
neighbours cabled to it (`Wiring.Only`): those its model invents would each be one more node on the map. Its routers
have each other's subnets as OSPF would give them (`Wiring.Routes`, `routing.go`) and the OSPF, BGP and VRRP tables that go with them (`ospf.go`: a branch of thirty devices or
more has a second router, and with outages one cable has an MTU at one end that is not the other's), a port cabled to another site's switch
taking an address there, so that an address is followed from one site to another. A Quiet device speaks neither LLDP nor CDP and its switch names nobody on that port,
though the MAC is learnt there. With `NetworkSpec.VPN` some sites are joined to the head office by a tunnel
(`Device.VPN`, `tunnels.go`), one in three by nothing else: `PlanBench` works out both ends of each, so that they say
the same thing, and its routes. **What a cable comes to is worked out from both of its ends** (`cabling.go`): the speed they
agree on, fibre where each has a cage for a module, the cables that work as one (`Link.Bundle`), what is wrong with it
(`Link.Fault`), and a spanning tree over the switches, so that a ring has one end closed where nothing is learnt.
`ports.go` has each switch say it, an aggregate being one bridge port in the place of its own. Its first Linux server watches
over it and its first Windows server has its directory (`services.go`): the others say in the MIBs they have that they ask
them, or are connected to them, and with outages one switch was never told that the time server was replaced
(`Device.Old`) and has on its last port a small switch that says nothing of itself (`Wiring.Crowd`). The stations a switch has
learnt are drawn from the PORT (`stationMAC`), some with a real maker's prefix, so that what a switch has learnt and what the
routers' ARP caches have are the same machines whatever is cabled. **Nothing is done a device at a time**: `secrets.SetMany` and `GetMany` write and read
the store once (each `Set` rewrites and syncs the whole file: 500 were most of a minute), the bench is planned once and
the devices start in parallel, under the simulator's lock, which is why the window keeps the job's progress itself
(`simNets`, outside `simDialog`, which is made anew at each opening) and draws a card before the devices are listed.
Targets of a stopped network are disabled and those of a started one enabled (`activateTargets`), or every operation
would wait for hundreds of devices nobody started.

**A Cisco answers BRIDGE-MIB per VLAN** (`Object.VLAN`, `model.vlanContexts`, `Config.Contexts`). The FDB of a
Catalyst is tagged by VLAN, and `Device.views` cuts it into the default view — VLAN 1's, as IOS answers the bare
community — and one view per VLAN its tables name, whether or not anything was learnt in it. The agent answers a
view to `community@VLAN` (the community before the last `@` checked like any other, in constant time) and to the
SNMPv3 context `vlan-N`; a VLAN it has not is a bad community or an unknownContexts Report, and a view is read-only.
The Aruba answers Q-BRIDGE-MIB's dot1qTpFdbTable instead, its filtering database numbered as the VLAN is.

**A model answers a whole agent's walk** (`stack.go`, `bridge.go`, `ucd.go`, `hostres.go`), from about 300 objects
for the probe to 5 600 for the 48-port Catalyst. A device is described ONCE — its interfaces, addresses, gateway and
routes, sockets, hardware, bridge ports and VLANs, LLDP neighbours — and every standard MIB is built from that one
description, so they agree the way a real agent's do: an address sits on an interface ifTable lists, a route leaves
through one, tcpCurrEstab counts the sessions tcpConnTable lists and hrSystemProcesses the rows of hrSWRunTable, a
bridge port is an interface and the stations learnt on it sit behind it, a port in ENTITY-MIB points at its interface,
the ISR's BGP-learnt routes go through the peer BGP4-MIB says is established, over the TCP session on port 179 its
tcpConnTable lists. IF-MIB is whole — every column of ifTable and ifXTable, a 32-bit counter and its 64-bit twin built
from the same arguments — and a figure a MIB states twice (memory used and available, a percentage and its parts,
the two halves of a 64-bit disk size, APC's run time in TimeTicks and UPS-MIB's in minutes) is DERIVED from one reading
at the same instant rather than drawn twice. `TestTheStandardMIBsAgree` holds the cross-references, and `pkg/mib`'s
`TestSimulatedTablesDecode` walks every model and decodes every table the bundled MIBs describe with SnmpLens's own
decoder: an index written any other way than RFC 2578 7.7 reads it back fails there rather than as a table of garbled
rows. LLDP-MIB lives under 1.0.8802, outside .1.3.6.1, as on a real device — a walk of .1.3.6.1 does not see it.

**What the agent counts is the agent's** (`agentobjects.go`). SNMPv2-MIB's snmp group, and for v3 snmpEngine, the MPD
and USM statistics and snmpUnknownContexts, are read live from the counters the agent keeps as it answers — the
request counted on ARRIVAL, as net-snmp does, so a GET of snmpInGetRequests counts itself — through the clock each
request carries. Every device has them beside its model's objects, so no model may answer them; one
that tries is refused at import, naming the OID.

**A package is a model spread over a folder** (`package.go`, `walk.go`): `model.json` — the lone-file format, its
`system` optional once a walk records one —, `oids.json` and `oids/*.json`, `traps.json`, and `walks/` holding what a
real device answered, as snmpsim's `.snmprec` or `snmpwalk -On` output, told apart by the first line and never by
the name. Three rules put the files together, each the answer to a question a lone file never raised. What is
WRITTEN wins over what was RECORDED, OID by OID — and IF-MIB as a whole when `model.json` says `interfaces`, since a
written ifTable mixed with recorded rows gives ifNumber two answers — while between written files an OID given twice
is still an error. The agent's own objects stay behind: the snmp group and all of `1.3.6.1.6.3`, which in a real
walk holds the engine ID, the USM user names, the VACM groups and the community strings; served, they would
contradict the live counters and publish the recorded device's configuration. The system group is MADE, never
replayed, so sysName is the device's own and sysUpTime its own uptime. A recorded counter grows at its value over
the recorded sysUpTime — the average since boot, the uptime floored at a minute so that a device recorded just after
booting does not count as carrying its whole traffic in seconds. A walk is read LENIENTLY where a model file is read
strictly: it is a recording, not something written line by line, so a value that cannot be read is counted and
located (`walkSkipped`) rather than refusing forty thousand good ones, and `FuzzReadWalk` holds that whatever IS
read is a value the tree accepts. The application keeps a package as `<id>.zip` of the files it reads — never as a
folder of the archive's own names — and a lone file as `<id>.json`. Importing one form removes the other AFTER
writing, and `loadModels` takes the newer when a stopped import leaves both: two kept forms of one ID would
otherwise fail `SetCustomModels` and take every custom model with them.

**Recording a device is walking it into a package** (`internal/app/simrecord.go`, `pkg/snmp/record.go`,
`pkg/simulator/record.go`). `Client.Record` walks one device under `.1.3.6.1` and `.1.0.8802`, keeping each varbind
as gosnmp DECODED it — the types are the point, and `Walk`'s formatted results lose them — and `simulator.Recording`
writes each as a `.snmprec` line: an OCTET STRING as text only when every octet is printable ASCII and in hex
otherwise, so that the octets read back are the octets sent (`TestARecordingReadsBackAsWhatWasSent` round-trips every
type through `readWalk`). The agent's own subtrees are never WRITTEN, not merely not served: a recording is a file
somebody may pass on, and in a real walk that subtree holds the device's user names and community table. The walk
runs outside the simulator's lock, which a large device would hold for minutes — one recording at a time, guarded
apart, and `SimulatorCancelRecording` stops it with nothing kept. The request is built in the renderer through
`getEffectiveSettings`, as every request is, so a device is recorded with its target's profile or overrides, and
`recordRequest` is checked against the Go struct's tags as the other request builders are. Export writes a kept
model as a package FOLDER (`repackUnder`), its icon under the name the model gives it, which imports back as itself:
that is how a recording is edited.

**A bench moves as a file** (`internal/app/simbench.go`, `pkg/simulator/devicefile.go`). A file of simulated devices holds one
device or several as `FileDevice` — what makes the device the one it is, never its ID, engine ID or boots, so two
imports of one file are two devices with two engines no manager confuses. The export ASKS every time whether to put
the passwords in (the renderer's choice panel), writes `"secrets": "included"` or `"omitted"` into the file so nobody
passes it on believing it holds none, and writes a file holding them 0600. The import is read as a model file is —
`kind` and `formatVersion` first, then strictly — and makes every device NEW here: an ID, an engine and, when the
address it names is taken, the one `suggestAddress` gives, said in a warning. A device that cannot be made here — a
model this machine lacks, an address off loopback — is refused ON ITS OWN, and the others are kept. A file that says
its passwords were left out has any it holds anyway ignored — what a file says of itself is what is believed — and
its devices are checked by `ValidateWithoutSecrets`, everything but the secrets, and KEPT without them: starting one
fails naming what it lacks until the editor gives it. Duplicating is the same making of a new device, from a device
and with its passwords; restarting is a stop and a start, so the boots rise and coldStart goes out as on any start.

**Faults are applied to the running agent, never by a restart** (`faults.go`). A test of reachability, of the
overload guardrail or of the rate across a wrap watches the uptime and counters a restart would reset, so
`SimulatorSetFaults` goes through `Fleet.SetFaults` to the live agent, and the editor's save KEEPS the faults it does
not show. Loss and mute drop the datagram before the agent counts anything, as a lossy link would; a mute device still
sends its notifications. An outage (`OutageSec` every `OutageEverySec`) is a mute that comes and goes, worked out
from the time and the device alone: a network's devices do not go down together, and one restarted is where it was. Latency answers through `time.AfterFunc` rather than sleeping in the one serving goroutine,
so a slow device stays slow without becoming a stuck one. An error is injected in `process`, the path v1, v2c and v3
share, and counted in the snmp group like any answer. Counters sped up run through a WARP carried by the request's
clock: the counter-seconds at the moment the speed changed, and the new speed from there — so a speed change turns a
counter faster or slower and never makes it jump or go back, either of which a manager reads as a wrap
(`TestCountersChangeSpeedWithoutJumping`). Gauges keep real time. A device's own location and contact take the place
of its model's in `addSystem`, and `AutoStart` is opt-in per device, started once the secret store is open.

**What only a notification carries** (`Object.NotifyOnly`). An iDRAC alert carries eleven objects its MIB makes
accessible-for-notify (RFC 2578 7.3) — a message ID, the message, the service tag — and no request may read them.
They are kept beside the tree rather than in it: a GET answers `noSuchObject`, a walk passes them by, and
`objectsOf` finds them for the notification that names them. One value per OID, so two notifications carrying the
same object carry the same value; the iDRAC and the PDU send one such alert each for that reason.

**Custom models** (`custom.go`). A custom model is a JSON file someone else wrote — `"kind":
"snmplens-simulator-model"`, `"formatVersion": 1` — and it is read the way a preset is: a frozen vocabulary it
PICKS from and never describes. An SMI type by name, one behaviour among those `values.go` implements (`value`,
`hex`, `uptime`, `secondsUp`, `gauge`, `counter`), a `{#}` template expanded over `instances` (`"value": "{#}"` is
the index column), notifications naming objects the model answers. A field the format does not define is REFUSED
rather than ignored, since a misspelt `vaule` would otherwise be an object with no value, reported as something
else; every bound is checked before anything is built, the expansion counted first. Then the model is BUILT ONCE,
with the snmpEngine group beside it as a v3 device's tree has, so that an OID given twice, one under another or a
value its type cannot carry is refused at import, naming the OID, rather than at the first start. Its catalogue ID
is `custom:<id>`, so a custom model can never take a built-in's ID, today's or a later one's; its engine carries
the vendor its sysObjectID names under enterprises unless it gives one. `testdata/custom-model.json` is the example
the README shows, and a test holds it answering over the wire. The registry is process-wide (`SetCustomModels`),
because a device names its model by ID and `Validate`, `NewEngineID` and a start are functions of the device alone.

`internal/app/simmodels.go` keeps the models in `simulator-models/`, a sibling like `assets/`, each under its own id —
`<id>.json` and its icon `<id>.png`, `.jpg` or `.gif` by the format the DECODER named — and never under a name the
file or the archive chose: an entry called `../../x` is read as what it holds and nothing more. Only the dialog is
bound, because a method taking a path would read any file the renderer named and quote it back in a parse error. A
ZIP is read without trusting its central directory: entries are counted, each is read through a limit, and what is
unpacked is added up as it is read (archive/zip itself stops at the size an entry declares; the limit bounds what
it may declare). An icon passes `pkg/imagegate` and a picker's bounds, 256 KB and 512 px. A lone JSON cannot bring
an icon — the one it names would have to be read from wherever the file came from — and the import says so. A model
imported again replaces the one kept and restarts its running devices, as an edited device restarts; one imported
without an icon keeps the icon it had. A model a device is made from is not deleted: the device would not start
again, and nothing would say why until somebody tried. The renderer lists models and icons on `simulator:models`
and not with the devices it polls every two seconds, since an icon crosses the bridge as a data URI.

**A device becomes a target in the renderer** (`addDeviceAsTarget` in `utils/simulator.js`): the target in the
list, and an override with its identifiers in the most secure version it answers — the ones that WRITE when it has
any, since they read as well and a device on a bench is there to be written to: its first user with `Write` for v3,
else its first, and its write community before its community. The target is the device's address, with its port unless that is 161 (`targetOf`:
`127.0.0.1:1162`), because a target is what tells devices apart and on macOS — 127.0.0.1 alone unless aliases
were added — the port is all that does. A port the target names wins over every port field, in Go
(`netaddr.SplitTarget`) and in `getEffectiveSettings`, so the override leaves it out and `TargetOverrideForm`
shows it as the target's rather than offering a field that would be ignored. The test resolves the result through
`getEffectiveSettings`, which every request is built from, with two devices sharing 127.0.0.1.
`SimulatorSuggestAddress` still offers an address of its own first, finding by binding which ones exist: a
device's notifications to this machine leave from that address, and it is what tells them apart in the trap list.

**Notifications** (`notify.go`). A device sends traps and INFORMs in v1, v2c and v3 to up to eight destinations:
when it starts (`coldStart`), when a request is refused (`authenticationFailure`), on schedules, and on request
(`SimulatorSendTrap`). A destination may be anywhere — the loopback rule is about where a device ANSWERS, and one
that could only notify its own machine could not test a collector elsewhere — so what is bounded is the RATE. A
refused request is a datagram anything on the machine can send, and uncapped, each spoofed GET would become a
notification sent to the network: `authenticationFailure` goes out about once a second at most, a device sends 20
a second (burst 40), and what the cap holds back is counted (`Suppressed`), as is what a full queue drops. One
goroutine per destination, so an INFORM waiting out its timeout holds up that receiver and no other; stopping closes
the socket under it, because gosnmp looks at its context between two attempts and not during one.

What each version carries is what an agent's does, and the tests decode it. v2c and v3 put `sysUpTime.0` and
`snmpTrapOID.0` first — gosnmp otherwise PREPENDS a sysUpTime of its own, which is the Unix time — then the
notification's objects read from the device's tree at that instant, so linkDown says what a GET would, then for a
generic notification `snmpTrapEnterprise.0` with the sysObjectID, as net-snmp sends it. v1 is RFC 3584 3.2: the
generic-trap under the sysObjectID, or enterpriseSpecific with the enterprise cut before the last arc, and before
the zero ahead of it; a notification carrying a Counter64 has no v1 form and is not sent. A notification to this
machine leaves from the device's own address (`LocalAddr`); to anywhere else, from the system's choice.

In v3 the direction decides everything. A trap is authoritative at the SENDER, so it goes as the device's own
engine — the keys the agent localised, its boots, its time — and the test opens it with keys localised to the
device's engine ID. An INFORM is authoritative at the RECEIVER: it goes with the passphrases, which gosnmp localises
to the engine ID the destination gives, or to one it discovers when none is given. SnmpLens's own listener cannot be
discovered — gosnmp's table of users drops a message naming no user before anything could answer it — so
`snmp.Client.SetTrapEngineID` gives it one, the app keeps it in `trap-engine-id` beside `monitoring.db` (RFC 3411's
fifth format under enterprise 0, IANA's reserved: SnmpLens has no number of its own and must not borrow a
vendor's), the Traps panel shows it, and the editor fills it in for "SnmpLens on this machine". gosnmp does not hold
a sender to it: an INFORM localised to any other valid engine ID is read all the same. `TestSnmpLensHearsTheSimulator`
drives that whole path, a v2c trap journalled and a v3 INFORM acknowledged.

A destination's community is a secret like the device's, kept by destination ID in the same `DeviceSecrets`, and the
ID is given in Go as a device's is. Notifications are shown by their MIB names — `linkDown`, `nsNotifyShutdown` —
which no manager translates; `tests/simulator.test.mjs` requires `en.json` to answer for every problem key and every
delivery message the renderer builds.

One trap for whoever adds a model: a file named `model_linux.go` is compiled on Linux ONLY — `_linux` is a GOOS
suffix, and the build on Windows reported the model as undefined — so the Linux model lives in `linuxserver.go`.

## The Linux desktop

Four things make the window belong to the desktop it runs on, and each was measured wrong first, in a headless
GNOME Shell with its own D-Bus session and dconf (screenshots through `org.gnome.Shell.Screenshot`, `WAYLAND_DEBUG`,
`xprop` under its Xwayland).

**Dark mode follows the Settings portal** (`internal/app/appearance.go`, `pkg/portal`). WebKitGTK answers
`prefers-color-scheme` from GTK's theme, and GNOME's dark-mode switch sets `color-scheme` and nothing else: on any
GNOME but Ubuntu's — which changes the GTK theme as well — the window stayed light, title bar and content. Go reads
`org.freedesktop.appearance color-scheme`, follows `SettingChanged`, and sets GTK's
`gtk-application-prefer-dark-theme` (`internal/webview/gtk_linux.go`, through `g_idle_add`, since GTK belongs to its main loop's
thread); the renderer's `'system'` theme then follows through the media query it already listens to. An explicit
theme in the settings wins, for the title bar too: the renderer tells Go with `AppearanceSetTheme`.

**The window's name is set before GTK starts** (`internal/windowid`, and `setProgramName` in `internal/webview`): `snmplens`, the `.deb`'s and the
`.rpm`'s desktop file, or the application ID in a Flatpak. Without it GTK used the executable's file name, so only
the `.deb` matched its launcher, by the accident of its binary's name. Wails's `ProgramName` alone is not enough: it
calls `g_set_prgname` after `gtk_init` and after creating the window, soon enough for the Wayland `app_id` and too
late for X11's `WM_CLASS`. The desktop files carry the same name as `StartupWMClass`, and `internal/windowid/windowid_test.go` holds
the three together.

Giving Wails `options.Linux` at all changes something else: with `Linux` nil it forces WebKit's GPU policy to
`Never` (wailsapp/wails#2977), and a struct left at its zero value means on-demand. `internal/webview/run.go` states `Never`. The
window icon is `build/linux/snmplens.png`, 256 pixels square, and not the tray's 508x517: GDK drops an icon larger
than one X11 request without a word, and the window then had no `_NET_WM_ICON`.

**Background mode without a tray.** GNOME has none by default (Ubuntu's AppIndicators extension can be switched
off). Outside a sandbox the window still refuses to hide with nowhere to find it again, and the settings name the
remedy — the extension installed and off, or not installed (`trayhint.go`). A Flatpak asks the Background portal
instead (`autostart.KeepRunningInBackground`): GNOME lists a sandboxed application running with no window under
Background Apps, where it can be stopped. Every Background request states `autostart`, and `false` removes the
login entry the portal wrote, so the request carries the entry as it stands.

**MIBs other software installed** (`mibsystem.go`): net-snmp's folders, offered in the MIB settings when they hold
MIBs, and loaded where they are like any added folder: the `iana` and `ietf` folders Debian links under the package's
own come with it. A Flatpak sees the host's `/usr` under `/run/host` (`--filesystem=host-os:ro`).

## Background mode

Three preferences are read by `main()` **before** `wails.Run`, so they cannot live in localStorage: they sit in `service.json` next to `monitoring.db` (`pkg/service`). `HideWindowOnClose` is deliberately NOT used — it is fixed before we know whether a tray icon actually appeared, and an app that refuses to close with no tray to quit from is unusable. `OnBeforeClose` makes the same decision later, once `tray.Start` has answered. Everything about `pkg/tray` is fail-soft for that reason, including a readiness timeout: a desktop with no StatusNotifierItem host never calls back rather than returning an error.

The three sinks that speak TLS accept a **CA certificate in PEM** so an
internal collector or relay can be trusted without turning verification off — the email sink previously had only
`InsecureSkipVerify`, which pushed people to the insecure setting for the exact situation that has a secure
answer. `pkg/notify` has an in-process SMTP server (`smtpserver_test.go`) so the mail path is tested as a real
conversation: implicit TLS, STARTTLS, AUTH PLAIN and LOGIN, certificate verification, and the refusal to send
credentials before the connection is encrypted.

A webhook sends either the fixed SnmpLens envelope or, with `PayloadMode: "template"`, whatever its message
template renders — which is how you talk to Slack, Teams or Alertmanager. In that mode substituted values are
escaped as JSON string fragments (`RenderJSONTemplate`) while the template's own punctuation is left alone: a trap
arrives from the network, its OID reaches the body, and one quote would otherwise turn a hand-written payload into
a different document. An empty template in that mode renders `DefaultJSONPayload` rather than the plain-text default, so the mode is
valid before anyone writes anything — falling back to prose would post it to an endpoint expecting an object.
Every field in that default is a string: a numeric one becomes `"value": ` and stops being JSON the first time an
event arrives without a value. The preview renders through the same path the sink uses, so what is on screen is
what will be POSTed, with its size and its parse result.

The rendered result is checked with `json.Valid` before it is posted, and at save time
against a sample of each event kind — a template that looks like JSON with placeholders still in it can stop being
JSON the moment one expands.

The webhook sink **does not follow redirects**, on purpose. Go rewrites a redirected POST as a GET and drops the
body, so a receiver behind a 302 answers 200 having been sent nothing — and the delivery would be recorded as
successful. Errors returned by a receiver are scrubbed of the token before they reach `notify_outbox.last_error`,
because a debug endpoint that echoes request headers would otherwise write the credential into `monitoring.db`.
A custom header value **or the URL** may contain `{{secret}}` (`notify.SecretPlaceholder`) to draw on the stored
credential: both are persisted with the configuration, so a credential typed directly into one would not be. The
URL matters most — Slack, Teams and Discord authenticate by the URL alone, so for those receivers the address IS
the credential and there is otherwise no path into `pkg/secrets` at all. Substituted BEFORE the URL is parsed, or
the braces are percent-encoded and the placeholder is requested literally.

The **outbox** is what makes a notification survive a closed window; its rules are load-bearing and each one was a
lost alert. **Whether to retry is decided by the reply CODE, never the text** — `*textproto.Error` for
SMTP (RFC 5321 4.2.1: 4yz transient, 5yz permanent) and a typed `HTTPStatusError` for webhooks, because the error
text ends with what the peer wrote and a 503 reading "invalid upstream" was being thrown away. An error carrying
no code is RETRIED: six attempts cost half an hour of backoff, discarding one loses the incident. Scrubbing a
credential out of an error must therefore keep the chain (`scrubbedError` overrides `Error()` and keeps
`Unwrap()`), or the code disappears with it. **A dead letter is never routed back to the sink that produced it**
(`deadLetterSink` in `internal/engine/journal.go`), or one unreachable collector grows the journal without bound. **A disabled or
deleted sink is never queued for**, because the dispatcher's only answer is a dead letter and a dead letter is a
MAJOR event — switching a sink off used to alarm on every event. **One worker per DESTINATION,
serial within one** (`Dispatcher.work`): parallel across sinks so an unreachable relay does not hold up a healthy
webhook, serial within a sink because twenty parallel SMTP conversations is how a sender gets blocked, and a linkUp
must not overtake its linkDown. A worker goes on until nothing is due: the outbox used to be read twenty rows every
fifteen seconds for every destination together, and the rows of a dead relay, being the oldest, were the twenty.
**Two deliveries in a row that do not get through are about the destination**, and what else is due for it shares
that attempt (`FailDue`) instead of waiting out one timeout each; deliveries given up together are one event
(`GivenUp`), not one each. **What was sent is written down in batches** (`markWithin`): one transaction each queued
behind SQLite's one writer and slowed the trap listener's insert with it; what could not be written down is kept and
written before anything else is sent, or it would be sent again every pass. Each delivery is
`recover`ed — this is a background goroutine, so a panic in one sink ended the process. `Stop` waits for a
delivery on the wire but BOUNDS the wait (`StopGrace`) and stops starting new ones, because an app that will not
close is worse than an interrupted POST. Delivered rows are trimmed periodically (`OutboxRetention`); pending and
dead rows never are, since a pending row is an alert still owed and a dead letter is the only record that one was
lost — and the delivery log in the settings page is where the operator sees them.

**A rule has a pace** (`Route.Pace`, `pkg/notify/pace.go`, `design/alerts.md`): what an alert waits for before it leaves,
and how often a message may, one a device, one a kind of alert or one for everything, sooner once so many are in it,
the first at once or not. Only what is SENT is held: the journal has every event as it came. It is held in the outbox
(`pkg/storage/pace.go`), in states the dispatcher never reads — `waiting`, `held`, then `grouped` for a line of a message
that left and `dropped` with its reason — so that a window closed loses nothing, and decided in the transaction that
routes the event, the one the watermark covers. The first rule naming a destination decides, so an alert that must not
wait has a rule read before.

- **What cannot end does not wait.** `IncidentOf` says what does: an episode by its correlation ID, linkDown and linkUp
  by the interface they name (`params.ifIndex`, put there by `recordTrap`), and the pairs a rule writes. A link nobody
  can name waits for nothing, since the end of another would drop it.
- **An end drops what waits whatever it is sent to** (`incidentsEnded`): a rule asking for major alerts never matches the
  end, which is information. Two events a few milliseconds apart can be routed in the wrong order, so the router
  remembers the last end of each incident (`openIncidents.over`); looked for in the journal instead, when the wait was
  over, fifty alerts took 12 s against the fifty thousand events of a storm. A replay goes in the journal's order.
- **No address is written in the new columns**: a group and an incident are named by a hash, or a destination that masks
  addresses would find them in its own delivery.
- **A batch prepares its statements and writes its window once** (`pacing`): a storm is fifty events of one group, and
  this transaction holds the write lock against the trap listener's insert.
- **What is decided from what was read is decided alone** (`Storage.pace`): on SQLite a transaction takes the right to
  write as it begins, since one that reads first is refused at once when another wrote meanwhile, whatever
  `busy_timeout` says; on PostgreSQL it takes the watermark's row first.
- **A trap sent on is neither held nor gathered**: a manager waits for notifications, not for a list of them.
- **Handed to the service, what the window held is dropped there** (`ForgetHeld`): the copy the service took sends it.

`internal/engine/pacer.go` lets go of it, on a timer set by the database (`NextHold`). A gathered message is an event of
its own, `notify.KindDigest`, in the outbox alone: two hundred lines at most, twenty for syslog, the same alert said again
on one line. A body template that does not name `{{digest}}` was written for one alert, and SnmpLens's own body is sent
under its subject; a webhook whose template is the whole request keeps its shape and has the list in `{{summary}}`. The
end of an incident says when it began and how long it lasted, a linkUp included (`openIncidents`), and the mails of one
incident share a `References` header. The native window alone edits a pace (`rulepace.go`); the classic one saves the rule
it was given whole, so it keeps it.

Sinks may carry a **message template** (`pkg/notify/template.go`): `{{variable}}`, `{{variable|default}}` and
`{{#variable}}…{{/variable}}`, over a frozen vocabulary that `TemplateVariables()` also serves to the settings UI
so the two cannot drift. Deliberately NOT `text/template` — a fixed vocabulary can be listed, validated at save,
and cannot reach a field nobody chose to expose. Two rules carry the safety: substituted text is **never
re-scanned** (a trap OID reading `{{secret}}` comes out as those characters), and `RedactEvent` runs **before**
templating, because a template can name fields the built-in rendering never showed. An empty template falls back
to `renderDefault`, byte for byte.

Event text is not all ours: a trap arrives from the network unauthenticated and its trap-OID value reaches the
rendered body, so anything written into a protocol where a newline or a dot changes meaning is escaped.
Dot-stuffing (RFC5321 4.5.2) is **net/smtp's**: `client.Data()` returns a dataCloser wrapping textproto's
`DotWriter`. We only normalise line endings (`normaliseLines`) — doing it ourselves as well put two dots on the
wire and left one in the mailbox, so the dot tests drive a real connection, which is the only layer where the
property holds. `headerValue` escapes the raw mail headers, `foldAddressList` keeps `To:` inside the RFC 5322
998-octet line limit, and the RFC5424 header sanitiser does the syslog side. The mail subject relies on
`mime.QEncoding` encoding every byte below 0x20; that is standard library behaviour we depend on rather than
implement, so `injection_test.go` pins it. `capEncodedSubject` binary-searches the rune count rather than
stepping, because encoding is monotonic in runes kept and a stepping cut overshoots and is never walked back — a
non-ASCII subject over ~300 characters used to arrive as a bare ellipsis. Redaction is applied to the
event when the delivery is QUEUED, not only to the rendered text, because the webhook embeds the whole event as
JSON.

**The rules are tried without anything happening** (`internal/engine/trial.go`, `internal/native/ruletester.go`,
`design/rule-tester.md`): an alert made up or taken from the journal, what each rule makes of it, what each destination
would be sent. What explains and what decides are one thing: `conditions` in `route.go` is the table `Matches` and
`Unmet` both read, `Choose` is `ReadRules` with the rules that take it kept, and `whyNot` and `paceOf` are the router's
own, so a condition added to a rule is explained the day it is applied. A trial touches neither the journal, the outbox,
`openIncidents` nor `relayMemory`. **Whatever is sent to try something says it is a test** (`events.Event.Test`,
`testmark.go`), a destination's Test button included: `RenderTest` marks what is read and what a program reads, and a
webhook whose template is the whole request and shows the mark nowhere is refused (`ErrNoTestMark`), never sent without
it. Another manager is sent a trap of SnmpLens's own (`TestRelay`), never the one tried, which it would take for real.
Both calls are `remote.Host`'s and not bound: one sends a message whose text is the caller's.

**A trap destination sends on what was received** (`pkg/notify/trap.go`, `pkg/snmp/forward.go`,
`internal/engine/relay.go`), in v1, v2c or v3, as a trap or an INFORM, and nothing else: an event of SnmpLens's own has
no OID to go under, so a rule that says everything sends it only `CategoryTrap`. The journal's payload is written for
reading and loses the octets of a binary string, so it keeps them beside (`kept.go`), and the delivery's body is the
notification itself: no template and no redaction apply to this kind. `snmpTrapAddress.0` says which device it is from
(RFC 3584). **It must not go round**: never back to the address it came from or to SnmpLens's own listener, and one
notification — device, OID, uptime, varbinds — goes out once a minute (`relayMemory`), by event, since the same event
is routed again when its deliveries could not be written. In v3 a trap leaves under SnmpLens's own engine
(`SenderEngine`, the trap listener's ID), an INFORM under the receiver's. A v1 destination cannot carry a Counter64:
given up at once, in the delivery log. Only the native window edits one (`notifytrap.go`); the classic window lists it,
tests it and refuses to open it, because its editor's last branch would have saved it as an e-mail.

**A destination may run a program** (`pkg/notify/program.go`, `pkg/program`, `internal/engine/program.go`), the one kind
that can harm the machine, so its limits are the design. **Nothing of an alert is ever in the command line**: the path
and the arguments are the person's text, there is no shell, and what happened comes as JSON on the standard input
(`ProgramInput`: the event, a subject and a text, a trap's varbinds, the alerts a message gathers) and in the
`SNMPLENS_*` variables, taken from the template vocabulary. Whoever sends a trap chooses what some of them say, and a
`.bat` reads `%SNMPLENS_SUMMARY%` as if it had been typed there, so control characters go everywhere and on Windows the
characters `cmd.exe` gives a meaning to (`clean`). One runs at a time for a destination, stopped with everything it
started past its limit (30 s, 300 at most); a code other than 0 is a failure retried like any other, one that cannot run
is given up at once (`Permanent`), and what it printed, its last 4 KB, is kept with the delivery (`KeepOutput`), without
the terminal's colours.

**What decides that something is run is never the renderer**, which draws what devices send. `NotifySaveSink`, bound,
refuses the kind, and `NotifyTestSink` runs only the destination KEPT under that ID, and only if it is on; making,
changing and trying one are `remote.Host`'s, reached by the native window through `Lifecycle` (`notifyprogram.go`). A
backup is a file somebody else may have written, so it brings one back switched OFF, and says so, unless the very same
is there and on. **The system service runs only what an administrator put there** (`internal/sysvc/programs*.go`,
`engine.Programs`): its account holds every credential, and an operator is an ordinary user, so a path of their choice
would hand them that account. One folder, `/etc/snmplens/programs` or `%ProgramData%\SnmpLens\programs`, no link
followed, and nobody but root or the administrators able to write to the file or to any directory above it — asked
again at each run, since a file may change after its destination was saved. An interpreter does not belong there: the
arguments are the operator's. On Linux the program runs in the unit's own sandbox. `NotifyListSinks` says why one that
is on would not run (`Refused`, never stored). There is none in a Flatpak nor in the browser demo (`program.Supported`).

A sink has exactly one secret slot (`SinkConfig.Secret`, write-only), and each kind decides what it holds: the
SMTP password, the webhook bearer token, the mutual-TLS **client private key** for syslog, or, for a trap destination,
its community and passphrases together (`TrapSecret`), merged one by one so that typing one keeps the others. The matching
certificate is public and stays in the config.

Session credentials follow the same rule as sink credentials: `storage.SessionConn` holds only what is safe to read in a copied `monitoring.db`, and the community and v3 passphrases go to `pkg/secrets` under `SessionRef(id)`.


## Dashboard presets

A **preset** is a JSON file somebody else wrote, bound to one equipment when that equipment is added. It says
three things: what to poll (numeric OIDs), how often, and how to show it. The first is why the format is careful
at all — a preset makes this application emit SNMP traffic to the operator's own devices, at OIDs the preset
chose.

The answer to "how do we read a stranger's description safely" is not new here. `pkg/notify/template.go` faced it
for message templates and answered with a **frozen vocabulary** rather than a language, and `pkg/preset` does the
same: a preset PICKS a widget kind from a list the package owns and cannot describe one. `WidgetKinds()` serves
that list to the UI as **i18n key suffixes** (`preset.widget.<kind>`) rather than prose, the way
`notify.VariableDoc` does — and `frontend/tests/presetkeys.test.mjs` reads the Go source and requires `en.json`
to answer for every kind and every `errf` message, with the same placeholders the `Args` map supplies. Without it
a message Go emits and no locale defines renders as the literal string `preset.err.oidTooDeep` in a dialog, under
a field path, next to real sentences: svelte-i18n falls back silently.

**OIDs are numeric, never names.** A name would have to be resolved against the loaded MIBs to validate a FILE,
which would make what a preset polls depend on which MIBs happen to be loaded.

**A `table` is no walk of a conceptual table.** That is a WALK, and the poll path a preset feeds is GET-only —
`PollOIDs` → `snmp.GetMany` → `g.Get`, and a table's OID GET'd answers `noSuchObject`. What a table widget has is
COLUMNS, each an OID or a formula with `{#}` in it (`pkg/preset/table.go`), over lines settled BEFORE the first poll,
by hand (`rows`) or by one walk at bind time (see **Discovery** below): lines times columns GETs, so the cost is
known. The columns stay templates in the session's snapshot, a cell's reading being its column's with the line's
instance in it (`Column.Reading`), and a band is a column's, on every line. `grid` is the same want with one object:
one cell per OID, one label map — a switch's port panel.

**A kind the format did not have at first says which version it came with** (`WidgetDoc.since`), and a preset using
one declares it: a version that does not know the kind refuses the file with a sentence, where it would have drawn
nothing. The options need no version (see **How a widget is drawn**).

**The cost is stated over a DAY.** `MaxIntervalSec` is 86400, so an hourly base is integer-divided to zero for
every cadence past 3600 s — a third of the legal range reported "0 requests, 0 varbinds" on the one screen whose
job is to say what a preset will cost. There is no request count in `preset.Cost`: how many requests a round
takes depends on `snmp.MaxVarbindsPerGet`, which is `pkg/snmp`'s to know, so `internal/app/preset.go` computes it where
both packages are in scope.

**The bounds in `pkg/preset` are sanity bounds against a malformed file, not the guardrail.** Sixty OIDs against
a chassis on the same switch cost less than five over a satellite link, so no count predicts the cost. The
guardrail is the measured cycle time and lives in `pkg/monitor/overrun.go` — see below.

### The library, and what is allowed into it

Presets live in a **sibling** of `mibs/`, never inside it: `ListMibFiles` enumerates the MIB directory and feeds
what it finds to the MIB engine, so a JSON file in there would be loaded as a module and reported as a broken MIB.
`mib-backups/`, `mib-drafts/` and `mib-temp/` are siblings for the same reason.

`ImportPresetFiles` reads any absolute path the renderer names and `ReadPreset` hands back the content of
anything in the destination, so the two together are an **arbitrary-file-read primitive over the bridge** — the
same pair the MIB import gate is written about. The gate is POSITIVE rather than a blacklist: a file gets in only
if it parses as JSON and declares a `formatVersion`. A preset that fails VALIDATION still imports, with its
problem count, exactly as a MIB with a syntax error does — the error list with its field paths is what the
library is for, and you cannot fix a file you were not allowed to keep. What it cannot do is bind.

`ListPresets`, not `PresetList`: `tools/genbridge.mjs` gives anything matching `/^(List|Load|…)/` an empty ARRAY
as its screenshot fixture and everything else `null`, and `null` throws on the first `.map` in a generated file
nobody reads. For the same class of reason `Validate` returning `nil` on success is normalised to `[]` before it
crosses — otherwise the VALID path is the one that breaks.

### Discovery, and why the walk happens exactly once

The five presets that shipped first enumerated `…2.2.1.8.1` through `.24` BY HAND, and their descriptions said
"edit the instance numbers if yours does not index from 1". That is an admission rather than a note: a preset
written for a 24-port switch is a preset for exactly one shape of switch, and a library of those is not
shareable. So a widget may say WHERE its instances come from instead of listing them — `"discover": {"walk":
"1.3.6.1.2.1.2.2.1.2"}` — with `{#}` in its OIDs where the instance goes (`preset.InstancePlaceholder`).

**The walk happens at BIND TIME and nowhere else** (`internal/app/preset.go`, `discoverFor`). What is stored afterwards is
a plain preset with concrete OIDs, so the poll path stays GET-only, the cost is arithmetic before the first tick,
and `pkg/monitor`'s guardrail sees no difference at all — nothing about discovery survives into polling. One walk
per COLUMN, not per widget: a grid of port states and a chart of port counters both discover from ifDescr, and
that is one walk (`DiscoveryWalks` deduplicates).

**The walked column is the LABEL source as well as the instance source**, which is half of why it is worth its
round trip: walking ifDescr answers "which interfaces exist" and "what the equipment calls them" together, so a
discovered grid reads `Gi0/1` rather than `8`. That is `Widget.OIDLabels`, filled by `ExpandWidget`.

**A walk that fails refuses the bind.** An empty instance list expands every template to nothing, and the result
would be a session that looks bound, polls whatever scalars the preset also had, and draws empty widgets — which
is the one failure mode a monitoring tool must not have. The error names the column, because "bind failed" sends
the operator to read the preset when the problem is the community or an ACL.

**The expanded preset is validated AGAIN**, which is not belt-and-braces: the walk decides how many OIDs there
are, so a device with four hundred interfaces pushes a preset past a sanity bound its author never came close to.

**Two bounds meet on each widget and the SMALLER wins** (`discoverInstanceLimit`): the walk bound
(`MaxDiscoveredPerWidget`, 128, or the preset's own `max`), which stops a forty-thousand-row table from becoming
a dashboard; and the KIND's `MaxOIDs`, which is what the widget can actually draw. Discovering 128 states for a
grid that renders 96 is polling 32 readings nobody sees. The consequence worth knowing is that a chart is capped
at eight series by the colour plan, so a chart discovering an in and an out counter shows FOUR ports — a real
limitation, stated rather than worked around.

**`preset.Cost` is a CEILING once `Discovered` is non-zero**, and the settings screen says so
(`preset.costAtMost`). A figure presented as a count that is really an upper bound is worse than no figure.

Templates expand INSTANCE-MAJOR — every OID of instance 1, then every OID of instance 2 — which keeps a port's in
and out counters beside each other instead of interleaving twenty-four ins with twenty-four outs. Order is the
walk's, which is the agent's own order for the column: the order the ports are in on the device.

### The arrangement a preset asks for

Without a layout a preset describes what to poll and says nothing about where any of it goes, so every dashboard
is the same reflowed list of cards in declaration order. That is fine for four widgets and wrong for the thing a
preset is FOR: an author who knows the equipment knows the port wall belongs across the top and the two uplink
counters belong side by side under it, and had no way to say so.

A widget may carry `"layout": {"x": 0, "y": 1, "w": 6, "h": 2}` — zero-based cells of a **twelve-column** grid,
with spans for the width and the height. Twelve because it divides into halves, thirds and quarters, which is
what a dashboard is made of. Rows size themselves to their content, so `h` is a minimum rather than a pixel
count that a font size breaks. `h` defaults to 1: reading an omitted height as 0 would emit `span 0`, which is
invalid, and a browser answers an invalid span by dropping the whole declaration and auto-placing the widget
somewhere else entirely.

Deliberately NOT pixels and NOT a free canvas, for the reason the widget vocabulary is frozen: a coordinate
system a stranger's file can place things at exactly is one it can place things OUTSIDE, or on top of the
footnote that says where the data came from.

**Placement is per widget and optional.** A preset that places nothing keeps the arrangement it has always had —
switching every existing dashboard to a twelve-column grid to make room for a feature they do not use would
change what they look like for nothing. A preset that places SOME widgets lets the browser find room for the
rest, which is what an author hits the moment they add a widget to a laid-out preset; CSS grid's auto-placement
skips cells that are already claimed, so mixing the two cannot collide.

**Two things are refused, and both are silent otherwise.** `x + w` past the twelfth column: two legal numbers and
one widget hanging off the side, which a browser answers by growing an implicit thirteenth column so every row
below moves. And an OVERLAP: CSS grid stacks them, so the widget written second covers the one written first and
the dashboard is missing something that is right there in the file. The overlap is reported against the LATER
widget — the earlier one is where the author started, and blaming both says nothing about which to move.

**The panel places nothing inline.** `DashboardPanel.svelte` sets `--x`/`--w`/`--y`/`--h` and lets the stylesheet
do the placement, because an inline `grid-column` wins over every rule — including the media query that collapses
the dashboard to one column below 900 px, which would then silently keep its twelve columns at 320 px.
`frontend/tests/presetlayout.test.mjs` pins that, and pins the column count in its three places: `LayoutColumns`
validates against it, `presetLayout.js` converts coordinates with it, and the stylesheet draws it.

**Collapsed, the order is the author's**, top to bottom then left to right (`readingOrder`, applied as CSS
`order`). Falling back to declaration order is a different list whenever an author added a widget at the end and
placed it at the top — which is how a preset is ordinarily edited.

Every shipped preset arranges itself, and that is a test rather than a habit: these are the files somebody copies
to write their own, and the reflowing fallback looks identical to a layout that failed to load.

### How a widget is drawn, and setting one that is bound

`pkg/preset/view.go` is a frozen vocabulary beside the widget kinds: a size, a period, a chart's style, an order, the
statistics beside a figure, the colour of each state (`Widget.States`), a first level inside the band
(`Threshold.WarnMin`, `WarnMax`). An option on a kind that has no use for it is refused, as labels are. The first level
colours and never alerts: the incident is the band's, one per reading. None of it raises `formatVersion`, since a
version that does not know an option draws the widget as it did before; the classic window is one.

`MonitorSetBoard` writes a dashboard into the session's SNAPSHOT, never the file: its widgets, the values they compute,
its name and its cadence, put back into a preset and held to `preset.Validate` (`Board.Preset`, `preset.Unbind`), so
nothing can be made in the window that a file could not hold. What is polled follows the widgets and nothing restarts —
a restart throws away the samples every delta and rate is worked out from: `Scheduler.Change` hands the running session
what to ask from its next round and keeps the last samples of what is still polled; when only a limit moved it is
`SetThresholds`, which brings no round forward. An incident about a reading no
longer polled would stay open for ever, so it is closed as `threshold.unwatched`, never as back in range
(`Evaluator.Unwatch`). It is on `remote.Host` with `MonitorLoadSeries`: the native window's, and not bound.

`Widget.From` is what a widget was made of before it was expanded: its templates and the column its rows are found by,
`Chosen` when a person ticked them. It is what the editor opens again, and what "Save as a preset" writes, so that the
rows are found again on the next device; one read from a file is dropped, since it is the binding's to say. The retention deletes an ended session that holds no reading, but never one that is a dashboard: made in the
window, it is nowhere else.

### What the preset thinks is too much

`PresetBind` passed `nil` where the session's thresholds go, with a comment saying a preset describes what to
WATCH and that what counts as too much is the operator's judgement about their own network. That is true of a
percentage on a link the author has never seen and false of most of what a preset is written for: a UPS running
on anything but mains, a battery reporting low, a disk at 95%. Those are properties of the MIB, and the author
knows them better than whoever binds the file.

So a widget may carry `"threshold": {"min": 30, "max": 90, "forSeconds": 300}`, and binding MATERIALISES it into
the session's own threshold map — the same column `MonitorCreateSession` fills, read by the same evaluator.
Nothing new evaluates anything; a preset fills in a form the operator would otherwise fill in by hand and can
edit afterwards. The band is per WIDGET, not per OID, because that is what makes it writeable for a discovering
preset: "no port may be anything but up" is one statement about however many ports the walk turns up.

Three facts decide the shape, and all three are read out of the code rather than assumed.

**The evaluator compares the RAW reading.** `Sample.Value` is what was polled; `Rate` is derived for the chart
and the tile and is never evaluated. So a band on a counter is a band on a number that only goes up — it fires on
the first sample and never resolves. A `rate` widget SAYS its OID is a counter, so that one kind is refused
outright; a chart of counters cannot be detected and is left to the author.

**`alertEnabled` is not "notify", it is "evaluate at all".** `classify` returns nothing without it, in
`pkg/monitor/breach.go` and in `utils/thresholdAlerts.js` alike: no episode, no journal entry, nothing. The band
is still drawn on the chart as a reference line, and that is its whole effect. Since `encoding/json` decodes an
absent bool to false, a plain `bool` would make every threshold an author writes the obvious way INERT, with the
dashboard looking exactly as though it were armed. Hence `AlertEnabled *bool` and `Alerts()`: **absent means
yes**, and false has to be written on purpose.

**A reading can carry one band.** The session holds one map keyed by OID, so two widgets watching the same OID
with different bands is a question with no answer — the later one would win silently and the earlier widget would
be drawn under a rule not applied to it. Identical bands are one band and are fine; that is the ordinary case of
a tile and a chart showing the same reading.

`Cost` counts `Watched` and `Alerting`, and the settings screen states them before binding beside the request
count. That is the same gate the traffic goes through: an evaluated band raises an incident, which the operator's
own notification rules may route to a sink, so the file reaching outside the machine is said out loud first.

The shipped presets that show an interface's state or its counters deliberately watch nothing. `ifOperStatus` looks
like the obvious candidate and is the wrong one: most ports of a real access switch are legitimately down, so a band
there opens an episode per unused port the moment the preset is bound — and a counter only goes up. Those that compute a
share watch it (see **Computed values**), and those of format 3 the states a device itself calls wrong (`Threshold.Is`).

### Computed values

A **computed value** is a formula over readings of ONE device (`pkg/calc`): numbers, `+ - * /`, brackets, OIDs,
`rate`, `delta`, `max`, `mean` and `pow10`, and nothing else, because a preset somebody else wrote may hold one. It is
bounded by its length and by what it reads (`calc.MaxLen`, `calc.MaxOIDs`). A percentage of a link's speed is the case it exists for: every counter was
drawn raw, and a band on one never resolved.

**It is worked out in Go, on the poll clock** (`pkg/monitor/calc.go`), and stored as a reading under a key of its own,
`calc:<hash of the formula>[.<instance>]`, which stands wherever a reading's OID does: samples, thresholds, charts,
CSV, the agent's `session_data`. Worked out in a window it would stop being watched when the window closes. What a
formula reads is polled and neither stored nor shown unless it is asked for itself (`Session.OIDs`; `Series` adds the computed values). `rate` and `delta` are the corrected ones, so a wrap or a restart reads as it does
everywhere. Its samples are `Derived` and never count for reachability: a division by a speed of zero is not a device
that stopped answering, and `calc.Unavailable` tells "the device has no such value" from "it could not be read". A
value there is none of yet, the first round of a rate, stores nothing.

In a preset a widget lists `calcs` (`{name, formula}`, the unit being the widget's) beside its OIDs or instead of
them, on `value`, `chart` and `grid`, with `{#}` where the instance goes. **A preset that has one declares
`formatVersion` 2** (3 for `mean`, `pow10` and `max` of other than two): a version that does not know the field would ignore it and draw the raw counters under a title
that says percent, where a format it does not know is refused with a sentence. `Cost` counts every OID a formula
reads.

A key says nothing to a person, so an event carries the value's name, and the windows show the name with the formula
by its objects' names. The name is looked up in ITS session (`internal/native/calcs.go`): one formula may be called
two things in two sessions. In the native window a person picks what to compute from a list and names
the objects (`calcdialog.go`), which `calc.Resolve` turns into OIDs once: a session needs no MIB to go on. The classic
window draws computed values and has nothing to write one with.

The marker saying that the example presets were extracted lists them since these: a new example reaches an existing
installation, and one its owner deleted does not come back.

### The map, and why it is not SVG

The want is Zabbix's: a picture of the rack or of the site, with the ports and the links on it coloured by what
they are actually doing. SVG is the obvious answer and it is a script-execution vector — an `<svg>` carries
`<script>`, event-handler attributes, `<foreignObject>` and external references, and sanitising it means shipping
a sanitiser that has to be right forever against a format designed to be extensible. A preset is a file somebody
else wrote and this application renders it in a WebView with a bridge to the operating system on the other side.

So the same answer `pkg/notify/template.go` gave for message templates: a **frozen vocabulary**. Four shapes —
`rect`, `line`, `label`, `dot` — placed in PERCENTAGES of the widget's own box (`pkg/preset/map.go`). A preset
picks from that list, cannot describe a shape, and there is no path by which what it writes becomes markup. The
lines are drawn as an `<svg>` that `MapTile.svelte` writes, from numbers Go has already bounded.

`Map.Aspect` is the drawing's width over its height, and it is not decoration: the shapes are percentages of the
BOX, so the box's shape decides what the drawing looks like. A rack front panel is about eight to one and a site
plan about four to three, and neither survives being given the other's frame.

A shape may bind only to one of its own WIDGET's OIDs. Without that a map could name any OID it liked and this
application would look it up against a session that never polls it: a shape permanently grey, with the preset
looking correct and the cost screen never mentioning the reading it appears to show.

**The background is the operator's, never the preset's.** A preset names a FILE NAME; the file is resolved inside
a sibling `assets/` directory (`internal/app/assets.go`) and nowhere else. A preset carrying image bytes would be an
arbitrary blob this application decodes, and one carrying a PATH would be an arbitrary-file-read primitive over
the bridge — the pair the preset import gate is written about. `pkg/imagegate` is the gate, and it is a DECODE:
a file gets in only if the standard library reads it as PNG, JPEG or GIF and its dimensions are sane, with the
four things people download by mistake named rather than reported as "unknown format". `image.DecodeConfig` reads
the header only, which is what makes refusing a decompression bomb cheap — both bounds are needed, since 30000x4
passes an area check and 8000x8000 passes a per-side one. The media type served is what the DECODER said, so the
browser is never asked to sniff a data URI.

### Two rendering rules the captures found

Both were green in every test and wrong on screen, which is why the dashboard work is photographed rather than
reasoned about.

**A class attribute that is ONLY an expression replaces Svelte's scoping class.** `class={kindOf(...)}` on the
map's `<line>` compiled to a bare element, and the emitted selector is `line:where(.svelte-xxx)` — so it matched
nothing and every link was drawn with no stroke at all. `class="link {kindOf(...)}"`, with a static part, passes
the scope through. Measured in the capture: 577 pixels of stroke with a literal colour, zero with the class
missing.

**`--bg-primary`, `--bg-secondary`, `--bg-tertiary`, `--text-primary` and `--text-secondary` are defined
nowhere**, and six components were reading them. An unresolvable `var()` is invalid at computed-value time, so
the property takes its INHERITED value: a `color` inherits the text around it and a `background-color` stays
transparent, which is close enough to the intent that nobody looks twice. It stopped being cosmetic on `stroke`,
whose inherited value is `none`. The real names are in `style.css` (`--bg-color`, `--bg-light-color`,
`--bg-lighter-color`, `--text-color`, `--text-muted`), and `frontend/tests/themevars.test.mjs` now fails on a
property nothing defines — a `var()` WITH a fallback is a component saying "this may not exist" and is allowed.

### Binding, and the snapshot rule

`PresetBind` creates **one session per target**, never one session across several: the cost was stated per
equipment, the credentials are per equipment, and the overrun guardrail is per session, so one slow device must
not back off the healthy ones with it. The connection comes from that target's EFFECTIVE settings
(`getEffectiveSettings`) — its credential profile, its overrides or the defaults — never the global ones.
`startPolling` follows the same rule for a session over several equipments by splitting it, one session per
set of identifiers (see **Credential profiles**).

What to poll is **materialised into the session's own columns** (`oid`, `interval_ms`), which is what `specFor`
reads; the poll clock never opens the snapshot. A session whose layout cannot be decoded keeps polling and loses
only its dashboard — the other way round it would keep its dashboard and poll nothing, which looks correct and is
not.

`storage.SessionPreset` is a **SNAPSHOT, not a reference**. Editing a preset afterwards changes nothing already
bound, deleting it stops nothing, and rebinding is how an edit is adopted. The dashboard says so in a footnote,
because the opposite is what a reader assumes. This is `notify_outbox`'s rule — self-contained, never joining
back to what produced it — applied to the other place a stranger's file reaches durable state.

**A column is there or the database is not opened** (`pkg/storage/schema.go`). Up to v1.16.0 one that could not be added
was logged and gone without, and `data_points` never got its `oid` in a database made before v1.5.0: SQLite adds no
column of that name to a table that is there, `oid` being another name of a row's number, and no reading was written any
more. A step is applied whole or the start says why, and
`TestADatabaseOfAnyReleasedVersionIsBroughtUpToDate` takes the tables of every released shape
(`testdata/released/`) to today's.

### The guardrail (`pkg/monitor/overrun.go`)

A session that cannot finish a round inside its own period is not polling at the period it promises: Go's ticker
COALESCES the ticks it missed, so the loop is never idle — it finishes a round and the next is already due. The
device is asked continuously and nothing says a word.

Three rules carry it, and each is a defect in the version without it:

- **The measurement is the CYCLE**, end to end (fetch, persist, evaluate, emit), not any count declared in a file.
- **A cycle spent waiting for a device that is down is not evidence of load.** Measured against a silent agent:
  30 OIDs cost 4.0 s and 60 cost 8.0 s at the default two-second timeout with one retry — past any cadence a
  preset may declare. Backing off there would slow reachability detection at the exact moment monitoring matters,
  so a round where half the readings or more are ERRORS counts neither way. An error, not a nil value: a string
  OID answers with no number and no error at all.
- **Recovery is judged against the REQUESTED interval, never the effective one.** Once backed off every cycle
  fits the widened period trivially; judging against it recovers on the next round, overruns again, and flaps
  forever at one report per tick. Hysteresis is the other half.

The default is to widen to twice the cycle, capped at eight times the interval, and to report the edge ONCE per
episode — the same edge-triggering the pool-contention sampler in `internal/engine/router.go` uses. `MonitorAcceptSlow` is
the operator saying "keep the cadence I chose": it reaches the RUNNING session rather than restarting it, because
a restart throws away the samples every delta and rate is derived from. It is deliberately not persisted.

The poll's context now reaches the wire (`snmp.GetMany` takes one and checks it between chunks, and sets gosnmp's
own `Context`). Measured: 90 OIDs against a silent device took **12.0 s** to stop and now returns in **1.0 s**,
bounded by one request timeout. That fix creates a defect of its own, fixed with it: what a cancelled round
returns is one error per OID, and persisting those breaks every series while the evaluator reads them as a device
that stopped answering — pressing Stop would have raised an unreachability alert on a healthy switch. A cancelled
round is not a measurement and is not stored.

### The dashboard tab

`DashboardPanel.svelte` draws the SNAPSHOT the session carries, never the file. Its state lives in
`stores/dashboardStore.js` and not in the component, because `{#if activeTab === …}` destroys the panel on every
tab switch — the same shell `mibEditorStore` exists because of.

This is the classic window's, which draws the first six kinds and says of the others that the other window draws them
(`NATIVE_ONLY`). Three of the six are drawn by what already existed (`MetricTiles` for `value` and `rate`,
`MonitorChart` for `chart`, one sync group per session). `StatusTile` is the one new renderer, and it takes the label map from
the PRESET rather than from the MIB tree: it names the states in the author's words and works on a device whose
MIB is not loaded. A cell shows the INSTANCE, because the name is identical on every cell of a grid by
construction and was the part that survived the ellipsis. A kind this version cannot draw is SAID rather than
skipped, and `frontend/tests/dashboard.test.mjs` reads the kinds out of `pkg/preset` and requires the dispatch to
name every one — that failure has no other symptom at all.

**Several equipments are drawn together, and binding is unchanged.** `PresetBind` still creates one session per
target — the cost is per equipment, the credentials are per equipment, the overrun guardrail is per session — and
`utils/dashboardGroup.js` is a VIEW over several of them: the picker offers the group, `mergeGroup` builds one
pseudo-session in the shape every renderer already takes, and nothing about polling knows.

What may be merged is the interesting rule. The file NAME is not enough, because the snapshot rule means a
session carries the preset as it was when IT was bound: a file edited between two binds leaves two sessions
naming one file and drawing different things. The key is the file plus a signature of the widget vocabulary —
kinds, titles, units, label maps, bands, placement — and deliberately NOT the OIDs, because two switches bound
from one file having different OIDs is the case discovery exists for. A widget's OIDs are then UNIONED across the
group; a reading a given equipment does not have simply has no points, which is the shape the renderers already
handle for an OID whose first sample has not landed.

`StatusTile` is the one renderer that had to change, and it is a correctness fix rather than presentation: a cell
is one OID, and every switch bound from one preset answers `1.3.6.1.2.1.2.2.1.8.1`. Keyed by OID alone the wall
showed whichever equipment answered most recently, in one cell, with nothing saying so. `statusBlocks` splits by
target — and scopes to the WIDGET's own OIDs first, which a capture caught and the tests did not: `points` is the
whole session's results, so an equipment that had answered the uptime scalar and none of the ports counted as
"has answered", had its wall filtered down to nothing, and drew an empty card beside a full one.

`preset.Match` had no data source until `IdentifyDevice`: nothing in the application read `sysObjectID`. It
matches on that and not on `sysDescr`, which is prose that differs between two firmware revisions of the same
switch. Matching ORDERS the library and never filters it — `Match` is advice to the person binding, and hiding
the rest would turn advice into a decision. `preset.MatchDepth` compares arc by arc, never as text:
`1.3.6.1.4.1.9` is Cisco and `1.3.6.1.4.1.911` is somebody else, and `strings.HasPrefix` says they are the same
vendor.


## Releases

Tagging `v*` triggers `.github/workflows/release.yml`, which builds all three platforms and produces: Windows portable zip + NSIS installer (`build/windows/installer/project.nsi`, version string substituted at build time), macOS `.zip` + `.dmg`, Linux `.tar.gz` + `.deb` + `.rpm` + `.flatpak`, and the server alone for Linux on amd64 and arm64 (`SnmpLens-linux-<arch>-server.tar.gz`, one static binary made with `-tags serveronly`), its image for `docker load`, and all of it in one signed file for where there is no Internet (`SnmpLens-offline.tar.gz`). How a server and its windows are updated has a file of its own, `.claude/rules/updates.md`. To cut one, use the `release` skill (`.claude/skills/release`). Started by hand (`gh workflow run release.yml --ref
main -f version=vX.Y.Z`), the same workflow is a DRY RUN: every package built and checked against what the release
publishes (`internal/app/release_test.go` holds the two lists together), the manifest made unsigned, nothing signed,
attested or published, and the packages kept as the run's artifacts — the `release` job runs on a tag's push alone. `updater-key-check.yml`, run by hand, checks that a key staged for rotation is one the shipped binaries would accept.

**The `.rpm` is the `.deb`'s files** (`build/linux/snmplens.spec`, fed the `deb-pkg` tree), at the same paths, so
the system service accepts it as it does the `.deb`. It declares no package names: rpm requires the binary's
sonames, which Fedora and openSUSE both resolve where their package names differ. The two install the same path,
so the updater tells them apart by dpkg's file list (`pkg/updater/apply_linux.go`), or an rpm system is sent the
`.deb`. The `.rpm` is offered only where rpm keeps a database, and only once pacman has been asked: taken for the
`.rpm` by elimination, an Arch system was sent it.

**The `.flatpak` is the same binary in the GNOME runtime** (`build/linux/flatpak/`, app ID
`com.snmplens.SnmpLens`, the domain Flathub verifies), which carries the WebKitGTK 4.1 it links against. Three
things are different inside the sandbox, each through `pkg/flatpak`: the updater sends the user to the next
`.flatpak` (`/app` is read-only); autostart asks the Background portal, because the sandbox's `$XDG_CONFIG_HOME`
is under `~/.var/app` where no desktop looks, and reads back the entry the portal wrote on the host; the system
service is unsupported, so the settings hide it. The manifest's `--own-name` must be the name Wails really asks
for, `org.wails_app_<UniqueId with dots as underscores>.SingleInstance`: refused, Wails continues as a first
instance without a word and a second launch is a second engine. Flathub builds from source with a manifest of its
own; the app ID, the permissions and the installed files are what it must keep, and it sets the `Channel` below.

Five things about that workflow are security properties rather than packaging, and each answers a different
question.

**It restores no cache.** A tag's run restores what runs on `main` saved, and any code a CI job runs there can
write those entries — Go's build cache and its extracted modules are trusted without being checked again. The
release job compiled and ran the signer with the key in its environment on a Go cache CI had written. Every
`setup-go` here says `cache: false` and `setup-node` `package-manager-cache: false`, and the Linux build names
`ubuntu-24.04`, the image CI tests on: `ubuntu-latest` moved to 26.04 and linked the release against a newer glibc
than any tested build.

**The build jobs cannot write to the repository.** `permissions: contents: read` at the workflow level;
`contents: write` is granted to the `release` job alone. The three build jobs run npm packages, Go modules and
the Wails CLI — third-party code — and a compromised one of those must not be able to rewrite the repository or
tamper with an existing release.

**Signing is required, not best-effort.** `tools/updatersign` prints a notice and exits 0 when
`UPDATER_PRIVATE_KEY` is absent, which is right for a local build and wrong in the workflow: a key that quietly
failed to reach the runner would publish an unsigned release, and the app — which has a public key embedded and
therefore ENFORCES the signature — would refuse every update from it. A broken release nobody notices until
someone tries to update. The step fails on an empty secret and asserts the `.sig` is non-empty.

**The manifest is bound to its tag.** Its first line is `version v1.2.3`, and `checkManifestVersion` in
`pkg/updater` refuses one naming a different release. The signature answers "did we sign this?" and nothing
else — an OLD manifest satisfies it just as well, so anyone able to serve what the app fetches could hand back a
previous release's manifest and binaries and have every check pass while an older, possibly vulnerable, version
is installed. A manifest with no version line is REFUSED rather than tolerated, because tolerating it is the
replay.

**Provenance is attested** (`actions/attest-build-provenance`), which answers what the Ed25519 signature cannot:
that these exact bytes were built from this repository by this workflow, rather than signed by whoever holds the
release key. Verifiable without trusting anything here:
`gh attestation verify SnmpLens-windows-amd64.exe --repo SnmpLens/SnmpLens`.

**The installer knows the service** (`build/windows/installer/project.nsi`). An all-users install (Program Files,
through UAC) may run SnmpLens as a Windows service: a checkbox, or `/ALLUSERS /SERVICE` silently, runs
`SnmpLens.exe service install --operator-self`, so the service starts on the defaults — empty, until Settings ›
Service hands it the window's supervision (`SystemServiceHandOver`, offered while the window drives a service that
holds nothing and its own directory holds something; a service database holding nothing is replaced, one holding
anything is kept) — and the account that approved the prompt may drive it. An update stops a running service BEFORE
touching the files (it runs the same executable, and killing it would only have the service manager start it again
over them) and starts it again after; an existing all-users copy is updated where it is, the mode page preselecting
it. The uninstaller of an all-users copy elevates itself, removes the service with the executable that knows how,
and deletes its data only if asked. The script is UTF-8 WITH a byte order mark — without one makensis reads it in the
ANSI code page and garbles the localised pages — so the release DEFINES the version (`makensis
/DINFO_PRODUCTVERSION=…`) instead of rewriting the script with `Set-Content`, which dropped the mark.
`internal/app/installer_test.go` holds the mark, the service's name, and every `service` command and flag the script
passes to ones the command line reads. The updater runs the installer only when the RUNNING executable is under a
registered install location (`installedAt`): a portable copy beside an installation replaces itself instead of
running the installer against the copy the service runs.

**An update quits for real, and the copy it starts waits.** The runtime's `Quit` goes through `OnBeforeClose`, which
hides the window to the tray in background mode: the update hid the window and left the process holding the
executable. It now quits through `App.QuitApp` (`updater.SetQuit`). A self-replace relaunches with `--after-update
<pid>`, and `cli.Run` waits for that process before the window opens (`updater.WaitForExit`): the single-instance lock
is held until the old copy exits, and the new one, given 300 ms, handed over to it and vanished. Both fixes take effect
from the version AFTER the one that carries them — an update is run by the copy being replaced. The finish page starts
the application through Explorer after an all-users install (`LaunchApp`), never elevated. On Linux the `.deb`
restarts the service on upgrade, and the server with it (`postinst`, `try-restart`), and stops and disables both on
removal (`prerm`); a window
the service refuses for its version is offered "update the service", which re-points it at this copy and hands
nothing over.

**The cases between copies.** The installer asks for its language (MUI_LANGDLL_DISPLAY), hands it to the elevated copy
it relaunches (`/LANG=`) and remembers it for the uninstaller; every text of its own pages is a LangString in the five
languages, which `installer_test.go` holds — they were English beside localised MUI pages. It is a 32-bit program, so
it says `SetRegView 64`: earlier installers wrote the all-users entry under WOW6432Node, where the 64-bit updater never
saw it; that entry is read from both views and moved, and the updater reads both too. A new all-users copy goes to
the 64-bit Program Files; an existing one is updated where it is, silently too (an unelevated `/S` asks for the rights
and relaunches). Installing for all users REPLACES the current user's copy (`/REPLACEUSER=`, honoured only when the
elevated copy reads the same HKCU): its files, Start menu entries, desktop shortcut and uninstall key go — the
all-users shortcut takes the place of its own, which recreated beside it made two icons — its start at sign-in points to
the new copy, and the settings and history, which are the user's whichever copy runs, stay. Start at sign-in is the
current user's QUOTED entry, as `pkg/autostart` writes it: the installer used to write an unquoted, machine-wide one in
all-users mode, in the 32-bit view, which the application's own toggle could neither see nor remove. That entry is
read in both views to tick the box, or an update from an all-users copy dropped start at sign-in.

**A copy a package manager owns is never updated behind its back** (`pkg/updater/managed.go`, `applyManaged`). Replaced
in place, it runs the new version while the manager's record names the old one, and the manager's next upgrade works
from that — or, under `/usr`, the replace fails on root's files. The check still announces the release; the banner
offers no install button and says what updates the copy instead (`UpdateInfo.Managed`, `Manager`, `Package`,
`UpdateCommand`; `utils/updateManager.js`), and `DownloadAndApply` refuses. Each platform's `target()` finds it, each
rule a pure function tested beside it: on Windows Scoop (the executable's directory holds `scoop-manifest.json` and
`scoop-install.json`, or `manifest.json` and `install.json` before; the command names the app's directory, with
`-g` under the global root) and Chocolatey (`%ChocolateyInstall%\lib\snmplens`, and the copy under Chocolatey's root
or the installed one), both before the installer, since a package may install by running it; on Linux the `.deb`
first, then a pacman package listing the executable (`/var/lib/pacman/local/*snmplens*/files`: the AUR's in
`/usr/bin`), then the `.rpm` where rpm keeps a database, then anything else under `/usr` or in a directory this user
cannot write (`access(2)`), managed by an unnamed package manager; on macOS a bundle in an Applications folder while
`Caskroom/snmplens` exists under a Homebrew prefix. winget installs the NSIS installer, which keeps the entry winget
reads, so it stays `applyInstaller`; a Flatpak with no `Channel` is SnmpLens's own bundle and is still sent to it.

**`Channel` is the one thing a downstream packager must set** — a build from source that something else updates:
`-ldflags "-X SnmpLens/pkg/updater.Channel=flathub"`. Non-empty, it wins over every detection: Flathub's copy is a
Flatpak like the release's bundle, and found at runtime it would be sent to that bundle, another origin installed over
the store's. `flathub`, `scoop`, `choco` and `brew` get their command; any other value (`nixpkgs`, a distribution's
name) is shown as written, as what updates the copy. A prebuilt package (the AUR's, Scoop's) cannot set it and is
found on disk instead.

**Updating is tested against the latest release** (`.github/workflows/upgrade.yml`, `tools/upgradetest/upgrade.ps1`,
on pull requests that touch the installer, the updater, the service or the release workflow). On a fresh Windows
runner the latest published release is installed by its OWN installer, its updater's decision is computed by its OWN
code (`target()` compiled from its tag and run from where it is installed, since `os.Executable` is part of what it
reads — `plan()` for a source that has `managed.go`), then this branch's installer is run as that updater runs it —
no arguments, the old copy still running — and driven page by page through the window messages a click sends
(`WM_COMMAND`, not `BM_CLICK`, which goes through the mouse and fails once the dialog is not the active window).
Four scenarios: all users with the service, for this user, for this user then all users, a portable copy alone and
beside an installation. What it checks afterwards is the state a person would find: one copy, the new one, where it
should be, registered in the 64-bit view, start at sign-in kept and quoted, one desktop icon, the service running
this copy under its own account and alone on port 162, the window started at the shell's elevation, and what the
NEXT update will decide from there. Its first runs found the two defects above. On the runner Explorer itself runs
elevated, so "never elevated" is checked as "like the shell" there.

**A window beside a service it may not drive supervises nothing** (`ownsSupervision`). A portable copy of another
version, an account that is not an operator, a pipe answered by something else: the window used to run its own
supervision there, polling every session a second time, sending every alert twice and fighting the service for port
162. It now opens its own history without starting it (`idle`, said in the settings and in its journal), and starts it
once the service stops. A copy that predates the service cannot be held to that, so the sessions a window hands over
are marked stopped in its own directory (`engine.StopSessionsAt`) — unless the service kept a history of its own and
took none of them.

## The project site (`docs/`)

Hand-written static HTML served by GitHub Pages from `main` + `/docs`. No generator and no
build step for the pages themselves; six commands generate what they show, and the first four
drive the REAL application rather than a mock-up, because a picture drawn separately drifts
from the product the first time anything changes.

```bash
node tools/screenshots.mjs          # 46 stills (23 scenes x dark/light) + their WebP
node tools/record.mjs               # 8 clips (4 x dark/light), MP4
node tools/demo.mjs                 # the classic window's demo, into docs/demo/
node tools/nativedemo.mjs           # the application in WebAssembly, into docs/native-demo/
node tools/changelog-snapshot.mjs   # bake the release list into changelog.html
node tools/doctoc.mjs               # the documentation menu on every page, from one list
```

The first three use `frontend/screenshots/bridge/`, a stubbed Wails bridge generated by
`tools/genbridge.mjs` from `tools/screenshot-spec.json`; a fresh checkout has none, so
`node tools/genbridge.mjs tools/screenshot-spec.json` comes first. Three answer sources, in order: a
scene override, a computed answer in `dynamic.js`, the static fixture — and a computed
answer returning `undefined` means "no opinion" and falls through, which is how a resolver
that knows some OIDs declines the rest. Arguments ARE forwarded: they were not, and
`GetOidDetails` answered the same fixture to all six varbinds of a trap, putting `linkDown`
in the Name column beside six plainly different OIDs. A scene override may answer by its first
argument, `{ byFirstArgument: {…}, otherwise }` — a table and never a function, since the
scenes reach the page as JSON — which is how the Library's scene describes the module clicked.
The Library's fixtures are one module, `screenshots/library.js`: the scenes pin the pages their stills
need, and `dynamic.js` searches the same rows the way Go does for every scene that pins nothing — the
browser demo's Library lists, filters, finds an OID's modules and describes the one clicked.

`frontend/screenshots/scenes.js` is the catalogue: each entry is declared once and emitted
twice, dark and light. A scene may seed localStorage, override bindings, declare per-binding
`latency` (invisible to a still under virtual time; the only way a clip can film an in-flight
state), script `events`, declare a repeating `feed` (`bridge/feed.js` — what makes the
monitoring charts move), and `act` on the interface by label, CSS selector (`sel:`), typed
text (`type:`) or shortcut (`key:`). Anonymous Mode CANNOT be seeded — `settingsStore.js`
forces it off on load, deliberately — so its scene presses Ctrl+Shift+A.

Two harness rules that were bugs first. The capture waits on the FILE, not the process:
headless Chrome writes the screenshot and then, about one run in three, does not exit. And
it deletes the previous file before launching, because "wait for a file at a stable size"
is satisfied instantly by last run's file — a re-run then reported success and changed
nothing.

`tools/record.mjs` drives Chrome over the DevTools protocol (Node 22's global WebSocket, no
dependency). No `--virtual-time-budget`: it would spend the animation before the first frame.
Frames arrive only on CHANGE, so they are resampled onto a fixed grid, and the grid runs to
the moment the camera stopped rather than to the last frame — otherwise the tail held on the
end state, which is what makes a loop readable, is thrown away. H.264 only and no GIF, both
measured: on flat interface text x264 at crf 24 gave 164 KB where VP9 needed crf 48 to match
the size and 256 KB to match the quality. `--gif` remains for a README, which cannot autoplay
a video.

`tools/editorcheck.mjs` uses the same bundle for a CHECK rather than a picture: it loads the scene
`check-mib-editor-geometry` (`checkScenes` in `scenes.js`, never captured) in Chrome over the DevTools
protocol and, for every problem the scene's MIB carries (`geometryMib`), checks that CodeMirror underlines exactly
its word, at the line the gutter numbers and the column the line's own text gives, on screen — at the top and
after scrolling to the bottom, with tabs, accented and CJK characters before the words. CI runs it. What it guards
now is the line-and-column-to-offset conversion; the hand-made surface before CodeMirror had been 8 px off, gone
after a screen of scrolling and drifting by a mismeasured character width, and all three passed every other test.

`docs/demo/` is the same bundle again, built by `vite.demo.config.js`, and it is committed
because Pages serves what is in the repository. What differs from the screenshot build is in
`screenshots/demo.js`: it seeds WITHOUT `localStorage.clear()` — the demo shares an origin
with the site, so clearing would throw away the visitor's theme choice — it does not pin the
language, it adopts the site's theme on first run, and it sets `__SNMPLENS_DEMO__`. That flag
is what makes the bridge REFUSE the calls that reach for the operating system (autostart, the
service, the updater, file dialogs, writing a MIB, a real test notification) instead of
answering "ok" to a request to install something. `OpenURL` is the one native call with a real
browser equivalent, so it gets one. The simulator's lists are the exception to the generated
fixtures, which answer a `List…` with an empty array and left its dialog with no model and no
device: `screenshots/demoBindings.js` answers them with the catalogue and the bench of the
scenes that photograph it. What a device does — starting, stopping, saving, the preview — is
refused, and `tests/simulator.test.mjs` requires every simulator binding to be answered or
refused, and the scenes' catalogue to be Go's, model for model.

**`docs/native-demo/` is the application itself, compiled to WebAssembly** (`design/wasm-demo.md`), and what
`demo.html` frames first, the classic window at `#classic`. `main_js.go` runs `internal/app`, the engine and
`internal/native` as the desktop does, over what a page has: SQLite's own WebAssembly build under a `database/sql`
driver (`pkg/database/sqlite_js.go`), an in-memory file system (`tools/nativedemo/memfs.js`), Go's in-memory network,
on which the simulated devices answer the real client; what reaches the system is `!js` with a js file beside it.
What it opens on is `internal/demo`'s bench, made through the application's own calls and tested whole on the
desktop. Go 1.26 breaks it: on Wasm a nil interface hashes to an untrimmed 64-bit seed, and `m[nil]` in a `map[any]`
of more than 896 entries reads past the map's directory — which Gio does on every frame of a window with that many
handlers (golang/go#83042, fixed for Go 1.28). `tools/nativedemo.mjs` builds with a copy of the toolchain carrying
the fix's two lines until the toolchain `go.mod` names has it. The module is
22 MB gzipped and reproducible — built without the commit stamped in, a function of the sources alone — named by its
checksum; each regeneration that changed Go adds that to the history, so it is
regenerated at a release, not per commit. CI builds it, opens every tab in Chrome (`--check`), and runs
`pkg/storage`'s and `internal/engine`'s tests under the browser's runtime (`tools/nativedemo/gotest.mjs`). What a
visitor changes is kept (`design/wasm-demo.md`, What it keeps): `memfs.js` writes the files under the home directory to
IndexedDB a file at a time as they change and puts them back before Go starts, the database is written back into its
file within five seconds (`sqlite_js.go`), one tab keeps at a time (Web Locks), the bench is made on the first visit
only (`demo.Seed`) and comes back up as a desktop's does at its next start, and `demo.html`'s Start over forgets it. A
dialog that opens files is the browser's picker; one that saves answers a file under `/tmp/Downloads/`, which
`memfs.js` downloads when it is closed. Its
Internet is the page's `fetch`: the MIB fetch works once the page leaves the User-Agent to the browser
(`pkg/mibfetch/request_js.go`: set, it costs a preflight raw.githubusercontent.com refuses), and the index's release
files, which GitHub's storage serves to no other origin, are read from their copy on mib-index's Pages
(`pkg/mibindex/release_js.go`). CodeQL
leaves the folder out (`codeql.yml`'s `paths-ignore`): what is ours there is a copy of `tools/nativedemo/`, analysed
where it is written, and the rest is SQLite's and Go's as they ship it.

The captured PNGs are intermediates and are NOT committed: the pages serve WebP at two widths
(`tools/webp.mjs`, `-preset text` because the photo presets smear the 1 px stems of a 12 px
monospace font). The exceptions are the logo and the 1200x630 social card, since card
renderers crop 1.6:1 from the middle — on these images, the middle of a table.

The documentation menu (`<nav class="toc">`, the left column, folded into one line at the top on a phone) is
written by `tools/doctoc.mjs`: the groups and pages are listed there once, and a page's own sections come from its
`<section id>` and `<h2 id>` headings, `data-toc` giving a shorter label. Add a documentation page to that list and
to the hub's index (`documentation.html`, which the check holds to the same groups and order), then run it.

**These pages are the documentation inside SnmpLens too** (F1, a window of its own): `.claude/rules/documentation.md` says
what a page says to it, how one documents what is not released yet, and that every tab, tool and setting has its section.

## .gitignore notes

`frontend/wailsjs/` (regenerated), `frontend/dist/` (embedded at build), `frontend/screenshots/dist/` and the generated `bridge/App.js`/`bridge/runtime.js`, `docs/assets/img/*.png` (intermediates — the WebP beside them is what the site serves), `build/bin/`, and `*.mib` (proprietary vendor MIBs are not committed — the bundled standard MIBs in `mibs/` are extension-less files like `SNMPv2-SMI`) are all ignored.
