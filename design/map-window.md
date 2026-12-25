# The map in a window of its own

For a second screen, or a wall. "Own window" in the map's toolbar or in the menu of its background takes the map out of the
Topology tab; closing that window, or "Bring it back here" in the tab, returns it.

- **It is the same page, in one place at a time.** The map, its view, its layers, what is chosen and what is read at which
  period all go with it, and come back with it. Two copies would be two sets of settings for one document. So there is one
  such window, and it shows whichever map is chosen in it.
- **The window goes on reading.** The map refreshes at its period while either window draws it, and the tab can be left for
  another. In background mode it stays when SnmpLens's own window is closed; when SnmpLens quits it goes too.
- **Alone on a screen**: F11 is the full screen, where the toolbar and the help are gone and the legend stays. Escape leaves
  it. The toolbar can be hidden in a window as well.
- **What the map opens elsewhere opens there**: a device's sheet, its events, a ping are pages of the main window, which
  comes to the front. Wayland lets no program do that, so the map's window says where it opened, and "Show it" is not
  offered there.
- **The export, the menu, "Keep watching" and the notifications are in the window that asked.**

## Two windows over one interface

Gio gives each window its events on a goroutine, and the interface is one structure that was only ever touched by one. A
lock (`ui.frames`) is held while a window lays out its frame, and by nothing else: drawing what was laid out, and whatever
waits for the system, is outside it. What a goroutine finds is still posted to the model, and done by whichever window
draws first; both are asked to draw.

Tried under a compositor of its own with the race detector: opened, full screen, closed, three times over, with a map of
160 devices moving in one window and the tab drawn in the other.

## Not done

Several maps in several windows; the window opened again by itself at the next start.
