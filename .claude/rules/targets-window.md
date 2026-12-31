---
paths:
  - "internal/native/target*.go"
  - "internal/app/target*.go"
  - "pkg/devicesheet/who.go"
  - "design/targets-window.md"
---

# The columns of the Targets window

`design/targets-window.md` says what each is. A column is a constant of `targetcolumns.go` with a width, an ID that is kept,
a title, a text (`factText`), a sort key when the text is not one, and a line of `columnParts`; the CSV and the agent's
`targets` have what it says too.

- **What changes the targets goes through `TargetBook.Dated`**, which dates it: `App.changeTargets` does, and a test's fake
  must. Who adds some says how in `TargetBook.From`; nothing said is by hand.
- `targetSince` is by address beside `targetLocations` and `targetAssets`, and wherever one of them is listed the three are:
  `teamshared.go`, `teamscope.go`, `teamdocs.go`, `withPlaces` in the classic window, and the server's record, which leaves the
  dates out.
- **What a target said is not a setting** (`TargetsSaidKey`): `ofServer` keeps one a server, and nothing is written before it was
  read. An address given to another device forgets it (`forgetSaid`); other identifiers do not.
- `saidOf` is the one place that decides between a test, the map and the supervision. Read it, never `u.told.said`.
- Sorted by dates, a target with none is last both ways (`TableModel.Blank`).
