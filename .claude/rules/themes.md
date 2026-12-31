---
paths:
  - "pkg/theme/**"
  - "internal/native/themes.go"
  - "internal/native/kit/theme.go"
  - "internal/app/themes.go"
  - "design/themes.md"
---

# Themes

**The native window's look is a theme, a file and never code** (`pkg/theme`, `design/themes.md`). Lagune is the default, held to
`style.css` by a test: whoever chooses nothing sees no change.

- **A new colour of the interface is a token, or comes from `th.C`**, and no page writes a hex value of its own. One that names a
  thing (an operation, a VLAN, a protocol) keeps its hue in every theme and goes through `C.Own` or `C.Reads`; a word on a tint of
  its own colour goes through `C.OnTint`. All three leave the default as it is.
- **Every theme SnmpLens comes with is held to `theme.Pairs`**, 4.5:1 for what is written and 3:1 for what is drawn, and to curves
  and states that are told apart. What was moved for that is under `moved` in its file, and for no other reason.
- The palettes of others keep their author, their source and their licence, in the file and in `themes/LICENCES.txt`.
- **The size of the text is a zoom, and the density is `Theme.Pad`.** A page gives a table its height with `TableHeight` or
  `High`, never a number of dp, and a row of its own its room with `Pad`, or it is cut at 150 % or in compact.
- The choice is `look` in the settings document, a person's own (`ownSettings`), shown while the form is open (`dress`) and written
  by Save. The classic window has none of it and must keep the field.
