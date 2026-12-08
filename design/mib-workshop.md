# MIB Workshop

What it is for: a walk answers `1.3.6.1.4.1.9.9.109.1.1.1.1.8.1 = 23` and nothing names it. Today that means
finding which MIB defines the OID on a website, downloading it, then its imports, then theirs. The Workshop
answers "which module defines this OID" and fetches that module with everything it imports, without leaving
SnmpLens.

This file is the plan and its progress. Each step is a pull request of its own, ticked here when it is merged.

## Decisions

- **No vendor MIB is shipped**, in SnmpLens or in snmplens-community. None of the collections below licenses the
  files themselves: they belong to their authors (Ubuntu files `snmp-mibs-downloader` under multiverse for that
  reason, and it downloads rather than ships). The index holds FACTS — module names, OIDs, paths, checksums —
  and a file is fetched from its source when the user asks for it.
- **A file is fetched at the commit the index was built from**, and checked against the SHA-256 the index
  carries: a file changed at the source does not get in until the index has been rebuilt. It then goes through
  the import as a dropped file does (the gate, the diagnosis, the choice between two files declaring one module).
- **A source is a declared entry**: a name, a repository, a licence note, the commit indexed. Every one of the
  four below is on GitHub.
- **The index is built in CI with gomib**, so it says what SnmpLens's engine will read, and signed with Ed25519
  as the update manifest is.
- **A search is local.** No OID of the user's network is sent anywhere; with every source unticked nothing
  leaves the machine, which also suits an isolated network with an internal mirror.
- **No release until the Workshop and gomib's last steps are done** (decided 2026-12-08). gomib went into `main`
  with PR #205 without one. gosmi is therefore removed before the next release, and going back to it would be a
  revert in git rather than a release that still had it.

## Sources

Counted by file name on 2026-12-07, so an estimate; the index counts modules by the name they declare.

| Source | Modules | Found nowhere else |
|---|---|---|
| pysnmp's corpus (mibs.pysnmp.com) | 11 924 | 7 114 |
| Cisco's own repository | 5 638 | 4 041 |
| netdisco-mibs | 5 135 | 2 406 |
| LibreNMS | 4 793 | 1 733 |
| **The four together** | **≈ 20 300** | |

Measured on a sample of 200 modules:

- **The light index**, embedded: about **1.6 MB compressed** for the four. Per module: its path, its checksum, its
  imports and the OID subtrees it defines (5 on average). Enough for "which module defines this OID" (the
  longest known prefix) and "fetch it with its dependencies", offline. A newer one can be downloaded between two
  releases, so it does not age at the pace of SnmpLens's versions.
- **The full index**, downloaded on demand per source: every symbol, about 10 MB for pysnmp's corpus and of the
  order of 20 MB for the four (extrapolated). It is what searching by object name (`cpmCPUTotal5minRev`) needs.
- Descriptions stay out of both (about 150 MB raw): they come with the module when it is fetched.

## Order

- [x] **1. gomib in `main`** (#205): the engine, the canary, and `tools/gomibwatch.mjs`, which keeps one issue
  saying when gomib has moved past the pinned commit. No release.
- [x] **2. Vendor names** (#228). IANA's Private Enterprise Numbers reduced to number and name (`pkg/enterprise`,
  67 716 names once the reserved and unassigned numbers are left out, 1.85 MB as text), embedded, and shown
  wherever a sysObjectID or an OID under `enterprises` appears: discovery, topology, a target's identity, an
  OID no loaded MIB names (a walk, a GET, a trap). `iana-enterprises.yml` says monthly, on one issue, when the
  registry differs from the table. Small, useful at once, and the pattern the index reuses: data embedded in
  SnmpLens and refreshed by CI. The port map is NOT part of it: what it would name there are stations and
  neighbours by MAC address, which is IEEE's registry of OUIs, a different dataset — a later step if wanted.
- [x] **3. The index builder, in CI** (#229, #230). The four sources as they are each week, read with gomib the way the
  library is (`pkg/mib`, `IndexTree`); the light index (`pkg/mibindex`), signed with a key of its own; a report of
  the modules added, changed, moved and removed. Published in a repository of its own, SnmpLens/mib-index (decided
  2026-12-08): this repository's latest release is what the updater reads. Measured: 23 210 modules, 1.63 MB
  compressed, three minutes, reproducible. Each build records the commits it read, so a file is fetched at the
  commit its checksum was taken from — the sources are not pinned in SnmpLens. The first release was published on
  2026-12-08 and is signed with the index's own key (#230).
- [ ] **4. Find and fetch, in SnmpLens.** Which module defines an OID, offline; "find its MIB" on an OID a walk
  could not name; fetching a module and its imports, recursively, each checked against its checksum and imported.
  A subtree is only where a module's definitions start, so the longest one above an OID nobody defines is an
  ancestor's (CISCO-SMI's `1.3.6.1.4.1.9` for an unknown `1.3.6.1.4.1.9.9.999`): after the fetch, the OID must
  resolve deeper than it did, or the answer is that no source defines it. Two pull requests:
  - [x] **4a. In Go.** (#231) The index embedded is COMMITTED (`pkg/mibindex/index/`, decided 2026-12-08), as
    SnmpLens/mib-index released it: a test holds it to the index's key, and `go run ./tools/mibindex take` refreshes
    it, by a pull request before each release. About 1.6 MB of history per refresh, against a checkout that builds
    and tests that run on the real index. `MibIndexFind` offers the modules that start on the OID's path below
    where the loaded MIBs name it, deepest first; `MibIndexFetch` fetches a module and what it imports that the
    library lacks — from its own source first, the copy the engine read cleanly before one it did not — from
    raw.githubusercontent.com at the indexed commit, checks each against size and SHA-256, and imports all of it
    or nothing.
  - [x] **4b. In the interface.** (#232) "Find its MIB" where a walk or a GET shows an OID no loaded MIB names down to an
    object, and a dialog taking any OID; after a fetch, the MIBs reloaded and the OID resolved again.
  Measured on the real index: decoded on first use in 0.46 s, 22.5 MB of memory, a lookup in 0.1 ms. Past the
  first few, the modules on an OID's path start at the top of the tree — old collections define `enterprises`,
  `private` or `mib-2` over again — which is why only those starting below the loaded MIBs' name are offered.
- [x] **5. Settings → MIB → Sources.** (#233) A checkbox per source with its module count, its licence note and the date
  of its index. When several sources offer one module, a copy the engine read without an error comes first, then
  the order of the list; where a file of the MIB folder came from is shown, found by its checksum. A newer index
  than the one embedded is downloaded there, from SnmpLens/mib-index's latest release, checked against the index's
  key and refused when it is not newer than the one held. The choice of sources is the renderer's, carried by a
  backup and given with every question; the index downloaded is a cache beside `mibs/`, which a backup leaves out.
- [x] **6. gomib, the editor** (#205's step 8): syntax errors, outline, `Analyse`, `CheckImports` and `FixImports`
  from gomib's `syntax` package. `tools/editorcheck.mjs` passes; `bench_test.go` measured before and after. (#234)
- [x] **7. gomib, gosmi removed** (#205's step 9): `third_party/gosmi`, the `replace` and what only gosmi needed.
  Step 6 already takes it out of the build — nothing imports it, so `go mod tidy` drops the requirement — and
  replaces `gosmicontract_test.go` with `syntaxcontract_test.go`. (#235)
- [x] **8. A dry run of the release workflow**: everything built and packaged on the three platforms, nothing
  signed or published. `release.yml` runs on a tag only, and a tag publishes. (#236: started by hand it is a dry
  run; the first, as `v1.10.0-dryrun`, built the ten packages in four minutes.)
- [x] **9. The release.** (v1.10.0, published 2026-12-08: the ten packages, the manifest signed and checked against
  the keys the application embeds.)

Later, unless they are wanted before the release:

- [ ] **The full index per source**, to search by object name: now step 5 of `design/mib-library.md`.
- [ ] **Sources of one's own**: a local folder, or a company's internal Git or HTTP mirror, indexed on the
  machine by gomib.
- [ ] **Datadog's SNMP profiles as dashboard presets** (242 of them, sysObjectID to the OIDs worth polling):
  BSD-3, so kept with their licence notice, and not in snmplens-community, which is CC0.
