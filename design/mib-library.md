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
- [ ] **5. The full index**, to search by object name (`cpmCPUTotal5minRev`) from the Library's search box. Every
  symbol of every module, built and signed in SnmpLens/mib-index beside the light index. The Workshop estimated
  about 10 MB for pysnmp's corpus and of the order of 20 MB for the four: measured first, then decided between
  downloading it on demand, per source, and embedding it. Its own plan once measured, in this file.
- [ ] **6. A dry run of the release, then the release** (v1.11.0), as the Workshop's steps 8 and 9.

Later, and each one plugs into the Library's search box rather than adding a screen:

- [ ] **Sources of one's own**: a local folder or an internal mirror, indexed on the machine. An added folder
  already loads where it is; what this adds is searching files that are not loaded.
- [ ] **Datadog's SNMP profiles as dashboard presets**: a separate track (dashboards, not MIBs), BSD-3, kept with
  its licence notice.
