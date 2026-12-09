# The MIB Library

What it is for: one place to see which MIBs SnmpLens has, which ones it could fetch, and what is wrong with any of
them. Today the Workshop (`design/mib-workshop.md`) answers one question, "which module defines this OID", from a
dialog that takes an OID and nothing else. A person who knows the module's name (`CISCO-PROCESS-MIB`), or only the
vendor, has nowhere to ask. And what SnmpLens knows about MIBs is spread over four places:

| Where | What it shows |
|---|---|
| The MIB panel, beside every tab | The loaded OBJECTS as a tree: search, filters by type and access, a node's details, favourites |
| The MIB Editor tab (Ctrl+7) | The files of the MIB folder: one file's text, outline, problems and dependencies |
| Settings → MIB | The folders, a checkbox per file, the missing dependencies, the dependency graph, diagnostics, the sources of the index |
| Find the MIB of an OID (dialog) | The index, asked by OID only |

None of them lists MODULES: what each one is, whether it loaded, what it imports and what imports it, where it
sits in the tree, which sources hold it. The Library is that list, for the modules the library holds and the ones
the index offers, side by side.

This file is the plan and its progress. Each step is a pull request of its own, ticked here when it is merged.

## What the index already allows

Measured on the embedded index (`index-20261208-181647`) on 2026-12-08:

- **23 210 copies of 14 210 modules** across the four sources. A module's name, its file, checksum, size, error
  count, imports and the OID subtrees where its definitions start: enough for a search by name, by OID and by
  vendor, with no change to the index or its builder.
- **The vendor is derived, not stored.** A subtree under `enterprises` (1.3.6.1.4.1.N) names its vendor through
  `pkg/enterprise`: 870 vendors, Cisco first (1 614 modules), then Hewlett-Packard (475), D-Link (464), H3C (325),
  Huawei (300). 1 543 modules start nowhere under `enterprises` — the IETF's and the IEEE's — and have no vendor.
  IANA spells one vendor several ways when it holds several numbers ("Juniper Networks/Unisphere", "Juniper
  Networks, Inc."), and the Library shows them as IANA names them rather than guessing which are the same company.
- **A search by name costs nothing**: a substring over every copy's name took 4.7 ms. The index itself is decoded
  on first use, 0.46 s and 22.5 MB (the Workshop's measurement), which opening the Library will now trigger.
- **Fetching by name already exists**: `MibIndexFetch(source, module, prefs)` takes a module, not an OID.
- **Searching by OBJECT name does not.** The index has no symbols; that is the full index, step 5 below,
  which plugs into the Library's search box.

## Decisions

Decided with the user on 2026-12-08: the tab is named **MIB**, the file checkboxes, missing dependencies, graph
and diagnostics MOVE out of Settings → MIB, and no release comes before the full index (step 5).

- **No ninth tab.** The MIB Editor tab becomes **MIB**, Ctrl+7 still, with two views: **Library** and **Editor**.
  The editor is unchanged: `MibEditorPanel` moves under the view switch, and its buffer already lives in
  `mibEditorStore`, so switching views loses nothing. The unsaved-changes dot stays on the tab.
- **The MIB panel stays.** It shows OBJECTS and sits beside every tab; the Library shows MODULES. Each leads to the
  other: "Show in the MIB tree" from a module (`treeRequest`, `MibEditorModuleRoot`, which the editor's file list
  already uses), and the module of a node from the tree's details.
- **One list, with a state per module**, rather than "my MIBs" and "the index" as two lists: searching for
  `CISCO-PROCESS-MIB` should say at once whether it is loaded, switched off, in a file that failed, or only in the
  index. States: loaded; loaded with errors; failed; switched off; built in (RFC1155-SMI, RFC-1212…); not in the
  library but in the index; not in the library and in no source (a missing import). A module two files declare is
  not a state of its own: its row names the file loaded and the others. They come from what Go already decides — the verdicts (`MibFileStatuses`), the
  dependency graph's `Present`, `Loaded` and `BuiltIn`, and `ListMibOrigins` — never recomputed in the renderer
  (CLAUDE.md: every MIB has one verdict, decided in Go).
- **The search is Go's.** The index is in Go and the renderer must not decode 22 MB; a new
  `MibLibrarySearch(query, filters, prefs)` answers one page, with the library's state joined to each row. The
  query is read as an OID when it is dotted numbers (the modules on its path, as `MibIndexFind` answers) and as a
  name otherwise (case-insensitive, prefix matches first). Filters: state, source, vendor. A source switched off in
  Settings → MIB → Sources is not searched, as the finder does not search it.
- **A module's detail** opens beside the list: its file and state; the verdict and the diagnosis (`MibDiagnose`);
  for a loaded module, its MODULE-IDENTITY — organisation, last updated, description, revisions — which `pkg/mib`
  does not expose today; what it imports and what imports it, drawn as a layered diagram; where it starts in the tree and its
  vendor; the sources that hold it, with each copy's error count.
- **Actions are the ones that exist**, from the row or the detail: fetch with its imports (`MibIndexFetch`), switch
  on or off (`mibPathsStore`), open in the editor, show in the MIB tree, diagnose, export with dependencies
  (`MibEditorExportWithDependencies`). Several modules can be selected and fetched or switched together. Rename,
  duplicate and delete stay in the editor's file list, one click away through "Open in the editor": `FileActions`
  works on the editor's buffer and its undo history, which the Library does not hold.
- **Settings → MIB keeps what is set once**: the folders (the MIB folder, added ones, the system's, each with its
  "enable all" and "disable all") and the sources of the index. The checkbox per file, the missing dependencies, the dependency graph and the diagnostics
  move to the Library, and the settings link there. Two screens judging the same files is what the single verdict
  was made to end.
- **The finder dialog stays where it is opened**, from a walk's row or a GET's result: it answers in place, without
  taking the person away from the results. It shares `MibLibrarySearch` and gains "Open in the Library".
- **The demo** answers the search from fixtures and refuses the fetch, as the finder does now.

## Order

- [x] **1. In Go.** (#239) `MibLibrarySearch`, paged, with the library's state joined; the vendor of an index module from
  its subtrees; `MibModuleInfo(module)` for the detail, MODULE-IDENTITY included. Tests on the real embedded index:
  `CISCO-PROCESS-MIB` by name, by its OID and under Cisco; a module the library holds and one it lacks; a source
  switched off; the page bounds. The search measured again through the bridge's types.
- [x] **2. The MIB tab and the Library, over the library.** (#240) The view switch; the list of the library's modules with
  their states, the detail, the actions; Settings → MIB reduced to folders and sources, linking to the Library. The
  list's logic is a pure module under `utils/` tested under node, as `mibeditor/fileMenu.js` is; five locales;
  `tools/editorcheck.mjs` still passes. A build to try.
- [x] **3. The index in the Library.** (#241) The same list searching the index too: by name, OID and vendor; fetch from a
  row or a selection, then the MIBs loaded again and the rows' states with them; "Open in the Library" from the
  finder. A build to try.
- [x] **4. The site.** (#242) The MIB page of `docs/` and its screenshots (a scene for the Library, dark and light), and
  CLAUDE.md.
- [x] **5. The full index** (#243 to #247), to search by object name (`cpmCPUTotal5minRev`) from the Library's search box. Every
  symbol of every module, built and signed in SnmpLens/mib-index beside the light index, downloaded per source when
  asked. Measured and decided below (**The full index**), in five steps of its own.
- [x] **6. A dry run of the release, then the release** (v1.11.0), as the Workshop's steps 8 and 9. The dry run
  built and checked every package on the three platforms; v1.11.0 was published on 2026-12-09 with the ten packages
  and the manifest signed, embedding the index of 2026-12-09.

## The full index

### Measured

On 2026-12-09, over the four sources as fetched for the index of 2026-12-08, read the way the builder reads them —
`IndexTree`'s walk, its choice among the files of a module, one load per source — by a probe that was not kept:

- **23 210 modules define 3 081 454 symbols**: 2 418 529 objects, 374 435 OBJECT IDENTIFIER nodes, 146 929
  notifications, 58 163 groups, 49 076 textual conventions, 16 720 compliances, 8 072 other types, 5 957 notification
  groups, 3 573 capabilities.
- **Compressed** (gzip at its best level), per source and in all:

  | | Cisco | netdisco | LibreNMS | pysnmp | All |
  |---|---|---|---|---|---|
  | Modules | 1 856 | 4 836 | 4 768 | 11 750 | 23 210 |
  | Symbols | 204 522 | 597 056 | 956 568 | 1 323 308 | 3 081 454 |
  | Names alone | 0.9 MB | 2.7 MB | 4.1 MB | 5.6 MB | 13.2 MB |
  | Names and OIDs, written in full | 1.5 MB | 4.4 MB | 6.9 MB | 9.6 MB | 22.4 MB |
  | Names and OIDs, as arcs shared with the previous symbol and the rest | 1.2 MB | 3.5 MB | 5.3 MB | 7.4 MB | 17.3 MB |
  | Uncompressed, names and OIDs as arcs shared | 6.3 MB | 17.4 MB | 27.0 MB | 36.1 MB | 86.8 MB |

- **A file several sources hold is the same file less often than it seems**: 18 031 distinct files among the 23 210
  copies, so counting each once saves 15% (11.3 and 14.8 MB). Not worth a format shared across sources, which a
  download per source could not use anyway.
- **The build costs what the light index's already costs**: 3 min 46 s for the four, 5.8 GB at peak, pysnmp's
  corpus alone 4.7 GB of heap — the symbols come out of the very load that builds the light index.
- For scale: the Linux binary is 27.6 MB and the light index it embeds 1.56 MB. Embedded, the full index would make
  every download of SnmpLens half as large again (13.2 to 17.3 MB more), for a search many will never run.
- MB here are 2^20 bytes throughout, the binary's included.

### Decided

With the user on 2026-12-09:

- **Downloaded when asked, per source, never embedded.** A person with Cisco's equipment takes 1.2 MB, not 17. The
  light index stays embedded, so finding the MIB of an OID keeps working with no network.
- **Names and OIDs**, the OID written as the number of arcs it shares with the previous symbol of its module, sorted
  by OID, and the arcs that follow (+30% over names alone). A search by name then says where the object sits before
  its MIB is fetched, and a name typed where an OID is expected can be resolved later.

### Shape

- **A second kind of file in `pkg/mibindex`**, `snmplens-mib-symbols 1`, gzip over lines as the index is: a header
  naming the source, its commit and the build of the light index it was made with; then, per module, a line with its
  name and the SHA-256 of the copy read — the copy the light index names, so a symbol always belongs to a file that
  can be fetched — and a line per symbol: its name, its kind in one letter (node, scalar, table, row, column, object,
  notification; a capital for a type, which has no OID), the arcs shared and the rest. Strict both ways (`Encode`
  refuses what `Decode` would), with ONE spelling per file — the header in one order, a date as `Encode` writes it,
  lines cut at line feeds only, the longest prefix shared — so that a signature over it says one thing; bounded
  (pysnmp's is 42 MB decoded, so a bound of its own, 128 MiB, rather than the index's 64 MB being raised for both);
  and fuzzed, since it is downloaded.
- **What a person searches for**: objects, nodes, notifications, textual conventions and types. Groups,
  compliances and capabilities are left out — 84 413 symbols, under 3% — because nobody types an
  OBJECT-GROUP's name to find a MIB, and every hit on one hides a hit on an object.
- **Built from the same load as the light index** by `tools/mibindex build`, one `mib-symbols-<source>.gz` per
  source, and held to the previous build as the index is: a source that loses more than a fifth of its symbols is a
  broken fetch, and is refused.
- **Published in the same release of SnmpLens/mib-index**, each file signed with the index's key by the job that
  signs the index, which decodes every file before signing it and checks every signature after.
- **In SnmpLens**, `MibSymbolsFetch(source)` downloads one source's file from the release whose light index
  answers — the embedded index's release, or the one downloaded since — since a symbol file belongs to one build.
  Kept in `mib-index/symbols/`, checked against the key every time it is read, set aside with the reason when it
  fails, as a downloaded index is. A newer light index leaves the symbols of the previous build in use, said to be
  older, until they are downloaded again.
- **The search structure, measured** (5a, below): one copy of every distinct name across the sources downloaded,
  in lower case and sorted, the capitals kept as one bit per character; per name, the symbols bearing it; per
  symbol, its kind alone — its module is found by its position, and its OID by reading its module's deltas from the
  module's first symbol, which only a shown row needs. Read from the files on the first search that needs it, in the
  background, and kept. A name is looked for among the symbols from three characters on: a single letter matches
  most of them.
- **One search box.** A name the Library does not find among module names is looked for among symbols: the loaded
  modules' own definitions, from the loaded MIBs and with nothing to download, and the sources whose symbols were
  downloaded. A row says which symbol matched and its OID. When the search found nothing and sources lack their
  symbols, the Library says so, with the size of each download.
- **Settings → MIBs → Sources** gives each source its symbols: the size, download, the build they came from, remove.
- **The demo** answers a search by name from fixtures and refuses the download.

### Built and searched

On 2026-12-09, `tools/mibindex build -symbols` over the four sources, on the same machine as the measurement above:

- **2 995 895 symbols**, the groups, compliances and capabilities left out and 1 146 definitions the engine gave
  twice counted once. Compressed: Cisco's 1.21 MB, netdisco's 3.67 MB, LibreNMS's 5.53 MB, pysnmp's 7.95 MB, 18.4 MB
  for the four — 1.1 MB more than the estimate, for the kinds and each module's checksum. Decompressed, 6.6 to 39.6 MB.
- **The build costs nothing more**: 2 min 52 s and 5.0 GB at peak for the light index and the four files, what the
  light index cost alone. No definition was refused and no module capped; the largest holds 26 013 symbols.
- **Three ways to hold them for a search**, over the four:

  | | Held | Read in | A query |
  |---|---|---|---|
  | The files decoded as they are | 460 MB | 5.5 s | — |
  | Distinct names, in both cases, with each symbol's module and OID position | 143 MB | 8.5 s | 5 to 116 ms |
  | **Distinct names in lower case, capitals as bits, the rest found from the module** | **81 MB** | **3.9 s** | **5 to 39 ms** |

  The last is the one decided above. Over Cisco's alone it holds 9 MB, is read in 0.36 s and answers in 1 to 14 ms.
  The four sources share half their names (1.54 million distinct among 3.0 million symbols), which is why the names
  are held once across the sources rather than once per source. A query is a scan of the names for a substring —
  `5minrev` finds `cpmCPUTotal5minRev` — with the exact names first and the prefixes next; a prefix alone is a binary
  search, 6 µs. A single letter matched 1.25 million names in 121 ms, which is what the three characters are for.

### Steps

- [x] **5a. The format and the builder.** `pkg/mibindex`'s symbol files, tested and fuzzed; `tools/mibindex build`
  writing them from the load it already does. A local build over the four sources, measured: sizes, time, memory;
  and the search structure measured on what it wrote (below).
- [x] **5b. Publishing.** `mib-index.yml` builds, compares, signs and publishes them beside the light index; a pull
  request runs it on the real sources; the first publication is SnmpLens/mib-index's own workflow, run when the user
  says so. First published on 2026-12-09, `index-20261209-011620`: the four files the local build measured, to the
  byte, each signed.
- [x] **5c. Downloading.** Per source, kept, checked on every read, set aside when it fails; Settings → MIBs. Go tests
  against a release served by the test. A file of symbols belongs to the build it was made with, so it is downloaded
  from the release of the index ANSWERING, found by its tag (`ReleaseTag`, the time the index was built), and refused
  when its header names another source or another build: one key signs every file of a release. Kept in
  `mib-index/symbols/`, the signature written last; symbols from an index older than the one answering stay usable
  and are said older; a release from before the symbols (the one v1.10.0 embeds) is said to have none rather than
  failing. Over the real release: the four sources downloaded and read in 1.6 to 3.6 s each.
- [x] **5d. Searching by name in the Library**, the loaded modules' definitions and the downloaded sources'; the
  demo. A build to try. From three characters, after the modules the query names: each module once, by its best
  definition (the name whole, then its beginning, then a part; the loaded definition before a source's), the row
  saying which and its OID, with how many others match. `pkg/mibindex`'s `SymbolSearch` is the structure measured
  above, fed by `ReadSymbols` so that every file is read as strictly as it is on arrival: over the four real sources,
  6.6 s and about 300 MB at peak to read (3.9 s for the probe, which did not validate), 79 MB held, a query in 4 to
  38 ms (89 ms for `ent`, 19 370 modules). Read in the background on the first search with the sources, the page
  saying so and asked again on `mib:symbols`; dropped when a download or a removal changes what is kept. When
  nothing is found and sources asked lack their symbols, the Library offers each download with its size, read from
  the release's description (`MibSymbolsOffers`), which the settings show too. Over the real release, Cisco's
  downloaded in a second and read in half of one; `cpmCPUTotal5minRev` finds CISCO-PROCESS-MIB at
  `1.3.6.1.4.1.9.9.109.1.1.1.1.8`.
- [x] **5e. The site and CLAUDE.md.** The documentation says how a module is found by what it defines and what
  downloading a source's names involves, with a still of the Library searching `temperature` over Cisco's real names
  (Go's own answer, recorded into the scene), the home page and the demo page follow, and the browser demo is built
  again. The capture found the definition squeezed beside the module's name; it is now on a line of its own, its OID
  giving way before its name. CLAUDE.md gains the object names under **The MIB index** and the search under **The MIB
  Library**.

Later, and each one plugs into the Library's search box rather than adding a screen:

- [ ] **Sources of one's own**: a local folder or an internal mirror, indexed on the machine. An added folder
  already loads where it is; what this adds is searching files that are not loaded.
- [ ] **Datadog's SNMP profiles as dashboard presets**: a separate track (dashboards, not MIBs), BSD-3, kept with
  its licence notice.
