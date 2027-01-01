---
paths:
  - "internal/native/plan*.go"
  - "internal/native/netplan.go"
  - "internal/native/{netmap,topology,topokeep,topoexport,topobar}.go"
  - "internal/app/{teamdocs,teamshared}.go"
  - "design/planned-map.md"
---

# Plans: a network that is not there yet

A plan is a map a person draws (`design/planned-map.md`, #404): a `netMap` whose `Plan` is not nil, so that what draws, finds,
gathers and exports a map does it for a plan too. `p.planned()` is asked wherever a map would ask the network something, say how
a device answers, or move something by itself.

- **Nothing is sent, watched or counted because of a plan.** No round, alert, layer, traffic nor path. What reads devices
  begins with a list of addresses: one that takes it from the map shown asks `planned` first. A credential has no field here.
- **Its states are not the maps'** (`mapPlanned`, `mapExisting`, `mapCreated`), drawn without green, orange or red, which are back while it is
  put beside the network. They are worked
  out from the target list at each reading (`planState`) and never kept: a target deleted elsewhere leaves a device planned.
- **It is another document** (`snmplens_native_plans`, a field a plan), because an earlier version writes the maps' again from what
  it knows. `readAllMaps` puts the two together, `texts` takes them apart, and each is written only when it changed. A document
  has to be named in all of `state.go`, `windowbackup.go`, `teamdocs.go`, `persist.js` and `backupState.js`.
- **A field the plans gain later is always written, empty or not** (`cableType`, `cableId`): that it is missing says that an earlier
  window wrote the cable, and the server leaves it as it was (`forgets`).
- **Every change goes through `editPlan`**, or it cannot be undone and is not written. What is typed in one field is one step
  (`as`). Ctrl+Z in a field of the form is the plan's (`planFormUndo`): the field's own would take back what filled it.
- **What others drew takes the steps back away** (`forget`), and so does creating targets: a step back would undo theirs, or say
  that a target that is there is not.
- **`cable` and `device` are asked several times each at every frame**, and look in `netPlan.at` first: a slice of them is never
  sorted or cut without going through their methods, which check the place they remember.
- **Creating targets is `ChangeTargets`' alone** (`makeTargets`), as the Targets window does it, after a refusal is worked out for each
  row (`rowRefusal`). It starts nothing and asks nothing.
- **In a team**, whoever operates and sees every target draws (`mayPlan`): what somebody held to a group drew would be in none, and
  gone from their sight. `cutPlans` leaves them the devices of their groups. A server says which documents it keeps
  (`team.Welcome.Shares`): one from before the plans is told of at once, not after an hour of drawing.
- **A file of a plan says that it is one** whatever is left out of it (`planStamp`, `svgStamp`, a cell in draw.io), and its CSV has the
  columns a list is read by (`planColumns`), so that a plan can be begun from it.
- **Put beside the network** (`planbeside.go`, `topology.Compare`, #469) it is worked out of `readNetwork`, what the maps last
  read, and never of `network()`, which for a plan is its own drawing. `planMark` and `besideLook` are then what is drawn, and
  `planState` stays what the plan says: what creates targets, exports and counts asks that one. It ends with the map shown
  (`showBeside`), and a cable nobody can tell of is never said to be missing.
- The drawings are looked at off screen, in French and at a narrow width too: a port's name over a device's, or a tool over the
  sheet's last row, fails no test.
