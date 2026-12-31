# Themes

A contributor's fork gave the window other colours, a denser layout and another font. Rather than choose between two looks,
the window's look became something a person chooses: a theme, how large the text is, and how much room there is around
things. The look there was, Lagune (`design/visual-identity.md`), stays the default, to the pixel.

It is the native window's. The classic one keeps Lagune, and keeps the choice made here when it writes the settings.

## A theme is a file

Data, never code (`pkg/theme`): a name, whose it is, and the colours of a dark side, of a light one, or of both, under the
names `frontend/src/style.css` gives them. The ones SnmpLens comes with are files of `pkg/theme/themes`, read by the same
code as a person's own.

```json
{
  "kind": "snmplens-theme",
  "formatVersion": 1,
  "id": "my-amber",
  "name": "My amber",
  "author": "Me",
  "dark": {
    "--bg-color": "#14110d",
    "--text-color": "#f1e9dc",
    "--accent-color": "#ffb454"
  }
}
```

- **Three colours are enough**: the background, the text and the accent. Each of the others is worked out from them by one
  rule, its place in the default theme. A grey is mixed from the background and the text, as far from one to the other as
  Lagune's is; what goes with the accent follows it; and a colour that means something, good, bad, a kind of object, a
  curve, is Lagune's own. Each is then made as much lighter or darker as reading it asks for. What the file gives is never
  changed.
- **It is read strictly**, as a preset is: `#rrggbb` and nothing else, no field the format does not have, 64 KB, and
  everything that is wrong said at once with where it is. The ID is small letters, digits and hyphens, and a person's file
  is kept under it in `themes/`, beside the MIBs: neither the name of the file nor what is in it decides a path. A person's
  theme goes by `custom:` and its ID, so it never takes the place of one SnmpLens comes with.
- **"Save as a file" writes every colour** of a theme under another ID, to begin from.

## What reads is a rule

`theme.Pairs` lists what is written or drawn on what: the pairs `frontend/tests/contrast.test.mjs` holds the stylesheet to,
at 4.5:1, then the stars, the icons' hues and the curves, at 3:1. A test holds every theme SnmpLens comes with to all of them.
A known palette is often under it, since an editor's comments are meant to be pale: a colour that does not reach is moved to the
nearest that does, with its hue kept and its lightness changed (`theme.Fit`), and the file says which and what it was
(`moved`). A colour is moved for that reason alone, which a test checks too.

A person's own theme is taken as it is. The settings name the pairs that are hard to read, and it is their window.

## What follows a theme, and what keeps its hue

**The interface follows it**: the grounds, the lines, the texts, the accent and the buttons, what is chosen, the states (good,
warning, bad), OIDs, the MIB tree's icons, the editor's colours and underlines, the charts' curves, the title bar, which the
window draws itself, and the pictures a map or a chart is exported as.

**A colour that names a thing keeps its hue in every theme**, or two people looking at the same map would not see the same
thing: the operations' (GET, SET, WALK), the VLANs and the networks of a map, what a cable is, the routing protocols, the
tunnels, the services, the severities of an event. It is only made lighter or darker where it would not be read on the
theme's ground (`Colours.Reads`, `Colours.Own`), and on Lagune it is what it always was.

What is neither: shadows and what is behind a dialog are black, and a simulated device's picture is its own.

## Size and density

The size of the text is a zoom of the whole window, 90 to 150 %: a row that kept its height would cut its text. Compact
halves the room the components keep above and below what they hold (`Theme.Pad`), so a page has more rows and nothing in it
is smaller to read; what is beside something keeps its place, so nothing is laid out another way. A page that gives a table
its height asks `Theme.TableHeight`, and one that draws rows of its own asks `Pad`.

The corners are not a choice: each of the two hundred places that draws one says its own radius.

## Where it is kept

`look` in the settings document: a person's own on a team's server (`ownSettings`), carried by a backup with the themes they
imported. Settings › General shows a change as it is made and Save keeps it; closed otherwise, the window is as it was. A theme
that is not there any more is drawn as the default and stays chosen, so that it is back when its file is.

## The ones it comes with

Beside Lagune, the palettes people know from their editor and their terminal: Catppuccin (Mocha and Latte), Dracula (and
Alucard, its light side), Everforest, GitHub, Gruvbox, Nord, One Dark and One Light, Rosé Pine (Main and Dawn), Solarized and
Tokyo Night. Their values were taken from each project's own files, all under the MIT licence, and `themes/LICENCES.txt` keeps
their notices. What a palette has no colour for, a ground a little darker, a line, is another of its own greys. High contrast
is SnmpLens's, held to 7:1 for texts and 3:1 for lines. Slate & Cream is Alan Gregory's (alangregory), whose fork is where this
began.

To take one out is to delete its file, and its lines in `LICENCES.txt`: nothing else names it.
