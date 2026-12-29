The window's typefaces, as `frontend/src/style.css` names them (`design/visual-identity.md`), in TrueType: Gio does
not read the webview's WOFF2. And the Chinese the interface is written in, in OpenType. Each under the SIL Open Font
License beside it.

- Inter 4.1 (https://github.com/rsms/inter, release `v4.1`, `extras/ttf/`): Regular, Medium and SemiBold, the weights
  the window draws in.
- JetBrains Mono 2.304 (https://github.com/JetBrains/JetBrainsMono, release `v2.304`, `fonts/ttf/`): Regular, for
  OIDs and names.
- Noto Sans SC 2.004 (https://github.com/notofonts/noto-cjk, tag `Sans2.004`, `Sans/SubsetOTF/SC/`): Regular, Medium
  and Bold, cut to the characters of `frontend/src/i18n/zh.json` and of the simulated devices that come with SnmpLens
  (`pkg/simulator/devices`), and named `SnmpLens Han`, since it is not Noto Sans SC
  any more.

The first two are kept to what the interface's languages draw, as the webview's files are:

```
python3 -m fontTools.subset Inter-Regular.ttf --layout-features='*' --name-IDs='*' --name-languages='*' \
  --unicodes='U+0000-00FF,U+0100-02FF,U+0304,U+0308,U+0329,U+1D00-1DBF,U+1E00-1EFF,U+2000-206F,U+20A0-20C0,U+2100-214F,U+2190-21FF,U+2200-22FF,U+2300-23FF,U+25A0-25FF,U+2700-27BF,U+A720-A7FF,U+FEFF,U+FFFD' \
  --output-file=Inter-Regular.ttf
```

The same for each file.

**A message in Chinese may need a character the last one is not cut to**: `TestEveryLanguageIsDrawnByTheEmbeddedFaces`
fails and names it. Cut it again, from the three files as published, whose checksums the script holds:

```
python3 internal/native/kit/fonts/han.py DIR
```

It gives them Inter's line, so that a label in Chinese is as tall as one in English and its text at the same height.
Everything past these characters, which a device or a person may write, is drawn by the system's fonts (`faces.go`).
