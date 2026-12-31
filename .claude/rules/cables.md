---
paths:
  - "internal/native/cable*.go"
  - "internal/native/{topocables,topokeep,topofind,netmap}.go"
  - "internal/app/{cables,agentcables,teamdocs,teamshared}.go"
  - "pkg/topology/cabletype.go"
  - "design/map-layers.md"
---

# What the cables are: their type and their ID

What a person writes of a cable (`design/map-layers.md`, "What the cables are", #438), which no device knows.

- **A note is about a port**, `<address the target is asked at>|<topology.PortKey(port)>` in `snmplens_native_cables`, and is found
  from either end (`CableNotes.Of`, `cableEnds`). `Say` writes at the end it is kept at already: whoever writes one gives both
  ends, or the same cable is described twice. On a plan it is two fields of the cable, and `cableSaid` answers for both.
- **`readCables` works out what is said of every link once** for a drawing of the map and a state of the notes (`cables.rev`):
  what changes a note goes through `sayCable`, or the map shows what was there.
- **The three documents of the maps are written by one write** (`mapDocs`, `topokeep.go`), each only when it changed. A fourth is a
  line of `mapDocKeys` and of `readFrom` and `texts`.
- **A contradiction and an ID given twice are remarks and no faults** (`cablesWrong`, never `faultsOf`): neither is counted with the
  links to check, nor told to the agent as wrong.
- **A list is read by one reader** (`readCableList`): the import and the card of `cables_propose` settle their lines by the same
  `cableFinder` and `settleCables`, over the whole network even when a part of it is shown. The links' CSV must stay a list it
  reads: its columns are named in `cableColumns`.
- **The ID goes through `u.anon.shownSecret`** wherever it is drawn or exported, and nothing is searched by it in Anonymous Mode.
- **A server from before them is told of at once** (`forCables`, `TeamState.KeepsCables`), and one held to a group may write of the
  ports of their devices alone (`withinScope`).
