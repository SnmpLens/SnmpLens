---
paths:
  - "internal/native/a11y/**"
  - "internal/native/hearing.go"
  - "internal/native/{heard,keyboard}_test.go"
  - "internal/native/kit/*.go"
  - "internal/native/*view.go"
  - "internal/screenreader/**"
---

# Screen readers and the keyboard, in the native window

Gio draws, and says nothing to a desktop's screen reader: its semantic tree goes to Android alone. `internal/native/a11y`
takes that tree from Gio's router, adds what the components say of themselves, and hands it to the system. Linux is done
(AT-SPI, tried with Orca 50, in a Flatpak too) and so is Windows (UI Automation, tried with NVDA 2026.3); macOS
(NSAccessibility) is to come, and until then `bridge_other.go` says nothing. A screen reader still has the classic window
opened (`internal/screenreader`), unless the command line names one: `SnmpLens ui`. Narrator says nowhere that it runs, so
it has the native window.

**Nothing of it runs while nobody listens** (`hearing.go`, `Theme.Hears`): a component works out what it says inside
`Theme.saying`, and a page that puts a sentence together asks `Hears` first. Listening, the window is read every 50 ms at most.

**Gio gives its tree and the order of the keyboard to nobody, so they are read by reflection** (`a11y/router.go`), each field's
type checked first. One that changed is no crash: nothing is said any more and Tab is Gio's own again, which
`TestGiosRouterIsReadWhereItIs` fails on. An upgrade of Gio fails there.

**A component says what it is; a page rarely has to.** What the kit draws is said by the kit. What a page draws by itself, over
a `widget.Clickable`, is a button named by what is written in it. A page adds something in these cases, and no other:
- a button that is only a picture, with no tip: `u.called(key, w)`, or `Called` on a box; the picture's meaning (`glyphName`)
  is what is left when nobody says better;
- what opens and closes something under it: `Theme.Folding`, or `Button.Folding(open)`, and `TableModel.Open` for a table's
  titles;
- cards, lines or tools of which one is chosen: `Theme.Among`, which says which one is and makes one stop of them;
- a field whose label is not right above it or beside it: a label is found by where it is (`label`, in `a11y/tree.go`);
- what has the keyboard and is no component, as the board being arranged, a map, the editor: `Theme.As`, with `Takes`;
- what a person should be told without asking, the end of an operation: `Theme.Tell`. Once, in one sentence;
- what a list under a field is on, while the keyboard stays in the field: `Theme.Offers`, at once as the arrows go through
  it and after a pause in typing.

**What is on screen and no control is read when one goes to it, and not before** (`Node.Aside`): said to belong to a page or a
dialog, all of it is read out at each of them. A small dialog, a question, is read whole.

**The keyboard is for everybody** (`kit/keyboard.go`), and these hold whether anybody listens or not:
- Tab goes from one thing to the next. A row of tabs, a choice, a table, its headers, a list of lines (`Theme.Rows`) is one
  stop, and the arrows go inside. **A list whose lines a page draws is a `kit.Rows`**, or each line is a stop.
- F6 goes from one part of the window to the next (`Theme.Region`, `Part`); a dialog keeps the keyboard and gives it back;
  what something covers that is no dialog is `Theme.Covered`, or Tab goes behind it; a wash behind something is a `Scrim`.
- The keyboard keeps its place when what had it goes, Execute becoming Stop; when the page became another with it, it goes on
  in that page, and whoever listens is taken there at once. A panel that drops under a button (`Popover`) is next after it, and
  gives it the keyboard back.
- An open menu reads its keys before anything of the window (`Theme.menuFirst`, from `Root`), or Return presses the button that
  has the keyboard: a page has nothing to do for it.
- What only a pointer does needs a key: Shift+F10 opens the menu of a table's line or a tree's node (`menuKey`), and an edge that
  is dragged is a slider the arrows move (`Theme.Grip`).
- A key for what has just been given the keyboard is heard from the frame after: Gio matches a key with what the last frame
  asked for.

**Every frame of every test of the window is listened to** (`heard_test.go`, in `shell.frame`), one in two, so that both ways of
drawing are tested. It fails when something that is pressed has no name, and when the keyboard rests on something nobody is
told of. `TestEveryStopIsRead` goes through forty stops of each tab. What a new page gets wrong is said there, with where it is.

**Windows asks, and is answered from the page kept** (`uia_windows_amd64.go`). UI Automation is COM: the window's procedure is
replaced to answer `WM_GETOBJECT`, and what is given is an `object` in memory of Windows's own, with a table of functions for
each interface (`uiobjects_windows_amd64.go`, `uitext_windows_amd64.go`), since a client may hold one long after the page it was of.
An object is a number, looked up in the last page at each question, and one whose thing is gone says so. Every number and every
order of functions there is from the headers of Windows, never from memory: one that is wrong is a crash in another program.
The lines of a tree are given in each other (`inside`, `within`): NVDA counts the level of one by what it is in.
`TestAWindowIsReadByAnotherProcess` reads a window from a second process as a screen reader does; Wine has no client side, so it
runs on a real Windows alone. What the two systems share is in `pending.go` and `typed.go`.

**Heard by a test is not heard by somebody.** A change to what is said is tried with Orca itself, in a session of its own with no
sound (a headless GNOME Shell, its own D-Bus and home, Speech Dispatcher's dummy), never on the desktop of whoever works:
what Orca reads of a name, a role and a state is its own business, and most of what was wrong was only found there. On Windows it is
NVDA, portable, with its silent voice and its log at the level of what is typed and said (`-l 12`), on a machine of GitHub's:
each key pressed, and what follows it in the log.
