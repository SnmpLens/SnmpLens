# The documentation, in SnmpLens

Asked for in #394, and wanted for long: all of the documentation without a network, that can be searched as one asks
somebody, that leads to the place it speaks of, and that the assistant reads too. In a window of its own, since one reads
it beside what one does.

## One text

The pages of the site are the documentation. `docs/*.html` is embedded, `pkg/guide` reads it, and the window, the agent's
tools and the site show the same words: a page that is put right is put right in the three. Nothing is generated and
nothing is kept twice.

What the application needs and a page has not is said by attributes, which a browser ignores:

- `data-for="ipscan"` on a section: it explains that place of SnmpLens. It is where F1 leads from there, what "follow"
  shows, and what puts "Open it" beside the heading. One
  section may explain several, and a test asks it of every tab, tool, dialog and section of the settings, so that nothing
  is added to SnmpLens without being explained.
- `data-go="walk" data-with="ifTable"` on some words: they open that place, filled in.
- `data-here="traps"` on a section: what is so on this computer now is shown under its heading.
- `data-find="…"`: words somebody may look for and the text does not have.
- `data-ui="app.tabs.events"` on the name of a button, a tab or a setting: see "Five languages".
- `data-next hidden` on what documents a version that is not released: the site keeps it hidden, SnmpLens shows it.
  `data-old` on what it replaces: the site shows it, SnmpLens does not. `node tools/docsnext.mjs --release` settles both,
  before the tag. Without it a tool could not be explained where it is made, or the site would describe what nobody has.
  A page that is whole for a version to come is not hidden, which would take it out of the menu, the map of the site and the
  links that lead to it: it says so at its top, in a line marked `data-old`.

Pictures are left out: 92 of them, 8.9 MB, of the very program one is looking at. A diagram is given by its description.

## The window

One window, whose shape goes by its width:

| Width | |
| --- | --- |
| from 980 | a book: the contents, the page |
| from 620 | the page, the contents a button away |
| below | a guide to keep beside SnmpLens, one thing at a time |

The search is at the top of the three. While something is looked for, the results take the place of the contents, with the
page chosen beside them; in the narrow one they take the page's. Back and forward go through what was read.

"Follow what I do in SnmpLens" is a switch: on, the page changes with the place one goes to in the other window. A page
opened from the search or a link switches nothing off: it stays until one goes somewhere else.

F1 opens it on the place one is at, from any window. So does the button in the header. In a browser, where a page has one
canvas, it covers SnmpLens and goes when a link leads there.

It is the second window that is not the main one: what the map's has in common with it is `sideWindow`, and each says what it
draws.

## The search

On this computer, with nothing asked of anybody. It answers with three kinds of things: the sections of the
documentation, the places of SnmpLens (a tab, a tool, a setting, by their names in the window's language and in English),
and the objects of the MIBs that are loaded.

- **Words are not required to be the right ones.** `words.tsv` holds what is said of the same thing in the five languages:
  "mot de passe" finds passphrases, "port down" linkDown. A letter wrong or two exchanged is read as the word it is nearest
  to, and the result says so.
- **A message can be pasted whole**: what counts then is how much of it is found in a row.
- What is rare counts for more than what is everywhere, a heading more than a paragraph, and a section that has all the
  words more than one that has one of them often.

A question the search does not settle is put to the assistant, where there is one, from the same field. Its answer is
shown where a page is, with the pages it read, and it is the same conversation as in SnmpLens's panel.

## At yours, now

Under some headings, what is so at that moment: whether the trap listener listens and on which port, how many targets there
are and which do not answer, which destinations are off. Read from what the window already has, never asked of a device,
masked in Anonymous Mode. A line that is wrong leads to where it is put right.

## What a link does

It opens a place and fills it in. It never sends, starts, saves or switches anything: that stays one press of the
person's. What a role may not do says so as it does elsewhere.

## The agent

`docs_search` and `docs_read` give any agent the same pages, by the same search. An answer cites them by their address on
the site, which SnmpLens's window opens at its own copy.

## Five languages

The window is in the five and the pages are in English. Chosen on 2026-12-27: they stay so, with what is in SnmpLens called
as the window calls it, and nothing in the way of a translation later.

**The names.** `data-ui="app.settings settings.tabs.notify"` on "Settings > Notifications" gives the key of each part in the
interface's language files. A window in French shows "Paramètres > Notifications" there, and the Assistant and any agent are
given the same. A test holds the English of the page to that of the interface, so a button that is renamed is renamed in the
pages; another asks for the mark on every path and tab that is named. Both names are searched. A heading is what a section is
found and linked by, and has no mark: where the place is, in the window's language, is said under it.

**A translation comes a part at a time.** `docs/fr/snmp-alerting.html` is a page like the English one, with the parts that
are translated, each by its id. `data-from` keeps a sum of the English words it was made from: when these change it is late,
and the English is shown again rather than what is no longer so. Which pages and parts there are, what each is about and what
it is found by are always the English page's. Once a language has something, what is not translated says that it is in English.
The English words are searched too, less than the others.

`go run ./tools/docslang fr` lists what is missing and what is late, `go run ./tools/docslang fr snmp-alerting.html#pace`
says that a part is up to date. The four folders are embedded already, for the site's home page in each language: a page put
there needs nothing else to be shown. Its Chinese is drawn by the system's fonts, unless `kit/fonts/han.py` is given its
characters.

What the other four would cost was measured the same day, for the 26 pages of the menu, 37 300 words:

- text: 1.5 MB for the five, 0.46 MB compressed, of which English 0.09;
- Chinese: the face carried is cut to the 935 characters of the interface, 0.18 MB a weight. Between 600 and 1 200 more, 0.13
  to 0.26 MB more a weight, in three weights;
- so 2 to 2.5 MB in an executable of 90, and 1 to 1.3 in a download of 17 to 58.

What costs is keeping them: 149 000 words to write, then each paragraph that changes to be written four times.

## Not done

The changelog and the pages that speak of SnmpLens to somebody who has not got it. Printing. Notes of one's own.
