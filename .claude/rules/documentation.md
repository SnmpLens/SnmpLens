---
paths:
  - "docs/*.html"
  - "docs/{de,es,fr,zh}/*.html"
  - "pkg/guide/**"
  - "internal/native/docs*.go"
  - "internal/native/sidewindow.go"
  - "internal/mcpserver/docs*.go"
  - "tools/{docsnext,doctoc}.mjs"
  - "tools/docslang/**"
  - "design/offline-docs.md"
---

# The documentation, on the site and in SnmpLens

**`docs/*.html` is the one text** (`design/offline-docs.md`): the site serves it, the binary embeds it, `pkg/guide` reads it
for the native window's documentation (F1, the header's question mark) and for the agent's `docs_search` and `docs_read`.
Nothing is generated from it and nothing is written twice. Which pages there are is the hub's to say
(`documentation.html`): what is not in its index is not in the window.

**The site is served from `main`, SnmpLens from a release.** So what documents something that is not released yet is written
where it is made and marked: `data-next hidden` on what is new, `data-old` on what it replaces. The site shows the second,
SnmpLens the first, and `node tools/docsnext.mjs --release` settles both before a tag. A whole new page is public at once,
with a `data-old` line at its top that says it is for the next version.

**A page speaks to SnmpLens by attributes a browser ignores**, checked by `node tools/docsnext.mjs` and held to what there is
by `TestEveryPlaceIsExplained`:
- `data-for` on a section: the place it explains, several apart by a space. **Every tab, tool, section of the settings and
  dialog of `docPlaces` (`docsplaces.go`) must have one**, so adding a tool is adding its section, and its line there.
- `data-go`, with `data-with`: words that open a place, filled in. Opening sends, starts and saves nothing, and closes nothing
  that is being written (`clearWay`).
- `data-here`: how things are on this computer is shown under the heading (`docshere.go`). It is read from what the window has
  or from this computer's files, never asked of a device, and what Anonymous Mode hides is not said.
- `data-find`: words somebody would look for and the text has not.
- `data-ui`: the name of a button, a tab or a setting, by its key in `en.json`, one key for each part of a path. **Any name of
  the interface that is quoted has it**: the window and the agent say it in the person's language, and a test fails once the
  page and the interface no longer call it the same. On the words alone, with no tag inside, and never in a heading.

**The pages are in English, and can be translated a part at a time** (`pkg/guide/tongue.go`): `docs/<language>/<page>.html`
has the parts that are, by their ids, each with the sum of the English it was made from (`data-from`, written by `go run
./tools/docslang LANGUAGE PAGE.html#PART`). One whose English changed is late, and is shown in English until it is looked at
again. Only words are taken from a translation: ids, places and what is searched for are the English page's.

**The search is `pkg/guide`'s own** (`index.go`), pure and with no service: words are cut, brought to their stem, put with what
means the same in `words.tsv`, in the five languages of the interface, and read past a slip of the keys. A page that should be
found and is not gets a line in `words.tsv` or a `data-find`, and a line in `TestAQuestionFindsItsAnswer`: never a special
case. The places are found by their name in the window's language and in English, the objects by the loaded MIBs.

**It is a window of its own** beside the map's: `sidewindow.go` is what the two have in common, a theme of its own
(`Theme.Twin`) and toasts of its own, laid out under `ui.frames`. What concerns SnmpLens's own window is asked of it and never
done from the other. In a browser there is one canvas, and the pages cover it (`docsWindow.over`).
