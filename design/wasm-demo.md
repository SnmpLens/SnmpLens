# The browser demo in WebAssembly

The site's first demo (`docs/demo/`, built by `tools/demo.mjs`) is the Svelte interface with its bridge replaced by
fixtures. Since the native window became the default (`design/native-ui.md`, step 6b), it shows the window SnmpLens
no longer opens first, and step 7 removes the interface it is made of. This is the native window itself, compiled to
WebAssembly, in the visitor's browser: `docs/native-demo/`, built by `tools/nativedemo.mjs`, and what `docs/demo.html`
frames first, with the classic window a click away (`#classic`).

## What it is

**The whole application, not a window over a stand-in.** `GOOS=js GOARCH=wasm` builds the root package from
`main_js.go`: `internal/app`, the engine, the remote layer and `internal/native` as the desktop runs them, given what
stands in for the operating system in a page.

| What the desktop has | What the page gives it |
| --- | --- |
| SQLite (modernc) | SQLite's own WebAssembly build, `@sqlite.org/sqlite-wasm`, loaded by the page as `globalThis.sqlite3` before Go starts, under a `database/sql` driver of the same name (`pkg/database/sqlite_js.go`): the same schema and queries, in memory, read from its file when the file holds one and written back into it a few seconds after a change. A statement that writes waits for the writer's turn as `busy_timeout` makes it wait. |
| The file system | `tools/nativedemo/memfs.js`, the Node-style callbacks `wasm_exec.js` calls on `globalThis.fs`, in memory: the configuration directory, the MIBs extracted, `state/`, the secret store's file — kept in IndexedDB between visits (below). |
| The network | Go's own in-memory network on js (`net_fake.go`): the simulated agents listen on `127.0.0.2` to `127.0.0.9`, port 161, the trap listener on 162, and `pkg/snmp`'s client asks them, unchanged. |
| The directory lock, the tray, the self-update | `pkg/dirlock/lock_js.go` (one process: a map), `pkg/tray/tray_js.go` (none), `pkg/updater/selfreplace_js.go` (refused: a page is updated by reloading it). |
| The file dialogs, the browser | An export is a download (`internal/native/browser_js.go`, a Blob and `<a download>`); a link opens a tab; a dialog that opens files is the browser's file picker, what it gives copied into the file system; one that saves answers a file under `/tmp/Downloads/`, which the page hands the browser as a download once it is closed. |

What it holds when it first opens is `internal/demo`'s bench, made through the calls a person's clicks make
(`app.Options.Started`): eight simulated devices — a Catalyst 9300 at the core, a Catalyst 2960 and an Aruba 2930F
cabled to it, a phone behind the Aruba, a Linux server behind the 2960, an ISR, a UPS and a NAS — added as targets with
their write community, four presets bound, the server's processors polled against a band they cross, two devices
sending traps to the listener, a GET and a walk in the history. `internal/demo`'s test makes the same bench on the
desktop and holds it whole: every device running, the sessions bound, a SET answered by every target, the map drawn
from the core reaching every cabled device, and all of it up again after a restart over the same files.

## What it keeps

The demo is somebody's own once they change it: a MIB written in the editor, a target added, a device recorded, a
dashboard bound. So what the application writes is kept in the browser and is there on the next visit, until the
visitor starts over.

- **The files are kept a file at a time** (`memfs.js`, `fs.keep`): each file and directory under the home directory is
  a record of IndexedDB by its path, written when it changed — every two seconds, and when the page is hidden or left
  — so a database written back every few seconds does not write the MIBs again with it. They are put back before Go
  starts, and the application finds them as a desktop finds its configuration directory.
- **The database lives in its file, a step behind** (`pkg/database/sqlite_js.go`): opened, it is read from its file when
  the file holds one (`sqlite3_deserialize`); written to, it is exported into the file within five seconds, holding the
  writer's turn so that no transaction is half in it, beside the file and then in its place. A page closed in between
  loses those seconds and nothing else.
- **The bench is made once** (`demo.Seed`, a file beside the database saying it was), and comes back up at the next
  visit as a desktop's comes back at its next start: its devices are set to start with SnmpLens, and the bench sets
  what Settings › Service sets — the trap listener at start, the sessions running when the page was left resumed.
  `internal/demo`'s test restarts the application over the same files and finds all of it running.
- **One tab keeps** (`start.js`, the Web Locks API), as one window holds an account's data on the desktop: two tabs
  writing one store would each write over the other. A second tab says so and, asked, opens the demo without keeping
  anything.
- **Starting over** is `demo.html`'s button: the store deleted, the page reloaded, the bench made again.
- A folder chosen in a dialog is copied under `~/Folders` and kept, since the MIB settings load a folder from where it
  is; files chosen to open are copied under `/tmp`, which is not, since what opens them imports a copy.

`node tools/nativedemo.mjs --check` opens the page a second time over what the first wrote, and fails when the bench is
made again or the files, the devices or the database are not there.

## Two findings it took

**Go 1.26 reads past a map's directory for a nil interface key on Wasm.** Wasm hashes in 32 bits
(`runtime/alg.go`, `trimHash`), and a map of more than 896 entries picks its table by the hash's top bits; but
`interhash` and `nilinterhash` return the seed whole for a nil interface, 64 bits, so `m[nil]` in a `map[any]`
that large indexes past the directory: `RuntimeError: memory access out of bounds` in `runtime.mapaccess2`, and the
module is gone. Gio does exactly that for every area of a frame without a handler (`io/input`, `handlers[n.tag]`),
in any window with 897 handlers or more: the Monitor tab, with a preset's session open. Go 1.24 and 1.25 are right;
1.26.0 and 1.26.12, the first and the latest, are not. Reproduced in twenty lines with no dependency, and already
reported: golang/go#83042, fixed on master for Go 1.28 by those two lines, `return trimHash(h)` (f2858e6), with no
backport to 1.26 so far. Until the toolchain `go.mod` names has it, `tools/nativedemo.mjs` builds with a copy of the
toolchain carrying the same two lines, and with the toolchain as it is once those lines are gone.

**The Monitor drew every chart on every frame.** A session a preset bound polls tens of readings, a chart each, and a
card was one widget: the first frame of the tab allocated 190 MB, every frame 40 more, on the desktop too (measured
through Gio's headless renderer). A card is now laid out in pieces, a chart each, so the page's list lays out the
charts on screen (`sessionCardPieces`, `kit.CardPart`, `TestACardIsLaidOutAChartAtATime`): 2 MB for the first frame.

## The steps

- [x] **1. The application compiles for the browser**, with nothing changed on the desktop: what reaches the system
  behind `//go:build !js` and a js counterpart beside it, the embedded files in `embeds.go` for both mains.
- [x] **2. The bench** (`internal/demo`), made through the application's own calls, tested on the desktop.
- [x] **3. The page** (`tools/nativedemo/`): SQLite first, then the module, gzipped, with the download's progress, and
  decompressed by the browser; a browser with WebGL switched off is told before anything is downloaded and offered the
  classic window. `node tools/nativedemo.mjs --check` builds it, opens it in Chrome and fails on a step of the bench
  that went wrong, on a panic, or on a tab that cannot be opened.
- [x] **4. CI** builds it and checks it on every push, vets and lints what the js build compiles, and runs
  `pkg/storage`'s and `internal/engine`'s tests under the browser's runtime on SQLite's WebAssembly build
  (`tools/nativedemo/gotest.mjs`); two tests that need a file a page has not (`VACUUM INTO`) or database/sql's pool
  waits are skipped there.
- [x] **5. Published**: `docs/native-demo/` committed, as `docs/demo/` is, so that Pages serves it from `main`.
- [x] **6. Kept**: what the visitor changes is there on the next visit, the dialogs open the computer's files, and
  `demo.html` can start over (see What it keeps).

## What it costs, and what it does not do

The module is 47 MB, 13 MB gzipped, and the build is reproducible: built without the commit stamped in, it is a
function of the sources alone, the same file wherever it is built, named by its checksum (`snmplens.<sha256>.wasm.gz`),
so a page never pairs one module with another's `module.json`. A regeneration that changed Go adds 13 MB to the
repository's history: it is regenerated when what it shows changed enough to be worth it — a release — not on every
commit.

The window is drawn in a canvas: the browser's find, its text selection and a screen reader see none of it, as on the
desktop until Gio has a screen reader there. Gio hears the keyboard through a hidden text field, so the window's
shortcuts work while a field has the focus and not otherwise. A device typed by the visitor is not reached: the page
has no network beyond its own simulated one. What is kept is the browser's to keep: a browser short of space, or told
to forget the site, deletes it.

**The Internet is the browser's fetch, under its rules.** Go's `net/http` on js sends through the page's `fetch`, so
what a host lets a page read is what the demo can download, measured in Chrome and Firefox on 2026-12-16:

- **The MIB fetch works** (raw.githubusercontent.com answers any origin), once the page leaves the User-Agent to the
  browser (`pkg/mibfetch/request_js.go`). Set by the page, it is a header no simple request carries, so the browser
  asks the host's leave first, and raw.githubusercontent.com answers that with 403: every fetch failed in Firefox,
  while Chrome drops the header and never asks. Redirects are refused by `fetch` itself (`js.fetch:redirect`), since
  it follows them before the Client's CheckRedirect would see one.
- **GitHub's API answers too**, so the sizes of the names files are shown.
- **The index's own files come from a copy**: a release's files are served from GitHub's storage without
  `Access-Control-Allow-Origin`, whichever address names them, so a page reads them from the copy of the last eight
  releases on SnmpLens/mib-index's GitHub Pages (`PagesCopy`, made by `.github/workflows/mib-index-pages.yml`), each
  checked against the index's key as on the desktop. The API still says which release and which files; the copy
  serves their bytes. The names of a release older than the eight are no longer there: updating the index first
  brings the latest, whose names are.
